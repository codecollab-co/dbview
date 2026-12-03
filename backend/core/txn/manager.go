package txn

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// Manager keeps sessions open between calls so a transaction can span several commands: the runtime holds
// them for the CLI. A session is named per connection (default "default").
type Manager struct {
	conns   *conn.Service
	history query.History
	ids     domain.IDGenerator
	now     func() time.Time
	// Idle returns the idle timeout for new transactions; nil means DefaultIdleTimeout.
	idle func(context.Context) time.Duration

	mu      sync.Mutex
	pinned  map[string]*pinned
	notices map[string]string
}

type pinned struct {
	run    sync.Mutex // one statement or control call at a time
	key    string
	conn   domain.Connection
	sess   driver.Session
	tx     *Tx
	caller guard.Caller
}

// status is the transaction state as the CLI shows it: a transaction the manager holds open is always a manual one.
func (p *pinned) status() Status {
	st := p.tx.Status()
	st.Manual = st.Manual || st.Open
	return st
}

// NewManager returns a Manager. idle may be nil.
func NewManager(conns *conn.Service, history query.History, ids domain.IDGenerator, now func() time.Time, idle func(context.Context) time.Duration) *Manager {
	return &Manager{conns: conns, history: history, ids: ids, now: now, idle: idle, pinned: map[string]*pinned{}, notices: map[string]string{}}
}

// Info is one open transaction session.
type Info struct {
	Connection string `json:"connection"`
	Session    string `json:"session"`
	Status     Status `json:"status"`
}

func sessionName(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

func (m *Manager) lookup(key string) *pinned {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pinned[key]
}

// RunOptions chooses the session a Run uses.
type RunOptions struct {
	Session string
	// Begin opens a transaction first when none is open (the first statement of manual mode).
	Begin bool
}

// Run checks SQL with the Guard and runs it on the session pinned for the connection, opening it when needed. With
// Begin, a transaction is opened first and stays open after the call.
func (m *Manager) Run(ctx context.Context, req query.RunRequest, opt RunOptions) (query.RunResult, Status, error) {
	c, err := m.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return query.RunResult{}, Status{}, err
	}
	d, err := m.conns.Dialect(c)
	if err != nil {
		return query.RunResult{}, Status{}, err
	}
	dec, err := guard.Check(req.Caller, c.Mode, d, req.SQL)
	if err != nil {
		return query.RunResult{}, Status{}, err
	}
	res := query.RunResult{DryRun: req.DryRun, Statements: make([]query.StatementResult, len(dec.Statements))}
	for i, cs := range dec.Statements {
		res.Statements[i] = query.StatementResult{Index: i + 1, SQL: cs.SQL, Kind: cs.Kind, Verdict: cs.Verdict, Reason: cs.Reason,
			Columns: []domain.Column{}, Rows: []domain.Row{}}
	}
	if req.DryRun {
		return res, Status{}, nil
	}
	if dec.Verdict == guard.Block {
		return res, Status{}, errs.New(dec.BlockCode, dec.Reason).WithNextAction("change_mode").
			WithHint("Use a connection in a mode that allows this, or a different connection.")
	}
	if dec.Verdict == guard.NeedsApproval && !req.Approved {
		return res, Status{}, errs.New(errs.NeedsApproval, dec.Reason).WithNextAction("confirm").
			WithHint("Run it again with explicit approval (--allow-write --yes).")
	}

	p, err := m.pin(ctx, c, d, req, opt.Session)
	if err != nil {
		return res, Status{}, err
	}
	p.run.Lock()
	defer p.run.Unlock()
	if opt.Begin && !p.tx.Status().Open {
		if err := p.tx.Begin(ctx); err != nil {
			return res, p.status(), err
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = query.DefaultLimit
	}
	for i, cs := range dec.Statements {
		if cs.Verdict == guard.NeedsApproval { // the gate above let it through only because it was approved
			res.Statements[i].Verdict, res.Statements[i].Approved = guard.Allow, true
		}
		start := m.now()
		err := execStatement(ctx, p.sess, cs.SQL, limit, req.Timeout, &res.Statements[i])
		res.Statements[i].DurationMs = m.now().Sub(start).Milliseconds()
		p.tx.Observe(cs.SQL, err)
		m.record(ctx, c, req, cs, res.Statements[i], err, m.now().Sub(start))
		if err != nil {
			return res, p.status(), err
		}
	}
	return res, p.status(), nil
}

func (m *Manager) pin(ctx context.Context, c domain.Connection, d domain.Dialect, req query.RunRequest, name string) (*pinned, error) {
	key := string(c.ID) + "/" + sessionName(name)
	m.mu.Lock()
	if p, ok := m.pinned[key]; ok {
		m.mu.Unlock()
		return p, nil
	}
	m.mu.Unlock()
	var opts []conn.OpenOption
	if req.Caller.IsAgent() {
		opts = append(opts, conn.ReadOnly())
	}
	sess, err := m.conns.Open(ctx, c, req.Database, req.Schema, opts...)
	if err != nil {
		return nil, err
	}
	idle := DefaultIdleTimeout
	if m.idle != nil {
		idle = m.idle(ctx)
	}
	p := &pinned{key: key, conn: c, sess: sess, caller: req.Caller}
	p.tx = New(Config{Session: func() driver.Session { return sess }, Dialect: d, Mode: c.Mode, Caller: req.Caller, Now: m.now,
		IdleTimeout: idle, OnExpire: func(st Status, err error) { m.expired(p, st, err) }})
	m.mu.Lock()
	defer m.mu.Unlock()
	if other, ok := m.pinned[key]; ok { // lost a race with a parallel call
		_ = sess.Close()
		return other, nil
	}
	m.pinned[key] = p
	return p, nil
}

// expired drops a session whose transaction the idle timeout rolled back, and leaves a note for the next call.
func (m *Manager) expired(p *pinned, st Status, err error) {
	msg := "The transaction was rolled back after " + (time.Duration(st.IdleTimeoutMs) * time.Millisecond).String() + " without a statement (" + itoa(st.Statements) + " statement(s) lost)."
	if err != nil {
		msg += " The rollback itself failed: " + errs.From(err).Message
	}
	m.mu.Lock()
	delete(m.pinned, p.key)
	m.notices[p.key] = msg
	m.mu.Unlock()
	_ = p.sess.Close()
}

// Action is a transaction control request.
type Action string

// The control actions.
const (
	ActionBegin      Action = "begin"
	ActionCommit     Action = "commit"
	ActionRollback   Action = "rollback"
	ActionSavepoint  Action = "savepoint"
	ActionRollbackTo Action = "rollback-to"
	ActionRelease    Action = "release"
	ActionStatus     Action = "status"
)

// Control commits, rolls back, sets savepoints or reports the status of a pinned session. A finished transaction
// closes its session, so nothing stays open by accident.
func (m *Manager) Control(ctx context.Context, connection, session string, act Action, name string) (Status, error) {
	c, err := m.conns.Resolve(ctx, connection)
	if err != nil {
		return Status{}, err
	}
	key := string(c.ID) + "/" + sessionName(session)
	p := m.lookup(key)
	if p == nil {
		m.mu.Lock()
		note := m.notices[key]
		if act != ActionStatus {
			delete(m.notices, key)
		}
		m.mu.Unlock()
		if act == ActionStatus {
			return Status{}, nil
		}
		msg := "There is no open transaction session for this connection."
		if note != "" {
			msg = note
		}
		return Status{}, errs.New(errs.NotFound, msg).WithHint("Start one with `dbview sql query <connection> --manual --sql ...`.")
	}
	p.run.Lock()
	defer p.run.Unlock()
	if act == ActionStatus && p.tx.Status().Open {
		// a dead connection cannot hold a transaction: the server rolled it back
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = p.sess.Ping(pctx)
		cancel()
		if connLost(err) {
			return m.lost(p), nil
		}
		err = nil
	}
	switch act {
	case ActionStatus:
	case ActionBegin:
		err = p.tx.Begin(ctx)
	case ActionCommit:
		err = p.tx.Commit(ctx)
	case ActionRollback:
		err = p.tx.Rollback(ctx)
	case ActionSavepoint:
		err = p.tx.Savepoint(ctx, name)
	case ActionRollbackTo:
		err = p.tx.RollbackTo(ctx, name)
	case ActionRelease:
		err = p.tx.Release(ctx, name)
	default:
		err = errs.Newf(errs.InvalidArgument, "Unknown transaction action %q.", string(act))
	}
	if connLost(err) {
		st := m.lost(p)
		if act == ActionRollback { // the server already rolled it back, which is what was asked
			return st, nil
		}
		return st, errs.New(errs.ConnFailed, st.Note).WithHint("Run the statements again in a new transaction.")
	}
	st := p.status()
	if err == nil && !st.Open && (act == ActionCommit || act == ActionRollback) {
		m.drop(p)
	}
	return st, err
}

// connLost reports a failure that means the session's connection is dead.
func connLost(err error) bool {
	c := errs.CodeOf(err)
	return c == errs.ConnFailed || c == errs.SessionClosed
}

// lost forgets a session whose connection died; the server rolled its transaction back. The returned status
// is the closed one, with a note saying what happened.
func (m *Manager) lost(p *pinned) Status {
	n := p.tx.Status().Statements
	m.drop(p)
	st := p.status()
	st.Note = "The connection to the database was lost, so the server rolled the transaction back (" + itoa(n) + " statement(s) lost)."
	return st
}

func (m *Manager) drop(p *pinned) {
	m.mu.Lock()
	delete(m.pinned, p.key)
	m.mu.Unlock()
	_, _ = p.tx.Close(context.Background())
	_ = p.sess.Close()
}

// List returns the open transaction sessions, by connection name.
func (m *Manager) List() []Info {
	m.mu.Lock()
	all := make([]*pinned, 0, len(m.pinned))
	for _, p := range m.pinned {
		all = append(all, p)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(all))
	for _, p := range all {
		_, name, _ := cutLast(p.key)
		out = append(out, Info{Connection: p.conn.Name, Session: name, Status: p.status()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Connection+out[i].Session < out[j].Connection+out[j].Session })
	return out
}

func cutLast(s string) (string, string, bool) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// CloseAll rolls back every open transaction and closes the sessions. It returns one warning per transaction
// that was still open.
func (m *Manager) CloseAll(ctx context.Context) []string {
	m.mu.Lock()
	all := make([]*pinned, 0, len(m.pinned))
	for _, p := range m.pinned {
		all = append(all, p)
	}
	m.pinned = map[string]*pinned{}
	m.mu.Unlock()
	var warns []string
	for _, p := range all {
		p.run.Lock()
		res, _ := p.tx.Close(ctx)
		if res.Warning != "" {
			warns = append(warns, p.conn.Name+": "+res.Warning)
		}
		_ = p.sess.Close()
		p.run.Unlock()
	}
	return warns
}

// execStatement runs one statement on the session and fills out; a failure leaves what was read.
func execStatement(ctx context.Context, sess driver.Session, sql string, limit int, timeout time.Duration, out *query.StatementResult) error {
	out.Executed = true
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cur, err := sess.Query(ctx, driver.Statement{SQL: sql})
	if err != nil {
		return err
	}
	defer func() { _ = cur.Close() }()
	if cols := cur.Columns(); len(cols) > 0 {
		out.Columns = cols
	}
	rows := make([]domain.Row, 0, min(limit+1, 256))
	for done := false; !done && len(rows) <= limit; {
		var chunk []domain.Row
		chunk, done, err = cur.Next(min(500, limit+1-len(rows)))
		rows = append(rows, chunk...)
		if err != nil {
			out.Rows, out.RowCount = rows, len(rows)
			return err
		}
		if done {
			if n, ok := cur.RowsAffected(); ok {
				out.RowsAffected = &n
			}
		}
	}
	if more := len(rows) > limit; more {
		rows, out.HasMore = rows[:limit], true
	}
	for _, r := range rows {
		for _, cell := range r {
			if cell.Truncated {
				out.TruncatedCells++
			}
		}
	}
	out.Rows, out.RowCount = rows, len(rows)
	return nil
}

func (m *Manager) record(ctx context.Context, c domain.Connection, req query.RunRequest, cs guard.Classified, st query.StatementResult, runErr error, d time.Duration) {
	status := "ok"
	if runErr != nil {
		status = "failed"
		if errs.CodeOf(runErr) == errs.Cancelled {
			status = "cancelled"
		}
	}
	e := query.HistoryEntry{ID: m.ids.New(), At: m.now().UTC(), ConnectionID: c.ID, ConnectionName: c.Name, Catalog: req.Database, Schema: req.Schema,
		Kind: "query", SQL: cs.SQL, Status: status, DurationMs: d.Milliseconds(), Caller: string(req.Caller.Type)}
	if cs.Kind == guard.KindAdmin {
		e.Kind = "admin"
	}
	if st.RowsAffected != nil {
		e.Rows = st.RowsAffected
	} else if len(st.Columns) > 0 {
		n := int64(st.RowCount)
		e.Rows = &n
	}
	if runErr != nil {
		pe := errs.From(runErr)
		e.ErrorCode, e.ErrorMessage = string(pe.Code), pe.Message
	}
	_ = m.history.Add(context.WithoutCancel(ctx), e)
}
