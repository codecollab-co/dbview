package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/events"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// Limits of streamed results. The defaults are the contract; tests lower them.
type Limits struct {
	Prefetch      int           // rows read beyond the highest row the UI asked for
	MaxBuffered   int           // rows kept per execution before the oldest are dropped
	ScriptRows    int           // rows kept for a statement that is not the last of a script
	IdleTimeout   time.Duration // a streamed cursor nobody asks about is closed after this
	ProgressEvery time.Duration
}

// DefaultLimits are the limits documented in the contract.
func DefaultLimits() Limits {
	return Limits{Prefetch: 2000, MaxBuffered: 100_000, ScriptRows: 1000, IdleTimeout: 5 * time.Minute, ProgressEvery: 100 * time.Millisecond}
}

const (
	chunkRows     = 500
	maxPageRows   = 5000
	defaultPage   = 200
	maxKeptExecs  = 50 // executions kept per session; older ones are closed
	reasonRelease = "release"
	reasonCancel  = "cancel"
	reasonIdle    = "idle"
)

// Execution status values on the wire.
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusStreaming = "streaming"
	StatusDone      = "done"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// ExecutionInfo is the wire description of one statement's execution.
type ExecutionInfo struct {
	ExecutionID       domain.ExecutionID `json:"executionId"`
	SessionID         domain.SessionID   `json:"sessionId"`
	StatementIndex    int                `json:"statementIndex"`
	StatementCount    int                `json:"statementCount"`
	SQL               string             `json:"sql"`
	Kind              string             `json:"kind"`
	Mode              string             `json:"mode"`
	PageSize          int                `json:"pageSize"`
	Status            string             `json:"status"`
	Columns           []domain.Column    `json:"columns"`
	RowsBuffered      int                `json:"rowsBuffered"`
	HasMore           bool               `json:"hasMore"`
	ForwardOnly       bool               `json:"forwardOnly"`
	FirstAvailableRow int                `json:"firstAvailableRow"`
	RowCount          *int               `json:"rowCount,omitempty"`
	RowsAffected      *int64             `json:"rowsAffected,omitempty"`
	DurationMs        *int64             `json:"durationMs,omitempty"`
	Error             *ErrorBody         `json:"error,omitempty"`
}

// Page is a slice of a result.
type Page struct {
	ExecutionID  domain.ExecutionID `json:"executionId"`
	FirstRow     int                `json:"firstRow"`
	Rows         []domain.Row       `json:"rows"`
	Truncated    []TruncatedCell    `json:"truncated"`
	HasMore      bool               `json:"hasMore"`
	ForwardOnly  bool               `json:"forwardOnly"`
	RowsBuffered int                `json:"rowsBuffered"`
	Page         *int               `json:"page,omitempty"`
}

// ExecuteRequest starts a script on a session.
type ExecuteRequest struct {
	SessionID       domain.SessionID
	SQL             string
	Paged           bool
	PageSize        int // 0 means the default
	Approved        bool
	ContinueOnError bool
}

// Executions runs statements and keeps their results.
type Executions struct {
	conns    *conn.Service
	sessions *Sessions
	history  query.History
	bus      *events.Bus
	ids      domain.IDGenerator
	now      func() time.Time
	log      *slog.Logger
	lim      Limits

	mu   sync.Mutex
	byID map[domain.ExecutionID]*Execution
}

func newExecutions(conns *conn.Service, sessions *Sessions, history query.History, bus *events.Bus, ids domain.IDGenerator, now func() time.Time, log *slog.Logger, lim Limits) *Executions {
	m := &Executions{conns: conns, sessions: sessions, history: history, bus: bus, ids: ids, now: now, log: log, lim: lim,
		byID: map[domain.ExecutionID]*Execution{}}
	sessions.onClose = m.dropSession
	return m
}

// dropSession forgets the executions of a closed session (the session already released them).
func (m *Executions) dropSession(id domain.SessionID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for eid, ex := range m.byID {
		if ex.sessionID == id {
			delete(m.byID, eid)
		}
	}
}

// script is one Execute call: its statements run in order on one session.
type script struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	reason string
}

func (sc *script) running() bool {
	select {
	case <-sc.done:
		return false
	default:
		return true
	}
}

// stop ends the script and waits until its cursor is closed.
func (sc *script) stop(reason string) {
	sc.mu.Lock()
	if sc.reason == "" {
		sc.reason = reason
	}
	sc.mu.Unlock()
	sc.cancel()
	<-sc.done
}

// Execute checks the whole script with the Guard, creates one execution per
// statement and starts running them in the background.
func (m *Executions) Execute(ctx context.Context, req ExecuteRequest, defaultPageSize int) ([]ExecutionInfo, error) {
	sess, err := m.sessions.Get(req.SessionID)
	if err != nil {
		return nil, err
	}
	pageSize := req.PageSize
	if pageSize == 0 {
		pageSize = defaultPageSize
	}
	if pageSize < 1 || pageSize > maxPageRows {
		return nil, errs.Newf(errs.InvalidArgument, "The page size must be between 1 and %d.", maxPageRows).WithDetail("field: pageSize")
	}
	c, err := m.conns.Get(ctx, sess.Info().ConnectionID)
	if err != nil {
		return nil, err
	}
	dialect, err := m.conns.Dialect(c)
	if err != nil {
		return nil, err
	}
	caller := guard.Caller{Type: guard.CallerUI}
	dec, err := guard.Check(caller, c.Mode, dialect, req.SQL)
	if err != nil {
		return nil, err
	}
	if dec.Verdict == guard.Block || (dec.Verdict == guard.NeedsApproval && !req.Approved) {
		for _, cs := range dec.Statements {
			if cs.Verdict != guard.Allow {
				m.record(c, sess.Info(), cs.SQL, cs.Kind, "blocked", 0, nil, errs.New(codeFor(dec, cs), cs.Reason))
			}
		}
		if dec.Verdict == guard.Block {
			return nil, query.BlockedError(dec)
		}
		return nil, errs.New(errs.NeedsApproval, dec.Reason).WithRisk(riskOf(dec)).
			WithNextAction("confirm").WithHint("Confirm to run it.")
	}
	mode := "streamed"
	if req.Paged {
		mode = "paged"
		if len(dec.Statements) != 1 || !dec.Statements[0].Pageable {
			return nil, errs.New(errs.InvalidArgument, "Paging works on a single SELECT.").
				WithHint("Run one SELECT, WITH, VALUES or TABLE statement, or use streamed mode.")
		}
	}

	sess.runGuard.Lock()
	defer sess.runGuard.Unlock()
	if req.Paged {
		if _, ok := sess.driverSession().(driver.Pager); !ok {
			return nil, errs.New(errs.NotSupported, "This database cannot page results yet.").WithHint("Use streamed mode.")
		}
	}
	// A new script replaces whatever the session was doing.
	sess.mu.Lock()
	prev, closed := sess.script, sess.closed
	sess.mu.Unlock()
	if closed {
		return nil, errs.New(errs.SessionClosed, "That session is closed.")
	}
	if prev != nil {
		prev.stop(reasonRelease)
	}

	sctx, cancel := context.WithCancel(context.Background())
	sc := &script{cancel: cancel, done: make(chan struct{})}
	execs := make([]*Execution, len(dec.Statements))
	infos := make([]ExecutionInfo, len(dec.Statements))
	for i, cs := range dec.Statements {
		ex := &Execution{
			m: m, sess: sess, sessionID: sess.Info().SessionID, conn: c, id: domain.ExecutionID(m.ids.New()), index: i + 1, count: len(dec.Statements),
			sql: cs.SQL, kind: cs.Kind, mode: mode, pageSize: pageSize, status: StatusQueued,
			lazy: !req.Paged && i == len(dec.Statements)-1, notify: make(chan struct{}), finished: make(chan struct{}),
		}
		ex.want = pageSize
		execs[i], infos[i] = ex, ex.Info()
	}
	m.mu.Lock()
	for _, ex := range execs {
		m.byID[ex.id] = ex
	}
	m.mu.Unlock()
	sess.mu.Lock()
	sess.script = sc
	sess.execs = append(sess.execs, execs...)
	var drop []*Execution
	if over := len(sess.execs) - maxKeptExecs; over > 0 {
		drop = append(drop, sess.execs[:over]...)
		sess.execs = append([]*Execution(nil), sess.execs[over:]...)
	}
	sess.mu.Unlock()
	for _, ex := range drop {
		m.forget(ex)
	}
	go m.runScript(sctx, sc, execs, req.ContinueOnError)
	return infos, nil
}

func (m *Executions) forget(ex *Execution) {
	ex.release()
	m.mu.Lock()
	delete(m.byID, ex.id)
	m.mu.Unlock()
}

func codeFor(dec guard.Decision, cs guard.Classified) errs.Code {
	if cs.Verdict == guard.Block {
		return dec.BlockCode
	}
	return errs.NeedsApproval
}

func riskOf(dec guard.Decision) string {
	for _, cs := range dec.Statements {
		if cs.Verdict != guard.Allow {
			return cs.Kind.String()
		}
	}
	return ""
}

func (m *Executions) runScript(ctx context.Context, sc *script, execs []*Execution, continueOnError bool) {
	defer close(sc.done)
	defer sc.cancel()
	var skipDetail string
	for _, ex := range execs {
		if skipDetail == "" && ctx.Err() != nil {
			skipDetail = "skipped: the script was replaced or stopped"
		}
		if skipDetail != "" {
			ex.skip(skipDetail)
			continue
		}
		if err := ex.run(ctx); err != nil && !continueOnError {
			skipDetail = "skipped: statement " + itoa(ex.index) + " failed"
		}
	}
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

// Get returns an execution; unknown ids are NOT_FOUND.
func (m *Executions) Get(id domain.ExecutionID) (*Execution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ex, ok := m.byID[id]
	if !ok {
		return nil, errs.New(errs.NotFound, "No result has that id.").WithHint("The result may have been closed; run the statement again.")
	}
	return ex, nil
}

// Cancel stops an execution. A finished or unknown one is not an error.
func (m *Executions) Cancel(id domain.ExecutionID) error {
	ex, err := m.Get(id)
	if err != nil {
		if errs.CodeOf(err) == errs.NotFound {
			return nil
		}
		return err
	}
	ex.cancelNow()
	return nil
}

// Close frees an execution's cursor and buffer. Closing twice is fine.
func (m *Executions) Close(id domain.ExecutionID) {
	m.mu.Lock()
	ex, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return
	}
	m.forget(ex)
	ex.sess.mu.Lock()
	for i, e := range ex.sess.execs {
		if e == ex {
			ex.sess.execs = append(ex.sess.execs[:i:i], ex.sess.execs[i+1:]...)
			break
		}
	}
	ex.sess.mu.Unlock()
}

// Shutdown releases every execution.
func (m *Executions) Shutdown() {
	m.mu.Lock()
	all := make([]*Execution, 0, len(m.byID))
	for _, ex := range m.byID {
		all = append(all, ex)
	}
	m.mu.Unlock()
	for _, ex := range all {
		ex.release()
	}
}

// record writes one history entry; a failure is logged, never shown as a query failure.
func (m *Executions) record(c domain.Connection, si SessionInfo, sql string, kind guard.Kind, status string, d time.Duration, rows *int64, runErr error) {
	e := query.HistoryEntry{
		ID: m.ids.New(), At: m.now().UTC(), ConnectionID: c.ID, ConnectionName: c.Name,
		Catalog: si.Catalog, Schema: si.Schema, Kind: "query", SQL: sql, Status: status, DurationMs: d.Milliseconds(),
		Rows: rows, Caller: string(guard.CallerUI),
	}
	if kind == guard.KindAdmin {
		e.Kind = "admin"
	}
	if runErr != nil {
		pe := errs.From(runErr)
		e.ErrorCode, e.ErrorMessage = string(pe.Code), pe.Message
	}
	if err := m.history.Add(context.Background(), e); err != nil {
		m.log.Warn("history write failed", "err", err)
	}
}
