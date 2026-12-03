package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// Column describes one result column.
type Column struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // null bool int float decimal text bytes time json other
}

// Result is what a run returns and what the cache keeps. A row is an array of JSON scalars in column order: null,
// true/false, a number, or a string (times, text, huge integers, bytes).
type Result struct {
	ChartID    string    `json:"chartId,omitempty"`
	Columns    []Column  `json:"columns"`
	Rows       [][]any   `json:"rows"`
	RowCount   int       `json:"rowCount"`
	RowLimit   int       `json:"rowLimit"`
	Truncated  bool      `json:"truncated"` // the query returned more rows than RowLimit; the rest were dropped
	AsOf       time.Time `json:"asOf"`      // when the rows were read from the database
	DurationMs int64     `json:"durationMs"`
	Cached     bool      `json:"cached"` // the rows come from the cache, AsOf says how old they are
	Warnings   []string  `json:"warnings"`
}

// RunRequest runs a saved chart.
type RunRequest struct {
	ChartID string
	Params  map[string]any
	// Refresh skips the cache and reads the database. Without it a cached result is returned when there is one.
	Refresh bool
	// RowLimit overrides the chart's row cap (never above MaxRowLimit); 0 keeps it.
	RowLimit int
	// RunID lets another call cancel this run (Cancel); optional.
	RunID string
}

// Run runs a saved chart: from the cache when it has a result for these values (and Refresh is false), else on the
// database. A fresh result is cached.
func (s *Service) Run(ctx context.Context, req RunRequest) (Result, error) {
	c, err := s.repo.GetChart(ctx, req.ChartID)
	if err != nil {
		return Result{}, err
	}
	vals, err := Resolve(c.Params, req.Params)
	if err != nil {
		return Result{}, err
	}
	limit, err := rowLimit(c, req.RowLimit)
	if err != nil {
		return Result{}, err
	}
	key := cacheKey(c, vals, limit)
	if !req.Refresh {
		if r, ok, err := s.repo.GetCache(ctx, c.ID, key); err != nil {
			return Result{}, err
		} else if ok {
			r.Cached = true
			return r, nil
		}
	}
	r, err := s.execute(ctx, c, vals, limit, req.RunID)
	if err != nil {
		return Result{}, err
	}
	r.ChartID = c.ID
	if err := s.repo.PutCache(ctx, c.ID, key, r); err != nil {
		r.Warnings = append(r.Warnings, "The result could not be kept for later: "+errs.From(err).Message)
	}
	return r, nil
}

// Preview runs a chart that is not saved yet (the builder's Run button). Nothing is cached.
func (s *Service) Preview(ctx context.Context, c Chart, params map[string]any, rowLimitOverride int, runID string) (Result, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = "Untitled" // a preview needs no name
	}
	check := c
	if c.Mapping.X == "" && c.Mapping.Series == "" && len(c.Mapping.Y) == 0 {
		check.Type = Table // the builder previews before the columns are known, so there is nothing to map yet
	}
	if err := check.Validate(); err != nil {
		return Result{}, err
	}
	cn, err := s.conns.Resolve(ctx, string(c.ConnectionID))
	if err != nil {
		return Result{}, err
	}
	c.ConnectionID = cn.ID
	vals, err := Resolve(c.Params, params)
	if err != nil {
		return Result{}, err
	}
	limit, err := rowLimit(c, rowLimitOverride)
	if err != nil {
		return Result{}, err
	}
	return s.execute(ctx, c, vals, limit, runID)
}

// Cancel stops a run that was started with that RunID. An unknown id is fine (the run may have ended).
func (s *Service) Cancel(runID string) {
	s.mu.Lock()
	cancel := s.running[runID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func rowLimit(c Chart, override int) (int, error) {
	switch {
	case override < 0 || override > MaxRowLimit:
		return 0, invalid("rowLimit", fmt.Sprintf("The row limit must be between 1 and %d.", MaxRowLimit))
	case override > 0:
		return override, nil
	case c.RowLimit > 0:
		return c.RowLimit, nil
	}
	return DefaultRowLimit, nil
}

func cacheKey(c Chart, vals Resolved, limit int) string {
	h := sha256.New()
	// The SQL and the connection are part of the key, so a restored older chart never reads a newer result.
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00%s", c.ConnectionID, c.Database, c.Schema, c.SQL, limit, vals.key())
	return hex.EncodeToString(h.Sum(nil))[:32]
}

const fetchChunk = 500

// execute is the only place a chart's SQL meets a database. The order is fixed: bind the variables, ask the Guard
// (as a read, whatever the connection's mode is), open a read-only session, run with caps.
func (s *Service) execute(ctx context.Context, c Chart, vals Resolved, limit int, runID string) (Result, error) {
	cn, err := s.conns.Get(ctx, c.ConnectionID)
	if errs.CodeOf(err) == errs.NotFound {
		return Result{}, errs.New(errs.NotFound, "The connection of this chart no longer exists.").WithHint("Edit the chart and pick another connection.")
	}
	if err != nil {
		return Result{}, err
	}
	dialect, err := s.conns.Dialect(cn)
	if err != nil {
		return Result{}, err
	}
	text, args, err := bind(c.SQL, dialect, vals)
	if err != nil {
		return Result{}, err
	}
	if err := ReadOnlyCheck(dialect, text); err != nil {
		return Result{}, err
	}

	timeout := time.Duration(c.TimeoutSec) * time.Second
	if timeout == 0 {
		timeout = DefaultTimeoutSec * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if runID != "" {
		s.mu.Lock()
		s.running[runID] = cancel
		s.mu.Unlock()
		defer func() { s.mu.Lock(); delete(s.running, runID); s.mu.Unlock() }()
	}

	sess, err := s.conns.Open(ctx, cn, c.Database, c.Schema, conn.ReadOnly())
	if err != nil {
		return Result{}, s.timedOut(ctx, err, timeout)
	}
	defer func() { _ = sess.Close() }()

	start := s.now()
	cur, err := sess.Query(ctx, driver.Statement{SQL: text, Args: args})
	if err != nil {
		return Result{}, s.timedOut(ctx, err, timeout)
	}
	defer func() { _ = cur.Close() }()
	cols := cur.Columns()
	if len(cols) == 0 {
		return Result{}, errs.New(errs.InvalidArgument, "The query returned no columns, so there is nothing to draw.")
	}
	res := Result{Columns: make([]Column, len(cols)), Rows: [][]any{}, RowLimit: limit, Warnings: []string{}}
	for i, col := range cols {
		res.Columns[i] = Column{Name: col.Name, Kind: col.Kind.String()}
	}
	for done := false; !done && len(res.Rows) <= limit; {
		var chunk []domain.Row
		chunk, done, err = cur.Next(min(fetchChunk, limit+1-len(res.Rows)))
		for _, row := range chunk {
			vals := make([]any, len(row))
			for j, cell := range row {
				vals[j] = Scalar(cell)
			}
			res.Rows = append(res.Rows, vals)
		}
		if err != nil {
			return Result{}, s.timedOut(ctx, err, timeout)
		}
	}
	if len(res.Rows) > limit {
		res.Rows, res.Truncated = res.Rows[:limit], true
		res.Warnings = append(res.Warnings, fmt.Sprintf("The query has more rows than the limit of %d; only the first %d are drawn.", limit, limit))
	}
	res.RowCount, res.AsOf, res.DurationMs = len(res.Rows), s.now().UTC(), s.now().Sub(start).Milliseconds()
	res.Warnings = append(res.Warnings, c.CheckColumns(res.Columns)...)
	return res, nil
}

// timedOut turns the end of the time cap into a TIMEOUT that says so.
func (s *Service) timedOut(ctx context.Context, err error, limit time.Duration) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errs.Newf(errs.Timeout, "The chart's query ran longer than %d seconds and was stopped.", int(limit/time.Second)).
			WithHint("Make the query cheaper, or raise the chart's time limit (at most 300 seconds).").AsRetryable()
	}
	return err
}

// ReadOnlyCheck asks the Guard whether sql is exactly one read statement. A chart is always judged as a read on a
// read-only connection, so a write, a DDL statement or an admin command is refused whatever the connection's mode is.
func ReadOnlyCheck(dialect domain.Dialect, sql string) error {
	dec, err := guard.Check(guard.Caller{Type: guard.CallerUI}, domain.ModeReadOnly, dialect, sql)
	if err != nil {
		return err
	}
	if dec.Verdict != guard.Allow {
		if dec.BlockCode != errs.ReadonlyBlocked { // a syntax error keeps its own message
			return query.BlockedError(dec)
		}
		e := errs.New(errs.ReadonlyBlocked, "A chart can only read data, and this statement is not a read.").WithHint("Write a SELECT query. Charts never change data.")
		for _, cs := range dec.Statements {
			if cs.Verdict != guard.Allow {
				return e.WithRisk(cs.Kind.String()).WithDetail("statement: " + firstRunes(cs.SQL, 200))
			}
		}
		return e
	}
	if len(dec.Statements) != 1 {
		return errs.New(errs.InvalidArgument, "A chart runs one SELECT.").WithHint("Remove the extra statements.")
	}
	return nil
}

func firstRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// CheckColumns lists the mapped columns a result does not have.
func (c Chart) CheckColumns(cols []Column) []string {
	have := make(map[string]bool, len(cols))
	for _, col := range cols {
		have[col.Name] = true
	}
	var out []string
	check := func(role, name string) {
		if name != "" && !have[name] {
			out = append(out, fmt.Sprintf("The %s column %q is not in the result.", role, name))
		}
	}
	check("X", c.Mapping.X)
	check("series", c.Mapping.Series)
	for _, y := range c.Mapping.Y {
		check("value", y)
	}
	return out
}

// Scalar turns a cell into the JSON scalar a chart uses: numbers become numbers (a decimal loses digits beyond float
// precision, fine for drawing), everything else text. Integers beyond 2^53 and NaN stay text.
func Scalar(c domain.Cell) any {
	switch c.Kind {
	case domain.CellNull:
		return nil
	case domain.CellBool:
		return c.Bool
	case domain.CellInt:
		if c.Int > 1<<53 || c.Int < -(1<<53) {
			return strconv.FormatInt(c.Int, 10)
		}
		return c.Int
	case domain.CellFloat:
		if math.IsNaN(c.Float) || math.IsInf(c.Float, 0) {
			return strconv.FormatFloat(c.Float, 'g', -1, 64)
		}
		return c.Float
	case domain.CellDecimal:
		if f, err := strconv.ParseFloat(c.Text, 64); err == nil && !math.IsInf(f, 0) && math.Abs(f) < 1<<53 {
			return f
		}
		return c.Text
	}
	return c.Text
}
