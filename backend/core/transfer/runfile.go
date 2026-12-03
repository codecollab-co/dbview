package transfer

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver"
)

// FileError is one statement of a run-file task that failed or was refused.
type FileError struct {
	Statement int    `json:"statement"`
	Line      int    `json:"line"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	SQL       string `json:"sql"` // the start of the statement
}

// RunFileResult is the summary stored on a finished run-file task.
type RunFileResult struct {
	Statements   int64       `json:"statements"` // run successfully
	Failed       int64       `json:"failed"`
	Skipped      int64       `json:"skipped"` // comments, MySQL executable comments, psql commands
	RowsAffected int64       `json:"rowsAffected"`
	Errors       []FileError `json:"errors,omitempty"` // the first 50
	Warnings     []string    `json:"warnings,omitempty"`
}

// fileCheckpoint is where a resumed run-file continues: at the start of the next statement.
type fileCheckpoint struct {
	Offset       int64  `json:"offset"` // bytes of the text before it
	Line         int    `json:"line"`
	Index        int    `json:"index"`
	Delim        string `json:"delim,omitempty"`
	Done         int64  `json:"done"`
	Failed       int64  `json:"failed"`
	Skipped      int64  `json:"skipped"`
	RowsAffected int64  `json:"rowsAffected"`
}

const (
	maxFileErrors   = 50
	maxLoggedErrors = 200
	fileCheckEvery  = 100
)

func (s *Service) runFile(ctx context.Context, h *task.Handle) error {
	var spec RunFileSpec
	if err := h.Spec(&spec); err != nil {
		return err
	}
	c, err := s.conns.Get(ctx, spec.Connection)
	if err != nil {
		return err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return err
	}
	if err := sqlDialect(d); err != nil {
		return err
	}
	src, err := openSource(spec.Path, "")
	if err != nil {
		return err
	}
	defer src.close()
	size := src.size
	h.SetTotals(nil, &size)

	var cp fileCheckpoint
	resumed, err := h.Checkpoint(&cp)
	if err != nil {
		return err
	}
	if resumed && spec.Transaction {
		cp = fileCheckpoint{} // a transaction was rolled back with the stop: start again
	}
	if cp.Offset > 0 {
		if _, err := io.CopyN(io.Discard, src.text, cp.Offset); err != nil {
			return errs.Wrap(errs.Conflict, "The file is shorter than the checkpoint says, so it changed since the task stopped.", err)
		}
		h.Logf("info", "Continuing at statement %d (line %d).", cp.Index+1, cp.Line)
		if !spec.Transaction {
			h.Logf("warn", "Up to %d statements before the stop may already have run and will run again; a statement that is not safe to repeat will fail.", fileCheckEvery)
		}
	}
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	copier, _ := sess.(driver.Copier)

	sr := newScriptReader(src.text, d, cp.Offset, cp.Line, cp.Index, cp.Delim)
	res := RunFileResult{Statements: cp.Done, Failed: cp.Failed, Skipped: cp.Skipped, RowsAffected: cp.RowsAffected}
	save := func(at int64, line, index int) error {
		cp = fileCheckpoint{Offset: at, Line: line, Index: index, Delim: string(sr.delim), Done: res.Statements, Failed: res.Failed, Skipped: res.Skipped, RowsAffected: res.RowsAffected}
		return h.SaveCheckpoint(cp)
	}
	replayEnd := -1 // statements up to this index may be repeats of ones that ran before a stop
	if resumed && !spec.Transaction {
		replayEnd = cp.Index + fileCheckEvery
	}
	inTx := false
	if spec.Transaction {
		begin := "BEGIN"
		if isMySQLFamily(d) {
			begin = "START TRANSACTION"
		}
		if _, _, err := execCount(ctx, sess, begin); err != nil {
			return err
		}
		inTx = true
	}
	rollback := func() {
		if inTx {
			_, _, _ = execCount(context.WithoutCancel(ctx), sess, "ROLLBACK")
			inTx = false
		}
	}

	var (
		lastSave = time.Now()
		sinceCP  int
		logged   int
	)
	for {
		startOff, startLine, startIdx := sr.off, sr.line, sr.index
		st, err := sr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			rollback()
			_ = save(startOff, startLine, startIdx)
			return err
		}
		if st.Skip != "" {
			res.Skipped++
			if len(res.Warnings) < 20 {
				w := fmt.Sprintf("Line %d skipped: %s.", st.Line, st.Skip)
				res.Warnings = append(res.Warnings, w)
				h.Logf("warn", "%s", w)
			}
			continue
		}
		stmtErr := s.runStatement(ctx, sess, copier, c.Mode, d, spec, st, &res)
		if stmtErr != nil && st.Index <= replayEnd && (errs.CodeOf(stmtErr) == errs.ConstraintViolation || errs.CodeOf(stmtErr) == errs.Conflict) {
			// Just after a resume, the statements the checkpoint had not yet recorded run a second time. A duplicate key or an
			// existing object here means the first run got there before the stop, so the statement counts as done.
			res.Skipped++
			h.Logf("warn", "Statement %d (line %d) was already applied before the stop: %s", st.Index, st.Line, errs.From(stmtErr).Message)
			stmtErr = nil
		}
		if stmtErr != nil {
			if isApproval(stmtErr) || ctx.Err() != nil || fatalFile(stmtErr) {
				rollback()
				_ = save(startOff, startLine, startIdx) // the statement in flight is tried again on resume
				return stmtErr
			}
			pe := errs.From(stmtErr)
			res.Failed++
			fe := FileError{Statement: st.Index, Line: st.Line, Code: string(pe.Code), Message: pe.Message, SQL: excerpt(st.Text)}
			if len(res.Errors) < maxFileErrors {
				res.Errors = append(res.Errors, fe)
			}
			if logged < maxLoggedErrors {
				logged++
				h.Logf("error", "Statement %d (line %d) failed: %s", st.Index, st.Line, pe.Message)
			}
			if spec.OnError != "continue" {
				rollback()
				_ = save(startOff, startLine, startIdx)
				h.SetResult(res)
				return errs.New(pe.Code, fmt.Sprintf("Statement %d (line %d) failed: %s", st.Index, st.Line, pe.Message)).
					WithHint("Fix the statement and resume the task, or run the file with --on-error continue.")
			}
		}
		sinceCP++
		if sinceCP >= fileCheckEvery || time.Since(lastSave) > 500*time.Millisecond {
			h.SetProgress(res.Statements, src.counter.n)
			if !spec.Transaction {
				if err := save(sr.off, sr.line, sr.index); err != nil {
					return err
				}
			}
			sinceCP, lastSave = 0, time.Now()
		}
	}
	if inTx {
		if _, _, err := execCount(ctx, sess, "COMMIT"); err != nil {
			return err
		}
	}
	if !spec.Transaction {
		if err := save(sr.off, sr.line, sr.index); err != nil {
			return err
		}
	}
	h.SetProgress(res.Statements, size)
	h.SetResult(res)
	h.Logf("info", "Ran %d statements: %d failed, %d skipped, %d rows affected.", res.Statements, res.Failed, res.Skipped, res.RowsAffected)
	if res.Failed > 0 {
		return errs.Newf(errs.TaskFailed, "%d statements failed; the others ran.", res.Failed).WithHint("The task log lists the failures.")
	}
	return nil
}

func isApproval(err error) bool { return errs.CodeOf(err) == errs.NeedsApproval }

// fatalFile is an error that no later statement can avoid (the connection is gone, the Guard is closed to the whole file).
func fatalFile(err error) bool {
	switch errs.CodeOf(err) {
	case errs.ConnFailed, errs.SessionClosed, errs.AuthFailed, errs.TunnelFailed, errs.Timeout, errs.Cancelled, errs.Internal:
		return true
	}
	return false
}

func excerpt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "..."
	}
	return s
}

// runStatement checks one statement with the Guard and runs it.
func (s *Service) runStatement(ctx context.Context, sess driver.Session, copier driver.Copier, mode domain.AccessMode, d domain.Dialect, spec RunFileSpec, st scriptStatement, res *RunFileResult) error {
	dec, err := guard.Check(guard.Caller{Type: spec.Caller}, mode, d, st.Text)
	if err != nil {
		if errs.CodeOf(err) == errs.InvalidArgument && strings.Contains(err.Error(), "no SQL") { // only comments
			res.Skipped++
			return nil
		}
		return err
	}
	switch {
	case dec.Verdict == guard.Block:
		return errs.New(dec.BlockCode, dec.Reason).WithRisk(dec.Statements[0].Kind.String()).
			WithHint("Use a connection in a mode that allows this, or remove the statement from the file.")
	case dec.Verdict == guard.NeedsApproval && !spec.Approved:
		return errs.New(errs.NeedsApproval, dec.Reason).WithRisk(dec.Statements[0].Kind.String()).WithNextAction("confirm").
			WithHint("Start the run again with approval (--allow-write --yes).")
	}
	if st.Copy != nil {
		if copier == nil {
			return errs.New(errs.NotSupported, "This connection cannot run COPY ... FROM STDIN.")
		}
		n, err := copier.CopyFromStdin(ctx, st.Text, st.Copy)
		if err != nil {
			return err
		}
		res.Statements++
		res.RowsAffected += n
		return nil
	}
	n, ok, err := execCount(ctx, sess, st.Text)
	if err != nil {
		return err
	}
	res.Statements++
	if ok {
		res.RowsAffected += n
	}
	return nil
}
