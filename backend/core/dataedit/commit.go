package dataedit

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// Row states in a preview and a commit.
const (
	StatusOK         = "ok"          // the statement will run (preview) or ran (commit)
	StatusMissing    = "missing"     // no row matches: it was deleted or changed since it was read
	StatusAmbiguous  = "ambiguous"   // more than one row matches the key columns
	StatusFailed     = "failed"      // the database refused the statement
	StatusRolledBack = "rolled-back" // it ran, then the commit was undone because another change failed
	StatusSkipped    = "skipped"     // it never ran, because an earlier change failed
)

// PreviewRow is one staged change as it will run.
type PreviewRow struct {
	Statement
	// Matches is how many rows the key (and old values) match right now; nil for inserts.
	Matches *int   `json:"matches,omitempty"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// Preview is the exact SQL of an edit, the rows it will touch, and what the Guard says about it.
type Preview struct {
	EditID string       `json:"editId"`
	Rows   []PreviewRow `json:"rows"`
	// Verdict is the Guard's decision for the whole edit: allow, needs-approval or block.
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
	// Ready is true when every row matches as expected and the Guard does not block.
	Ready    bool     `json:"ready"`
	Warnings []string `json:"warnings,omitempty"`
}

// Preview shows the statements without running them. Update and delete rows are counted with a read-only
// SELECT, so a row that was already changed or deleted shows up as "missing" before anything is written.
func (s *Service) Preview(ctx context.Context, id string, caller guard.Caller) (Preview, error) {
	e, err := s.get(id)
	if err != nil {
		return Preview{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	d, err := s.conns.Dialect(e.connection)
	if err != nil {
		return Preview{}, err
	}
	c, err := s.conns.Get(ctx, e.connection.ID) // the mode may have changed since the edit was opened
	if err != nil {
		return Preview{}, err
	}
	stmts := e.statements(d)
	p := Preview{EditID: id, Rows: make([]PreviewRow, len(stmts)), Warnings: e.warnings, Verdict: guard.Allow.String()}
	if len(stmts) > 0 {
		dec, err := decide(caller, c, d, stmts)
		if err != nil {
			return Preview{}, err
		}
		p.Verdict, p.Reason = dec.Verdict.String(), dec.Reason
	}
	ready := p.Verdict != guard.Block.String() && len(stmts) > 0
	var sess driver.Session
	for i, st := range stmts {
		p.Rows[i] = PreviewRow{Statement: st, Status: StatusOK}
		if st.CountSQL == "" {
			continue
		}
		if sess == nil {
			if sess, err = s.conns.Open(ctx, c, e.database, e.schema, conn.ReadOnly()); err != nil {
				return Preview{}, err
			}
			defer func() { _ = sess.Close() }()
		}
		rows, err := collect(ctx, sess, st.CountSQL, st.FindArgs...)
		if err != nil {
			return Preview{}, err
		}
		n := int(rows[0][0].Int)
		p.Rows[i].Matches = &n
		switch {
		case n == 0:
			p.Rows[i].Status, p.Rows[i].Message = StatusMissing, "No row matches. It was deleted or changed after it was read."
		case n > 1:
			p.Rows[i].Status, p.Rows[i].Message = StatusAmbiguous, "More than one row matches the key columns; this change would be refused."
		}
		ready = ready && p.Rows[i].Status == StatusOK
	}
	p.Ready = ready
	return p, nil
}

// RowResult is the outcome of one staged change.
type RowResult struct {
	Change       int       `json:"change"`
	Op           Op        `json:"op"`
	Status       string    `json:"status"`
	RowsAffected int64     `json:"rowsAffected"`
	Error        *RowError `json:"error,omitempty"`
}

// RowError says why a change failed.
type RowError struct {
	Code    errs.Code `json:"code"`
	Message string    `json:"message"`
}

// CommitResult is the outcome of Commit. Committed is true only when every change was written.
type CommitResult struct {
	EditID     string      `json:"editId"`
	Committed  bool        `json:"committed"`
	Rows       []RowResult `json:"rows"`
	DurationMs int64       `json:"durationMs"`
}

// CommitRequest runs the staged changes of an edit.
type CommitRequest struct {
	EditID string
	Caller guard.Caller
	// Confirm is the caller's explicit yes. It is needed when the Guard asks for approval: an `ask` connection,
	// or a CLI caller on a `full` one.
	Confirm bool
	// Progress is called after each statement with the number done and the total.
	Progress func(done, total int)
}

// Commit writes the staged changes in one transaction. Each update and delete first locks and counts the rows its
// WHERE clause finds; it must be exactly one (the old values in the WHERE catch a row someone else changed).
// Any failure rolls everything back. Repeating a finished commit returns its stored result.
func (s *Service) Commit(ctx context.Context, req CommitRequest) (CommitResult, error) {
	e, err := s.get(req.EditID)
	if err != nil {
		return CommitResult{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.result != nil {
		return *e.result, nil
	}
	if len(e.compiled) == 0 {
		return CommitResult{}, errs.New(errs.InvalidArgument, "Nothing is staged.").WithHint("Stage a change first.")
	}
	d, err := s.conns.Dialect(e.connection)
	if err != nil {
		return CommitResult{}, err
	}
	c, err := s.conns.Get(ctx, e.connection.ID)
	if err != nil {
		return CommitResult{}, err
	}
	stmts := e.statements(d)
	dec, err := decide(req.Caller, c, d, stmts)
	if err != nil {
		return CommitResult{}, err
	}
	if dec.Verdict == guard.Block || (dec.Verdict == guard.NeedsApproval && !req.Confirm) {
		for _, st := range stmts {
			s.record(ctx, c, req.Caller, e.database, e.schema, st.SQL, "blocked", nil, errs.New(errs.ReadonlyBlocked, dec.Reason), 0)
		}
		if dec.Verdict == guard.Block {
			return CommitResult{}, errs.New(dec.BlockCode, dec.Reason).WithRisk("write").
				WithNextAction("change_mode").WithHint("Use a connection in a mode that allows editing, or a different connection.")
		}
		return CommitResult{}, errs.New(errs.NeedsApproval, dec.Reason).WithRisk("write").
			WithNextAction("confirm").WithHint("Confirm to write the changes (CLI: --yes).")
	}

	start := s.now()
	res := CommitResult{EditID: e.id, Rows: make([]RowResult, len(stmts))}
	for i, st := range stmts {
		res.Rows[i] = RowResult{Change: i, Op: st.Op, Status: StatusSkipped}
	}
	sess, err := s.conns.Open(ctx, c, e.database, e.schema)
	if err != nil {
		return CommitResult{}, err
	}
	defer func() { _ = sess.Close() }()

	begin := "BEGIN"
	switch d {
	case domain.DialectMySQL, domain.DialectMariaDB:
		begin = "START TRANSACTION"
	case domain.DialectSQLite:
		begin = "BEGIN IMMEDIATE" // take the write lock now, so no other writer slips in between check and write
	}
	if _, err := run(ctx, sess, begin); err != nil {
		return CommitResult{}, err
	}
	failed := -1
	var failure error
	for i, st := range stmts {
		began := s.now()
		n, err := s.runOne(ctx, sess, d, e, st)
		res.Rows[i].RowsAffected = n
		if err != nil {
			failed, failure = i, err
			res.Rows[i].Status = rowStatus(err)
			pe := errs.From(err)
			res.Rows[i].Error = &RowError{Code: pe.Code, Message: pe.Message}
			s.record(ctx, c, req.Caller, e.database, e.schema, st.SQL, "failed", nil, err, s.now().Sub(began))
			break
		}
		res.Rows[i].Status = StatusOK
		if req.Progress != nil {
			req.Progress(i+1, len(stmts))
		}
	}
	end := "COMMIT"
	if failed >= 0 || ctx.Err() != nil {
		end = "ROLLBACK"
	}
	if _, endErr := run(context.WithoutCancel(ctx), sess, end); endErr != nil && failure == nil {
		failure, failed = endErr, len(stmts) // the commit itself failed (a deferred constraint, say)
	}
	if failure == nil && ctx.Err() != nil {
		failure, failed = errs.From(ctx.Err()), len(stmts)
	}
	res.DurationMs = s.now().Sub(start).Milliseconds()
	if failure != nil {
		for i := range res.Rows {
			if res.Rows[i].Status == StatusOK {
				res.Rows[i].Status = StatusRolledBack
			}
		}
		if failed < len(stmts) { // a failed statement names its change; a failed COMMIT does not
			failure = errs.From(failure).WithDetail(strings.TrimSpace("change " + itoa(failed+1) + " of " + itoa(len(stmts)) + ". " + errs.From(failure).Detail))
		}
		return res, failure
	}
	for i, st := range stmts {
		n := res.Rows[i].RowsAffected
		s.record(ctx, c, req.Caller, e.database, e.schema, st.SQL, "ok", &n, nil, 0)
	}
	res.Committed = true
	e.result = &res
	e.changes, e.compiled, e.warnings = nil, nil, nil // what was written is no longer pending; staging again starts a new set
	return res, nil
}

func rowStatus(err error) string {
	switch errs.CodeOf(err) {
	case errs.Conflict:
		return StatusMissing
	}
	return StatusFailed
}

// run executes one statement and returns the affected rows.
func run(ctx context.Context, sess driver.Session, sql string, args ...domain.Cell) (int64, error) {
	cur, err := sess.Query(ctx, driver.Statement{SQL: sql, Args: args})
	if err != nil {
		return 0, err
	}
	defer func() { _ = cur.Close() }()
	for {
		_, done, err := cur.Next(500)
		if err != nil {
			return 0, err
		}
		if done {
			n, _ := cur.RowsAffected()
			return n, nil
		}
	}
}

// runOne locks and checks the target rows of an update or delete, then runs the statement and checks the count.
func (s *Service) runOne(ctx context.Context, sess driver.Session, d domain.Dialect, e *edit, st Statement) (int64, error) {
	if st.LockSQL != "" {
		rows, err := collect(ctx, sess, st.LockSQL, st.FindArgs...)
		if err != nil {
			return 0, err
		}
		switch n := len(rows); {
		case n == 0:
			return 0, errs.New(errs.Conflict, "No row matches any more: it was deleted or changed by someone else.").
				WithHint("Reload the rows and make the change again.")
		case n > 1:
			return 0, errs.New(errs.Conflict, "The key columns match more than one row, so the change was refused.").
				WithHint("Choose columns that identify one row.")
		}
	}
	n, err := run(ctx, sess, st.SQL, st.Args...)
	if err != nil {
		return 0, err
	}
	// MySQL and MariaDB count changed rows, so an update that sets the values a row already holds reports 0.
	mysqlNoop := st.Op == OpUpdate && n == 0 && (d == domain.DialectMySQL || d == domain.DialectMariaDB)
	if n != int64(st.Expect) && !mysqlNoop {
		return n, errs.Newf(errs.Conflict, "The statement changed %d rows; exactly %d was expected.", n, st.Expect)
	}
	return n, nil
}

// ApplyRequest is Open, Stage, Preview and (unless dryRun) Commit for one change file. It leaves nothing open.
type ApplyRequest struct {
	OpenRequest
	KeyColumns []string     `json:"keyColumns,omitempty"`
	AcceptRisk bool         `json:"acceptRisk,omitempty"`
	Changes    []Change     `json:"changes"`
	DryRun     bool         `json:"dryRun,omitempty"`
	Caller     guard.Caller `json:"-"`
	Confirm    bool         `json:"-"`
}

// ApplyResult holds the preview, and the commit unless it was a dry run.
type ApplyResult struct {
	Preview Preview       `json:"preview"`
	Commit  *CommitResult `json:"commit,omitempty"`
	DryRun  bool          `json:"dryRun"`
}

// Apply runs a whole change file. A failed commit returns the result with the error.
func (s *Service) Apply(ctx context.Context, req ApplyRequest) (ApplyResult, error) {
	info, err := s.Open(ctx, req.OpenRequest)
	if err != nil {
		return ApplyResult{}, err
	}
	defer s.Discard(info.ID)
	if len(req.KeyColumns) > 0 {
		if _, err := s.SetKey(info.ID, req.KeyColumns, req.AcceptRisk); err != nil {
			return ApplyResult{}, err
		}
	}
	if _, err := s.Stage(info.ID, req.Changes...); err != nil {
		return ApplyResult{}, err
	}
	pv, err := s.Preview(ctx, info.ID, req.Caller)
	if err != nil {
		return ApplyResult{}, err
	}
	out := ApplyResult{Preview: pv, DryRun: req.DryRun}
	if req.DryRun {
		return out, nil
	}
	cr, err := s.Commit(ctx, CommitRequest{EditID: info.ID, Caller: req.Caller, Confirm: req.Confirm})
	if len(cr.Rows) > 0 {
		out.Commit = &cr
	}
	return out, err
}
