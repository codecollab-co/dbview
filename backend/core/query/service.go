// Package query runs SQL: it asks the Guard, executes statement by statement
// through a driver cursor, collects a bounded result and writes the history.
package query

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// Limits. A result is always bounded so a careless SELECT cannot exhaust memory.
const (
	DefaultLimit    = 1000    // rows kept in streamed mode
	MaxLimit        = 100_000 // largest limit a caller may ask for
	DefaultPageSize = 200
	MaxPageSize     = 10_000
	fetchChunk      = 500
)

// Service runs queries.
type Service struct {
	conns   *conn.Service
	history History
	ids     domain.IDGenerator
	now     func() time.Time
}

// New returns a Service.
func New(conns *conn.Service, history History, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{conns: conns, history: history, ids: ids, now: now}
}

// PageSpec asks for one page of a SELECT. The page number starts at 1.
type PageSpec struct {
	No   int
	Size int
}

// RunRequest is one call to Run.
type RunRequest struct {
	Connection string // name or id
	Database   string // overrides the connection's database
	Schema     string // default schema for unqualified names
	SQL        string
	Caller     guard.Caller
	// Approved means the caller has confirmed that statements needing approval may run.
	Approved bool
	// DryRun classifies the statements and returns without running anything.
	DryRun bool
	// Limit is the most rows kept per statement in streamed mode (default DefaultLimit).
	Limit int
	// Page switches to paged mode for a single SELECT.
	Page *PageSpec
	// Timeout stops each statement after this long; zero means no limit.
	Timeout time.Duration
}

// PageInfo describes the page returned in paged mode.
type PageInfo struct {
	No       int  `json:"no"`
	Size     int  `json:"size"`
	HasNext  bool `json:"hasNext"`
	FirstRow int  `json:"firstRow"` // row number of the first row on the page
}

// StatementResult is the outcome of one statement.
type StatementResult struct {
	Index    int           `json:"index"` // 1-based
	SQL      string        `json:"sql"`
	Kind     guard.Kind    `json:"kind"`
	Verdict  guard.Verdict `json:"verdict"`
	Reason   string        `json:"reason,omitempty"`
	Executed bool          `json:"executed"`
	// Approved is true when the statement needed approval, got it (Approved in the request) and ran: Verdict is then
	// the one that applied (allow) and Reason still says why approval was needed.
	Approved       bool            `json:"approved,omitempty"`
	Columns        []domain.Column `json:"columns"`
	Rows           []domain.Row    `json:"rows"`
	RowCount       int             `json:"rowCount"`
	HasMore        bool            `json:"hasMore"` // streamed mode: more rows exist than were kept
	Page           *PageInfo       `json:"page,omitempty"`
	RowsAffected   *int64          `json:"rowsAffected,omitempty"`
	TruncatedCells int             `json:"truncatedCells,omitempty"`
	DurationMs     int64           `json:"durationMs"`
}

// RunResult is the outcome of Run. When Run fails part-way it still returns the
// statements that completed, followed by the one that failed.
type RunResult struct {
	Statements []StatementResult `json:"statements"`
	DryRun     bool              `json:"dryRun,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
}

// Run checks and runs the SQL of a request.
func (s *Service) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	limit, err := validate(&req)
	if err != nil {
		return RunResult{}, err
	}
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return RunResult{}, err
	}
	dialect, err := s.conns.Dialect(c)
	if err != nil {
		return RunResult{}, err
	}
	dec, err := guard.Check(req.Caller, c.Mode, dialect, req.SQL)
	if err != nil {
		return RunResult{}, err
	}

	res := RunResult{DryRun: req.DryRun, Statements: make([]StatementResult, len(dec.Statements))}
	for i, cs := range dec.Statements {
		res.Statements[i] = StatementResult{
			Index: i + 1, SQL: cs.SQL, Kind: cs.Kind, Verdict: cs.Verdict, Reason: cs.Reason,
			Columns: []domain.Column{}, Rows: []domain.Row{},
		}
	}
	if req.DryRun {
		return res, nil
	}
	if req.Page != nil && (len(dec.Statements) != 1 || !dec.Statements[0].Pageable) {
		return res, errs.New(errs.InvalidArgument, "Paging works on a single SELECT.").
			WithHint("Remove the page options, or run one SELECT, WITH, VALUES or TABLE statement.")
	}

	// The whole call is gated before anything runs, so a blocked statement
	// never leaves earlier statements half done.
	if dec.Verdict == guard.Block || (dec.Verdict == guard.NeedsApproval && !req.Approved) {
		for _, cs := range dec.Statements {
			if cs.Verdict == guard.Block || cs.Verdict == guard.NeedsApproval {
				if err := s.record(ctx, c, req, cs.SQL, cs.Kind, "blocked", 0, nil, errs.New(codeFor(dec, cs), cs.Reason)); err != nil {
					res.Warnings = append(res.Warnings, historyWarning(err))
				}
			}
		}
		if dec.Verdict == guard.Block {
			return res, BlockedError(dec)
		}
		return res, errs.New(errs.NeedsApproval, dec.Reason).WithRisk(riskOf(dec)).
			WithNextAction("confirm").WithHint("Run it again with explicit approval (--allow-write --yes).")
	}

	// Second layer: an agent's session is read-only unless it runs a statement a person approved.
	var opts []conn.OpenOption
	if req.Caller.IsAgent() && dec.Verdict != guard.NeedsApproval {
		opts = append(opts, conn.ReadOnly())
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, opts...)
	if err != nil {
		return res, err
	}
	defer func() { _ = sess.Close() }()

	for i, cs := range dec.Statements {
		if cs.Verdict == guard.NeedsApproval { // the gate above let it through only because it was approved
			res.Statements[i].Verdict, res.Statements[i].Approved = guard.Allow, true
		}
		out, err := s.execute(ctx, sess, dialect, req, limit, cs, &res.Statements[i])
		s.recordRun(ctx, c, req, cs, out, err, &res)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

func validate(req *RunRequest) (limit int, err error) {
	if req.Connection == "" {
		return 0, errs.New(errs.InvalidArgument, "A connection is required.").WithDetail("field: connection")
	}
	if req.Timeout < 0 {
		return 0, errs.New(errs.InvalidArgument, "The timeout cannot be negative.").WithDetail("field: timeout")
	}
	limit = req.Limit
	switch {
	case limit == 0:
		limit = DefaultLimit
	case limit < 0 || limit > MaxLimit:
		return 0, errs.Newf(errs.InvalidArgument, "The row limit must be between 1 and %d.", MaxLimit).WithDetail("field: limit")
	}
	if p := req.Page; p != nil {
		if p.Size == 0 {
			p.Size = DefaultPageSize
		}
		if p.No < 1 {
			return 0, errs.New(errs.InvalidArgument, "The page number starts at 1.").WithDetail("field: page")
		}
		if p.Size < 1 || p.Size > MaxPageSize {
			return 0, errs.Newf(errs.InvalidArgument, "The page size must be between 1 and %d.", MaxPageSize).WithDetail("field: pageSize")
		}
	}
	return limit, nil
}

// BlockedError is the refusal for a Decision with verdict Block. Its detail holds the text of the statement
// that was refused, so a caller (the "Fix with AI" flow, an agent) sees the original text and not only the reason.
func BlockedError(dec guard.Decision) *errs.Error {
	e := errs.New(dec.BlockCode, dec.Reason)
	for _, cs := range dec.Statements {
		if cs.Verdict == guard.Block {
			e = e.WithDetail("statement: " + cutText(cs.SQL, 500))
			break
		}
	}
	if dec.BlockCode == errs.SyntaxError {
		return e.WithHint("Fix the text and run it again.")
	}
	return e.WithRisk(riskOf(dec)).WithNextAction("change_mode").
		WithHint("Use a connection in a mode that allows this, or a different connection.")
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func codeFor(dec guard.Decision, cs guard.Classified) errs.Code {
	if cs.Verdict == guard.Block {
		return dec.BlockCode
	}
	return errs.NeedsApproval
}

// riskOf names the kind of the first statement that was not simply allowed.
func riskOf(dec guard.Decision) string {
	for _, cs := range dec.Statements {
		if cs.Verdict != guard.Allow {
			return cs.Kind.String()
		}
	}
	return ""
}

type outcome struct {
	rows     *int64
	duration time.Duration
}

// execute runs one statement and fills in out. On failure out holds whatever was read.
func (s *Service) execute(ctx context.Context, sess driver.Session, dialect domain.Dialect, req RunRequest, limit int, cs guard.Classified, out *StatementResult) (oc outcome, err error) {
	start := s.now()
	defer func() { oc.duration = s.now().Sub(start); out.DurationMs = oc.duration.Milliseconds() }()
	out.Executed = true

	sqlText, want := cs.SQL, limit
	if req.Page != nil {
		pager, ok := sess.(driver.Pager)
		if !ok {
			return oc, errs.New(errs.NotSupported, "This database cannot page results yet.").WithHint("Run without the page options.")
		}
		want = req.Page.Size
		sqlText = pager.WrapPage(cs.SQL, want+1, (req.Page.No-1)*want)
	}

	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	fill := Sources(ctx, sess.Meta(), dialect, cs.SQL) // while the session is free
	cur, err := sess.Query(ctx, driver.Statement{SQL: sqlText})
	if err != nil {
		return oc, err
	}
	defer func() { _ = cur.Close() }()

	if cols := cur.Columns(); len(cols) > 0 {
		out.Columns = cols
		if fill != nil {
			out.Columns = fill(cols)
		}
	}
	rows := make([]domain.Row, 0, min(want+1, 256))
	for done := false; !done && len(rows) <= want; {
		var chunk []domain.Row
		chunk, done, err = cur.Next(min(fetchChunk, want+1-len(rows)))
		rows = append(rows, chunk...)
		if err != nil {
			out.Rows, out.RowCount = rows, len(rows)
			return oc, err
		}
		if done {
			if n, ok := cur.RowsAffected(); ok {
				out.RowsAffected, oc.rows = &n, &n
			}
		}
	}

	more := len(rows) > want
	if more {
		rows = rows[:want]
	}
	for _, r := range rows {
		for _, cell := range r {
			if cell.Truncated {
				out.TruncatedCells++
			}
		}
	}
	out.Rows, out.RowCount = rows, len(rows)
	if len(out.Columns) > 0 {
		n := int64(len(rows))
		oc.rows = &n
	}
	if req.Page != nil {
		out.Page = &PageInfo{No: req.Page.No, Size: want, HasNext: more, FirstRow: (req.Page.No-1)*want + 1}
	} else {
		out.HasMore = more
	}
	return oc, nil
}

// recordRun writes the history entry for an executed statement. A history
// failure never fails the query; it becomes a warning on the result.
func (s *Service) recordRun(ctx context.Context, c domain.Connection, req RunRequest, cs guard.Classified, oc outcome, runErr error, res *RunResult) {
	status := "ok"
	switch errs.CodeOf(runErr) {
	case "":
	case errs.Cancelled:
		status = "cancelled"
	default:
		status = "failed"
	}
	if err := s.record(ctx, c, req, cs.SQL, cs.Kind, status, oc.duration, oc.rows, runErr); err != nil {
		res.Warnings = append(res.Warnings, historyWarning(err))
	}
}

func historyWarning(err error) string {
	return "The history entry could not be saved: " + errs.From(err).Message
}

func (s *Service) record(ctx context.Context, c domain.Connection, req RunRequest, sql string, kind guard.Kind, status string, d time.Duration, rows *int64, runErr error) error {
	e := HistoryEntry{
		ID: s.ids.New(), At: s.now().UTC(), ConnectionID: c.ID, ConnectionName: c.Name,
		Catalog: req.Database, Schema: req.Schema, Kind: historyKind(req.Caller, kind), SQL: sql,
		Status: status, DurationMs: d.Milliseconds(), Rows: rows, Caller: string(req.Caller.Type),
	}
	if runErr != nil {
		pe := errs.From(runErr)
		e.ErrorCode, e.ErrorMessage = string(pe.Code), pe.Message
	}
	// A cancelled run must still be logged, so the write ignores the caller's cancellation.
	return s.history.Add(context.WithoutCancel(ctx), e)
}

func historyKind(c guard.Caller, k guard.Kind) string {
	switch {
	case c.Type == guard.CallerAgent || c.Type == guard.CallerMCP:
		return "agent"
	case c.Type == guard.CallerTask:
		return "task"
	case k == guard.KindAdmin:
		return "admin"
	}
	return "query"
}

// History lists recent entries, newest first. An empty connection means all.
func (s *Service) History(ctx context.Context, connection string, limit int) ([]HistoryEntry, error) {
	if limit < 0 || limit > 1000 {
		return nil, errs.New(errs.InvalidArgument, "The limit must be between 1 and 1000.").WithDetail("field: limit")
	}
	f := HistoryFilter{Limit: limit}
	if connection != "" {
		c, err := s.conns.Resolve(ctx, connection)
		if err != nil {
			return nil, err
		}
		f.ConnectionID = c.ID
	}
	return s.history.List(ctx, f)
}
