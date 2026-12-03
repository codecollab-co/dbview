// Package txn is manual transaction mode for a session: begin, commit, rollback, savepoints, a status
// (open since, statements run), an idle timeout that rolls back, and a rollback with a warning on close.
package txn

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// DefaultIdleTimeout is how long a transaction may sit idle before it is rolled back. An open transaction holds
// locks, so forgetting one is not harmless.
const DefaultIdleTimeout = 15 * time.Minute

// Config says how a Tx reaches its session.
type Config struct {
	// Session returns the driver session the transaction lives on. It is a function because the app replaces a
	// session when its scope changes (and refuses to while a transaction is open).
	Session func() driver.Session
	Dialect domain.Dialect
	Mode    domain.AccessMode
	Caller  guard.Caller
	Now     func() time.Time
	// IdleTimeout rolls the transaction back after this long without a statement; zero means never.
	IdleTimeout time.Duration
	// Rebegin starts the next transaction as soon as one ends: the session stays in manual mode.
	Rebegin bool
	// OnExpire is told when the idle timeout rolled a transaction back. err is the rollback's own failure, if any.
	OnExpire func(st Status, err error)
}

// Status is what the status bar shows.
type Status struct {
	Manual bool `json:"manual"`
	Open   bool `json:"open"`
	// Aborted is true on PostgreSQL after a failed statement: only ROLLBACK (or ROLLBACK TO a savepoint) works.
	Aborted    bool       `json:"aborted"`
	Since      *time.Time `json:"since,omitempty"`
	Statements int        `json:"statements"`
	Savepoints []string   `json:"savepoints"`
	// IdleMs is how long it has been idle; IdleTimeoutMs the limit (0 means none).
	IdleMs        int64 `json:"idleMs"`
	IdleTimeoutMs int64 `json:"idleTimeoutMs"`
	// Note explains a transaction that is gone without a commit or rollback of ours: the connection died and the
	// server rolled it back.
	Note string `json:"note,omitempty"`
}

// Tx tracks one session's transaction.
type Tx struct {
	cfg Config

	mu         sync.Mutex
	manual     bool
	open       bool
	aborted    bool
	since      time.Time
	last       time.Time
	statements int
	savepoints []string
	timer      *time.Timer
	closed     bool
}

// New returns a Tx. Nothing is started until Begin or SetManual.
func New(cfg Config) *Tx {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Tx{cfg: cfg}
}

var nameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

func (t *Tx) sql(op string) string {
	switch op {
	case "begin":
		if t.cfg.Dialect == domain.DialectMySQL || t.cfg.Dialect == domain.DialectMariaDB {
			return "START TRANSACTION"
		}
		return "BEGIN"
	}
	return op
}

// exec runs one control statement through the Guard (transaction control is allowed on every mode) and the session.
func (t *Tx) exec(ctx context.Context, sql string) error {
	dec, err := guard.Check(t.cfg.Caller, t.cfg.Mode, t.cfg.Dialect, sql)
	if err != nil {
		return err
	}
	if dec.Verdict != guard.Allow {
		return errs.New(errs.ReadonlyBlocked, dec.Reason).WithRisk("admin")
	}
	sess := t.cfg.Session()
	if sess == nil {
		return errs.New(errs.SessionClosed, "That session is closed.")
	}
	cur, err := sess.Query(ctx, driver.Statement{SQL: sql})
	if err != nil {
		if errs.CodeOf(err) == errs.SessionBusy {
			return errs.New(errs.SessionBusy, "The session is still running a statement.").
				WithHint("Wait for it to finish or cancel it, and close open results, before changing the transaction.")
		}
		return err
	}
	defer func() { _ = cur.Close() }()
	for {
		_, done, err := cur.Next(100)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
}

func (t *Tx) supportsSavepoints() error {
	if t.cfg.Dialect == domain.DialectMSSQL || t.cfg.Dialect == domain.DialectOracle {
		return errs.New(errs.NotSupported, "Savepoints are not available for this database through the bridge yet.")
	}
	return nil
}

// Begin opens a transaction. It is an error to begin inside one.
func (t *Tx) Begin(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.beginLocked(ctx)
}

func (t *Tx) beginLocked(ctx context.Context) error {
	if t.closed {
		return errs.New(errs.SessionClosed, "That session is closed.")
	}
	if t.open {
		return errs.New(errs.Conflict, "A transaction is already open.").WithHint("Commit or roll it back first.")
	}
	if err := t.exec(ctx, t.sql("begin")); err != nil {
		return err
	}
	t.open, t.aborted, t.statements, t.savepoints = true, false, 0, nil
	t.since = t.cfg.Now()
	t.touchLocked()
	return nil
}

// SetManual switches manual mode on (and begins) or off. Switching off with a transaction open is refused, so
// nothing is committed or lost by accident.
func (t *Tx) SetManual(ctx context.Context, on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if on == t.manual {
		return nil
	}
	if !on {
		if t.open && t.statements > 0 {
			return errs.New(errs.Conflict, "A transaction is open.").WithHint("Commit or roll it back before leaving manual mode.")
		}
		if t.open { // nothing ran in it: dropping it loses nothing
			if err := t.exec(ctx, "ROLLBACK"); err != nil {
				return err
			}
			t.finishLocked()
		}
		t.manual, t.cfg.Rebegin = false, false
		return nil
	}
	if err := t.beginLocked(ctx); err != nil && !t.open {
		return err
	}
	t.manual, t.cfg.Rebegin = true, true
	return nil
}

// Commit ends the transaction and keeps its changes.
func (t *Tx) Commit(ctx context.Context) error { return t.end(ctx, "COMMIT") }

// Rollback ends the transaction and drops its changes.
func (t *Tx) Rollback(ctx context.Context) error { return t.end(ctx, "ROLLBACK") }

func (t *Tx) end(ctx context.Context, sql string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.open {
		return errs.New(errs.Conflict, "There is no open transaction.").WithHint("Begin one first.")
	}
	if sql == "COMMIT" && t.aborted {
		return errs.New(errs.Conflict, "A statement failed, so the transaction cannot be committed.").WithHint("Roll back, or roll back to a savepoint.")
	}
	if err := t.exec(ctx, sql); err != nil {
		return err
	}
	t.finishLocked()
	if t.cfg.Rebegin {
		return t.beginLocked(ctx)
	}
	return nil
}

func (t *Tx) finishLocked() {
	t.open, t.aborted, t.statements, t.savepoints = false, false, 0, nil
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

func (t *Tx) savepointOp(ctx context.Context, op, name string, after func()) error {
	if err := t.supportsSavepoints(); err != nil {
		return err
	}
	if !nameRe.MatchString(name) {
		return errs.New(errs.InvalidArgument, "A savepoint name is letters, digits and underscores, starting with a letter or underscore.").WithDetail("field: name")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.open {
		return errs.New(errs.Conflict, "There is no open transaction.").WithHint("Begin one first.")
	}
	if op != "SAVEPOINT" && !contains(t.savepoints, name) {
		return errs.Newf(errs.NotFound, "There is no savepoint %q in this transaction.", name)
	}
	if t.aborted && op != "ROLLBACK TO SAVEPOINT" {
		return errs.New(errs.Conflict, "A statement failed; only a rollback works now.")
	}
	if err := t.exec(ctx, op+" "+name); err != nil {
		return err
	}
	after()
	t.touchLocked()
	return nil
}

// Savepoint marks a point inside the transaction.
func (t *Tx) Savepoint(ctx context.Context, name string) error {
	return t.savepointOp(ctx, "SAVEPOINT", name, func() { t.savepoints = append(t.savepoints, name) })
}

// RollbackTo undoes everything since the savepoint (which stays) and clears an aborted state.
func (t *Tx) RollbackTo(ctx context.Context, name string) error {
	return t.savepointOp(ctx, "ROLLBACK TO SAVEPOINT", name, func() {
		t.savepoints = t.savepoints[:indexOf(t.savepoints, name)+1]
		t.aborted = false
	})
}

// Release forgets the savepoint and the ones after it; their changes stay in the transaction.
func (t *Tx) Release(ctx context.Context, name string) error {
	return t.savepointOp(ctx, "RELEASE SAVEPOINT", name, func() { t.savepoints = t.savepoints[:indexOf(t.savepoints, name)] })
}

func contains(s []string, v string) bool { return indexOf(s, v) >= 0 }
func indexOf(s []string, v string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == v {
			return i
		}
	}
	return -1
}

var controlRe = regexp.MustCompile(`(?is)^\s*(begin|start\s+transaction|commit|end|rollback\s+to|rollback|savepoint|release)\b`)

// Observe is called after every statement the session runs on its own (a console statement): it counts the
// statements of the transaction, notices a BEGIN, COMMIT or ROLLBACK typed by hand, and marks the transaction
// aborted when a statement fails on PostgreSQL.
func (t *Tx) Observe(sql string, runErr error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	word := strings.ToLower(strings.Join(strings.Fields(controlRe.FindString(sql)), " "))
	switch word {
	case "begin", "start transaction":
		if runErr == nil && !t.open {
			t.open, t.since, t.statements, t.savepoints = true, t.cfg.Now(), 0, nil
		}
	case "commit", "end", "rollback":
		if runErr == nil && t.open {
			t.finishLocked()
		}
	case "rollback to":
		if runErr == nil {
			t.aborted = false
		}
	case "savepoint", "release":
		// tracked only for savepoints made through this package; a hand-typed one still counts as a statement below
		t.statements++
	default:
		if t.open {
			t.statements++
			if runErr != nil && t.cfg.Dialect == domain.DialectPostgres && errs.CodeOf(runErr) != errs.Cancelled {
				t.aborted = true
			}
		}
	}
	if t.open {
		t.touchLocked()
	}
}

// touchLocked records activity and re-arms the idle timer.
func (t *Tx) touchLocked() {
	t.last = t.cfg.Now()
	if t.cfg.IdleTimeout <= 0 {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(t.cfg.IdleTimeout, t.expire)
}

func (t *Tx) expire() {
	t.mu.Lock()
	if !t.open || t.closed {
		t.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st := t.statusLocked()
	err := t.exec(ctx, "ROLLBACK")
	if errs.CodeOf(err) == errs.SessionBusy { // a statement is running: that is not idle, so look again later
		t.timer = time.AfterFunc(t.cfg.IdleTimeout, t.expire)
		t.mu.Unlock()
		return
	}
	t.finishLocked()
	t.cfg.Rebegin = false // the timeout ends manual mode too: nothing should start another transaction unattended
	t.manual = false
	t.mu.Unlock()
	if t.cfg.OnExpire != nil {
		t.cfg.OnExpire(st, err)
	}
}

// Status returns the current state.
func (t *Tx) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.statusLocked()
}

func (t *Tx) statusLocked() Status {
	st := Status{Manual: t.manual, Open: t.open, Aborted: t.aborted, Statements: t.statements, Savepoints: append([]string{}, t.savepoints...),
		IdleTimeoutMs: t.cfg.IdleTimeout.Milliseconds()}
	if t.open {
		since := t.since.UTC()
		st.Since = &since
		st.IdleMs = t.cfg.Now().Sub(t.last).Milliseconds()
	}
	return st
}

// CloseResult says what Close did to an open transaction.
type CloseResult struct {
	RolledBack bool   `json:"rolledBack"`
	Statements int    `json:"statements"`
	Warning    string `json:"warning,omitempty"`
}

// Close ends the Tx. An open transaction is rolled back and the result carries a warning to show the user. The
// session itself is the caller's to close.
func (t *Tx) Close(ctx context.Context) (CloseResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	if !t.open {
		return CloseResult{}, nil
	}
	res := CloseResult{Statements: t.statements}
	err := t.exec(ctx, "ROLLBACK")
	t.finishLocked()
	if err != nil {
		res.Warning = "A transaction was still open and could not be rolled back; the database rolls it back when the connection ends."
		return res, err
	}
	res.RolledBack = true
	res.Warning = "A transaction with " + itoa(res.Statements) + " statement(s) was still open and was rolled back."
	return res, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}
