package testdata

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
)

// Service plans and runs test data.
type Service struct {
	conns *conn.Service
	tasks *task.Engine
}

// New returns a Service and registers its task kind with the engine.
func New(conns *conn.Service, tasks *task.Engine) *Service {
	s := &Service{conns: conns, tasks: tasks}
	tasks.Register(KindTestData, task.RunnerFunc(s.run))
	return s
}

func checkCaller(c guard.CallerType) error {
	switch c {
	case guard.CallerUI, guard.CallerCLI, guard.CallerTask:
		return nil
	}
	return errs.New(errs.PermissionDenied, "Test data is not available to agents.").
		WithHint("Generating test data is started by a person, from the app or the command line.")
}

func (s *Service) connection(ctx context.Context, id domain.ConnectionID) (domain.Connection, domain.Dialect, error) {
	c, err := s.conns.Resolve(ctx, string(id))
	if err != nil {
		return domain.Connection{}, "", err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return domain.Connection{}, "", err
	}
	return c, d, supportedDialect(d)
}

// Preview plans the run and returns the first rows. It reads the table's structure and its parent tables and
// writes nothing, so it works on a read-only connection.
func (s *Service) Preview(ctx context.Context, spec Spec) (Preview, error) {
	if err := checkCaller(spec.Caller); err != nil {
		return Preview{}, err
	}
	c, d, err := s.connection(ctx, spec.Connection)
	if err != nil {
		return Preview{}, err
	}
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema, conn.ReadOnly())
	if err != nil {
		return Preview{}, err
	}
	defer func() { _ = sess.Close() }()
	p, err := buildPlan(ctx, sess, c, d, spec, nil)
	if err != nil {
		return Preview{}, err
	}
	return p.preview(), nil
}

// writeCheck asks the Guard about the INSERT the run will send. A read-only connection refuses it; an "ask"
// connection needs approval.
func writeCheck(c domain.Connection, d domain.Dialect, caller guard.CallerType, approved bool, insertSQL string) error {
	dec, err := guard.Check(guard.Caller{Type: caller}, c.Mode, d, insertSQL)
	if err != nil {
		return err
	}
	switch {
	case dec.Verdict == guard.Block:
		return errs.New(dec.BlockCode, dec.Reason).WithRisk("write").WithNextAction("change_mode").
			WithHint("Generating test data writes to the database. Use a connection in a mode that allows writes.")
	case dec.Verdict == guard.NeedsApproval && !approved:
		return errs.New(errs.NeedsApproval, dec.Reason).WithRisk("write").WithNextAction("confirm").
			WithHint("Run it again with explicit approval (--yes).")
	}
	return nil
}

// Start plans the run (every error of Preview comes here too), checks that the connection may be written to, and
// queues the task.
func (s *Service) Start(ctx context.Context, spec Spec) (task.Task, error) {
	if err := checkCaller(spec.Caller); err != nil {
		return task.Task{}, err
	}
	c, d, err := s.connection(ctx, spec.Connection)
	if err != nil {
		return task.Task{}, err
	}
	spec.Connection = c.ID
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema, conn.ReadOnly())
	if err != nil {
		return task.Task{}, err
	}
	p, err := buildPlan(ctx, sess, c, d, spec, nil)
	if err == nil {
		var w *transfer.RowWriter
		if w, err = transfer.NewRowWriter(ctx, sess, d, spec.Schema, spec.Table, p.columns(), p.detail.Columns, true); err == nil {
			var stmt string
			if stmt, err = w.InsertSQL(sampleRows(p)); err == nil {
				err = writeCheck(c, d, spec.Caller, spec.Approved, stmt)
			}
		}
	}
	_ = sess.Close()
	if err != nil {
		return task.Task{}, err
	}
	return s.tasks.Submit(ctx, task.NewTask{Kind: KindTestData, Title: "Generate " + itoa(spec.Rows) + " rows for " + spec.Table,
		ConnectionID: c.ID, Spec: spec})
}

func sampleRows(p *plan) [][]transfer.Field {
	n := min(p.spec.Rows, 3)
	rows := make([][]transfer.Field, n)
	for i := range n {
		rows[i] = p.fields(i)
	}
	return rows
}

// checkpoint is where a resumed run continues. Rows are the rows fully written; InFlight is the size of the batch
// that was being sent when the process died (it may or may not have been applied).
type checkpoint struct {
	Rows     int64 `json:"rows"`
	InFlight int   `json:"inFlight,omitempty"`
	// Starts are the first values of the unique number columns, so a resumed run continues the same numbers.
	Starts map[string]int64 `json:"starts,omitempty"`
}

func (s *Service) run(ctx context.Context, h *task.Handle) error {
	var spec Spec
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
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	var cp checkpoint
	if _, err := h.Checkpoint(&cp); err != nil {
		return err
	}
	p, err := buildPlan(ctx, sess, c, d, spec, cp.Starts)
	if err != nil {
		return err
	}
	cp.Starts = p.starts
	w, err := transfer.NewRowWriter(ctx, sess, d, spec.Schema, spec.Table, p.columns(), p.detail.Columns, true)
	if err != nil {
		return err
	}
	// The connection may have changed mode since the task was queued.
	stmt, err := w.InsertSQL(sampleRows(p))
	if err != nil {
		return err
	}
	if err := writeCheck(c, d, spec.Caller, spec.Approved, stmt); err != nil {
		return err
	}
	for _, w := range p.warnings {
		h.Logf("warn", "%s", w)
	}
	h.Logf("info", "Writing %d rows to %s by %s, seed %d, from row %d.", spec.Rows, spec.Table, w.Mode(), spec.Seed, cp.Rows+1)
	total := spec.Rows
	h.SetTotals(&total, nil)

	started := time.Now()
	written := cp.Rows
	skipFirst := cp.InFlight // rows after the checkpoint that may already be in the table
	for next := cp.Rows; next < spec.Rows; {
		n := min(int64(w.BatchRows()), spec.Rows-next)
		inDoubt := skipFirst > 0
		if inDoubt {
			n = min(n, int64(skipFirst))
		}
		rows := make([][]transfer.Field, n)
		for i := range n {
			rows[i] = p.fields(next + i)
		}
		cp.Rows, cp.InFlight = next, int(n)
		if err := h.SaveCheckpoint(cp); err != nil {
			return err
		}
		if _, err := w.Write(ctx, rows, inDoubt, next+1); err != nil {
			return failedAt(err, next+1, next+n, next)
		}
		next += n
		written = next
		if inDoubt {
			skipFirst -= int(n)
		}
		cp.Rows, cp.InFlight = next, 0
		if err := h.SaveCheckpoint(cp); err != nil {
			return err
		}
		h.SetProgress(next, 0)
		if err := ctx.Err(); err != nil {
			return errs.From(err)
		}
	}
	res := Result{Rows: spec.Rows, Written: written, Seed: spec.Seed, Mode: w.Mode(), Warnings: p.warnings}
	for _, c := range p.cols {
		res.Columns = append(res.Columns, c.info.Name)
	}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	h.SetResult(res)
	h.Logf("info", "Wrote %d rows in %s.", written, time.Since(started).Round(time.Millisecond))
	return nil
}

// failedAt says which rows a failed batch held and how many were written before it.
func failedAt(err error, from, to, before int64) error {
	e := errs.From(err)
	msg := e.Message
	return errs.Wrap(e.Code, "Rows "+itoa(from)+" to "+itoa(to)+" could not be written ("+itoa(before)+" rows before them are in the table): "+msg, err).
		WithHint("Fix the cause, or run again with another seed. Rows already written stay; resume continues after them.")
}
