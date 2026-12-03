package query

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// CountRequest asks how many rows one SELECT returns.
type CountRequest struct {
	Connection string
	Database   string
	Schema     string
	SQL        string
	Caller     guard.Caller
	Timeout    time.Duration
}

// CountResult is the row count and how long it took.
type CountResult struct {
	Count      int64 `json:"count"`
	DurationMs int64 `json:"durationMs"`
}

// Count wraps a single SELECT, WITH, VALUES or TABLE statement in COUNT(*) and
// runs it through Run, so the Guard and the history apply as for any query.
func (s *Service) Count(ctx context.Context, req CountRequest) (CountResult, error) {
	st, _, err := s.single(ctx, req.Connection, req.Caller, req.SQL, "Counting")
	if err != nil {
		return CountResult{}, err
	}
	if !st.Pageable {
		return CountResult{}, errs.New(errs.InvalidArgument, "Counting works on a SELECT, WITH, VALUES or TABLE statement.").
			WithHint("Give a statement that returns rows.")
	}
	// The newline keeps a trailing line comment in the user's SQL from swallowing the closing parenthesis.
	res, err := s.Run(ctx, RunRequest{
		Connection: req.Connection, Database: req.Database, Schema: req.Schema, Caller: req.Caller,
		SQL: "SELECT COUNT(*) FROM (" + st.SQL + "\n) AS _dbview_count", Limit: 1, Timeout: req.Timeout,
	})
	if err != nil {
		return CountResult{}, err
	}
	out := res.Statements[0]
	if len(out.Rows) != 1 || len(out.Rows[0]) != 1 {
		return CountResult{}, errs.New(errs.Internal, "The server did not return a count.")
	}
	n, err := strconv.ParseInt(out.Rows[0][0].String(), 10, 64)
	if err != nil {
		return CountResult{}, errs.Wrap(errs.Internal, "The server returned a count that is not a number.", err)
	}
	return CountResult{Count: n, DurationMs: out.DurationMs}, nil
}

// single classifies sql for the connection and requires exactly one statement.
func (s *Service) single(ctx context.Context, connection string, caller guard.Caller, sql, what string) (guard.Classified, domain.Dialect, error) {
	if connection == "" {
		return guard.Classified{}, "", errs.New(errs.InvalidArgument, "A connection is required.").WithDetail("field: connection")
	}
	c, err := s.conns.Resolve(ctx, connection)
	if err != nil {
		return guard.Classified{}, "", err
	}
	dialect, err := s.conns.Dialect(c)
	if err != nil {
		return guard.Classified{}, "", err
	}
	dec, err := guard.Check(caller, c.Mode, dialect, sql)
	if err != nil {
		return guard.Classified{}, "", err
	}
	if len(dec.Statements) != 1 {
		return guard.Classified{}, "", errs.Newf(errs.InvalidArgument, "%s works on one statement; the SQL has %d.", what, len(dec.Statements))
	}
	return dec.Statements[0], dialect, nil
}

// Count precision values.
const (
	PrecisionExact    = "exact"    // COUNT(*) finished
	PrecisionEstimate = "estimate" // the planner's guess, not a count
	PrecisionAtLeast  = "atLeast"  // counting stopped at the cap: there are at least this many rows
)

// Count modes.
const (
	CountExact    = "exact"    // always COUNT(*), however long it takes (Timeout bounds it)
	CountEstimate = "estimate" // the planner's estimate only; NOT_SUPPORTED where the database has none
	CountAuto     = "auto"     // exact up to CapRows, then an estimate, then "at least"
)

// DefaultCountCap is how many rows auto mode counts exactly before it falls back to an estimate.
const DefaultCountCap = 100_000

// CountRowsRequest asks how many rows one SELECT has. It runs on its own session, so a result that is being
// paged is never held up by it, and cancelling ctx stops the count on the server.
type CountRowsRequest struct {
	Connection string
	Database   string
	Schema     string
	SQL        string
	Caller     guard.Caller
	Mode       string // CountAuto (default), CountExact or CountEstimate
	CapRows    int64  // auto mode only; default DefaultCountCap
	Timeout    time.Duration
}

// CountRowsResult is a row count and how far to trust it.
type CountRowsResult struct {
	Count      int64  `json:"count"`
	Precision  string `json:"precision"`
	DurationMs int64  `json:"durationMs"`
}

// CountRows counts or estimates the rows of a single SELECT, WITH, VALUES or TABLE statement. Unlike Count it
// writes no history entry: it is a helper of the result grid, not a statement the user ran.
func (s *Service) CountRows(ctx context.Context, req CountRowsRequest) (CountRowsResult, error) {
	switch req.Mode {
	case "":
		req.Mode = CountAuto
	case CountAuto, CountExact, CountEstimate:
	default:
		return CountRowsResult{}, errs.New(errs.InvalidArgument, "The count mode must be auto, exact or estimate.").WithDetail("field: mode")
	}
	if req.CapRows < 0 {
		return CountRowsResult{}, errs.New(errs.InvalidArgument, "The cap cannot be negative.").WithDetail("field: capRows")
	}
	if req.CapRows == 0 {
		req.CapRows = DefaultCountCap
	}
	if req.Timeout < 0 {
		return CountRowsResult{}, errs.New(errs.InvalidArgument, "The timeout cannot be negative.").WithDetail("field: timeout")
	}
	st, dialect, err := s.single(ctx, req.Connection, req.Caller, req.SQL, "Counting")
	if err != nil {
		return CountRowsResult{}, err
	}
	if !st.Pageable {
		return CountRowsResult{}, errs.New(errs.InvalidArgument, "Counting works on a SELECT, WITH, VALUES or TABLE statement.").
			WithHint("Give a statement that returns rows.")
	}
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return CountRowsResult{}, err
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, conn.ReadOnly())
	if err != nil {
		return CountRowsResult{}, err
	}
	defer func() { _ = sess.Close() }()
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	start := s.now()
	done := func(n int64, precision string) CountRowsResult {
		return CountRowsResult{Count: n, Precision: precision, DurationMs: s.now().Sub(start).Milliseconds()}
	}
	body := st.SQL
	// The newline keeps a trailing line comment in the user's SQL from swallowing the closing parenthesis.
	switch req.Mode {
	case CountExact:
		n, err := scalar(ctx, sess, c, dialect, "SELECT COUNT(*) FROM ("+body+"\n) AS dbview_count")
		return done(n, PrecisionExact), err
	case CountEstimate:
		n, err := estimate(ctx, sess, c, dialect, body)
		return done(n, PrecisionEstimate), err
	}
	// auto: count up to the cap on a statement that cannot run away, then fall back.
	if pager, ok := sess.(driver.Pager); ok {
		inner := pager.WrapPage("SELECT 1 AS one FROM ("+body+"\n) AS dbview_cap", int(req.CapRows)+1, 0)
		n, err := scalar(ctx, sess, c, dialect, "SELECT COUNT(*) FROM ("+inner+"\n) AS dbview_count")
		if err != nil {
			return CountRowsResult{}, err
		}
		if n <= req.CapRows {
			return done(n, PrecisionExact), nil
		}
		if est, err := estimate(ctx, sess, c, dialect, body); err == nil && est > n {
			return done(est, PrecisionEstimate), nil
		} else if err != nil && errs.CodeOf(err) == errs.Cancelled {
			return CountRowsResult{}, err
		}
		return done(n, PrecisionAtLeast), nil
	}
	n, err := scalar(ctx, sess, c, dialect, "SELECT COUNT(*) FROM ("+body+"\n) AS dbview_count")
	return done(n, PrecisionExact), err
}

// scalar runs one generated SELECT through the Guard and returns its single number.
func scalar(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, sql string) (int64, error) {
	_, rows, err := helperRows(ctx, sess, c, d, sql)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 || len(rows[0]) == 0 {
		return 0, errs.New(errs.Internal, "The server did not return a number.")
	}
	return cellInt(rows[0][0])
}

// maxHelperRows bounds what helperRows reads: the longest value list (ColumnValues, at most 1000 plus one) fits.
const maxHelperRows = 1100

// helperRows runs a statement DBView generated itself (never the user's text). The Guard still reads it, and
// it must be a plain read.
func helperRows(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, sql string, args ...domain.Cell) ([]domain.Column, []domain.Row, error) {
	dec, err := guard.Check(guard.Caller{Type: guard.CallerUI}, c.Mode, d, sql)
	if err != nil {
		return nil, nil, err
	}
	if dec.Verdict != guard.Allow {
		return nil, nil, errs.New(errs.Internal, "DBView built a statement the Guard does not treat as a read.").WithDetail(dec.Reason)
	}
	cur, err := sess.Query(ctx, driver.Statement{SQL: dec.Statements[0].SQL, Args: args})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []domain.Row
	for done := false; !done && len(out) < maxHelperRows; {
		var chunk []domain.Row
		if chunk, done, err = cur.Next(100); err != nil {
			return nil, nil, err
		}
		out = append(out, chunk...)
	}
	return cur.Columns(), out, nil
}

func cellInt(c domain.Cell) (int64, error) {
	switch c.Kind {
	case domain.CellInt:
		return c.Int, nil
	case domain.CellFloat:
		return int64(c.Float), nil
	case domain.CellNull:
		return 0, errs.New(errs.NotSupported, "The server has no number for this.")
	}
	n, err := strconv.ParseInt(strings.SplitN(c.Text, ".", 2)[0], 10, 64)
	if err != nil {
		return 0, errs.Wrap(errs.Internal, "The server returned a count that is not a number.", err)
	}
	return n, nil
}

// estimate asks the database planner how many rows the statement returns. PostgreSQL, MySQL and MariaDB have it;
// every other database answers NOT_SUPPORTED, never a made-up number.
func estimate(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, body string) (int64, error) {
	switch d {
	case domain.DialectPostgres:
		_, rows, err := helperRows(ctx, sess, c, d, "EXPLAIN (FORMAT JSON) "+body)
		if err != nil {
			return 0, err
		}
		if len(rows) == 0 || len(rows[0]) == 0 {
			return 0, errs.New(errs.NotSupported, "The server returned no plan.")
		}
		var plan []struct {
			Plan struct {
				Rows float64 `json:"Plan Rows"`
			} `json:"Plan"`
		}
		if err := json.Unmarshal([]byte(rows[0][0].Text), &plan); err != nil || len(plan) == 0 {
			return 0, errs.New(errs.NotSupported, "The plan could not be read.")
		}
		return int64(math.Round(plan[0].Plan.Rows)), nil
	case domain.DialectMySQL, domain.DialectMariaDB:
		cols, rows, err := helperRows(ctx, sess, c, d, "EXPLAIN "+body)
		if err != nil {
			return 0, err
		}
		return mysqlEstimate(cols, rows)
	}
	return 0, errs.New(errs.NotSupported, "This database has no row estimate.").WithHint("Count exactly instead.")
}

// mysqlEstimate reads the plan of a single-table statement: rows examined times the filtered share (MySQL 8;
// MariaDB has no filtered column). A plan with several steps has no single count, so it is not guessed.
func mysqlEstimate(cols []domain.Column, rows []domain.Row) (int64, error) {
	if len(rows) != 1 {
		return 0, errs.New(errs.NotSupported, "The plan has several steps, so it gives no single estimate.").WithHint("Count exactly instead.")
	}
	at := func(name string) int {
		for i, c := range cols {
			if strings.EqualFold(c.Name, name) {
				return i
			}
		}
		return -1
	}
	ri, fi := at("rows"), at("filtered")
	if ri < 0 || rows[0][ri].Kind == domain.CellNull {
		return 0, errs.New(errs.NotSupported, "The server gave no estimate for this statement.")
	}
	n, err := cellInt(rows[0][ri])
	if err != nil {
		return 0, err
	}
	if fi >= 0 && rows[0][fi].Kind != domain.CellNull {
		if f, err := strconv.ParseFloat(rows[0][fi].String(), 64); err == nil {
			n = int64(math.Round(float64(n) * f / 100))
		}
	}
	return n, nil
}
