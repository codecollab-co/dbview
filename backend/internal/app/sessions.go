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
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/driver"
)

// SessionInfo describes an open session on the wire.
type SessionInfo struct {
	SessionID     domain.SessionID    `json:"sessionId"`
	ConnectionID  domain.ConnectionID `json:"connectionId"`
	Catalog       string              `json:"catalog"`
	Schema        string              `json:"schema"`
	Product       string              `json:"product"`
	ServerVersion string              `json:"serverVersion"`
	OpenedAt      time.Time           `json:"openedAt"`
}

// Session is one open database session owned by the app. A console session runs
// statements; a metadata session (one per open connection) only reads structure.
type Session struct {
	mu       sync.Mutex // guards the fields below
	info     SessionInfo
	drv      driver.Session
	meta     bool
	closed   bool
	script   *script      // the latest script run on this session
	execs    []*Execution // newest last; capped
	runGuard sync.Mutex   // serialises Execute calls on this session
	m        *Sessions    // the owner, for events
	tx       *txn.Tx      // manual transaction state, created on first use (txn.go)
}

// Info returns a copy of the session's description.
func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

// Sessions keeps the open sessions.
type Sessions struct {
	conns *conn.Service
	bus   *events.Bus
	ids   domain.IDGenerator
	now   func() time.Time
	log   *slog.Logger

	onClose func(domain.SessionID)              // forgets the session's executions; set by newExecutions
	idle    func(context.Context) time.Duration // the manual-transaction idle timeout; nil means txn.DefaultIdleTimeout

	mu      sync.Mutex
	byID    map[domain.SessionID]*Session
	metaFor map[domain.ConnectionID]*Session
	closing bool
}

func newSessions(conns *conn.Service, bus *events.Bus, ids domain.IDGenerator, now func() time.Time, log *slog.Logger) *Sessions {
	return &Sessions{conns: conns, bus: bus, ids: ids, now: now, log: log,
		byID: map[domain.SessionID]*Session{}, metaFor: map[domain.ConnectionID]*Session{}}
}

// Open opens a console session on a connection. catalog and schema override the saved ones.
func (m *Sessions) Open(ctx context.Context, id domain.ConnectionID, catalog, schema string) (*Session, error) {
	return m.open(ctx, id, catalog, schema, false)
}

func (m *Sessions) open(ctx context.Context, id domain.ConnectionID, catalog, schema string, meta bool) (*Session, error) {
	c, err := m.conns.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	drv, err := m.conns.Open(withConnection(ctx, c.ID), c, catalog, schema)
	if err != nil {
		return nil, err
	}
	srv, err := drv.ServerInfo(ctx)
	if err != nil {
		_ = drv.Close()
		return nil, err
	}
	if catalog == "" {
		catalog = c.Database
	}
	s := &Session{m: m, drv: drv, meta: meta, info: SessionInfo{
		SessionID: domain.SessionID(m.ids.New()), ConnectionID: id, Catalog: catalog, Schema: schema,
		Product: srv.Product, ServerVersion: srv.Version, OpenedAt: m.now().UTC(),
	}}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		_ = drv.Close()
		return nil, errs.New(errs.SessionClosed, "DBView is shutting down.")
	}
	m.byID[s.info.SessionID] = s
	m.mu.Unlock()
	return s, nil
}

// Get returns an open session. An id that is not open (closed, or never existed) is SESSION_CLOSED.
func (m *Sessions) Get(id domain.SessionID) (*Session, error) {
	if _, err := domain.ParseID("session", string(id)); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.byID[id]
	if !ok {
		return nil, errs.New(errs.SessionClosed, "That session is closed.").WithHint("Open the session again.")
	}
	return s, nil
}

// Meta returns the metadata session of a connection, opening it when needed.
func (m *Sessions) Meta(ctx context.Context, id domain.ConnectionID) (*Session, bool, error) {
	m.mu.Lock()
	if s, ok := m.metaFor[id]; ok {
		m.mu.Unlock()
		return s, false, nil
	}
	m.mu.Unlock()
	s, err := m.open(ctx, id, "", "", true)
	if err != nil {
		return nil, false, err
	}
	m.mu.Lock()
	if other, ok := m.metaFor[id]; ok { // lost a race with a concurrent OpenConnection
		m.mu.Unlock()
		_ = m.Close(s.info.SessionID)
		return other, false, nil
	}
	m.metaFor[id] = s
	m.mu.Unlock()
	return s, true, nil
}

// IsOpen reports whether the connection has a metadata session.
func (m *Sessions) IsOpen(id domain.ConnectionID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.metaFor[id]
	return ok
}

// Close ends a session: its executions are released first. Closing twice is fine.
func (m *Sessions) Close(id domain.SessionID) error {
	m.mu.Lock()
	s, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	delete(m.byID, id)
	if m.metaFor[s.info.ConnectionID] == s {
		delete(m.metaFor, s.info.ConnectionID)
	}
	m.mu.Unlock()
	err := s.shutdown()
	if m.onClose != nil {
		m.onClose(id)
	}
	return err
}

func (s *Session) shutdown() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	execs, sc := s.execs, s.script
	s.execs, s.script = nil, nil
	s.mu.Unlock()
	if sc != nil {
		sc.stop(reasonRelease)
	}
	for _, e := range execs {
		e.release()
	}
	s.closeTx()          // an open transaction is rolled back, with a warning event
	return s.drv.Close() // every cursor is closed by now, so this does not wait
}

// CloseConnection closes every session of a connection and tells the UI.
func (m *Sessions) CloseConnection(id domain.ConnectionID) {
	m.mu.Lock()
	var all []*Session
	for _, s := range m.byID {
		if s.info.ConnectionID == id {
			all = append(all, s)
		}
	}
	m.mu.Unlock()
	for _, s := range all {
		_ = m.Close(s.info.SessionID)
	}
}

// CloseAll closes everything; used at shutdown.
func (m *Sessions) CloseAll() {
	m.mu.Lock()
	m.closing = true
	all := make([]*Session, 0, len(m.byID))
	for _, s := range m.byID {
		all = append(all, s)
	}
	m.byID = map[domain.SessionID]*Session{}
	m.metaFor = map[domain.ConnectionID]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		if err := s.shutdown(); err != nil {
			m.log.Warn("closing session", "session", s.info.SessionID, "err", err)
		}
		if m.onClose != nil {
			m.onClose(s.info.SessionID)
		}
	}
}

// SetScope replaces the driver session with one bound to another catalog or schema.
// The session id stays; a running statement makes it SESSION_BUSY.
func (m *Sessions) SetScope(ctx context.Context, id domain.SessionID, catalog, schema string) (SessionInfo, error) {
	s, err := m.Get(id)
	if err != nil {
		return SessionInfo{}, err
	}
	s.runGuard.Lock()
	defer s.runGuard.Unlock()
	if s.busy() {
		return SessionInfo{}, errs.New(errs.SessionBusy, "The session is still running a statement.").
			WithHint("Wait for it to finish or cancel it.")
	}
	if err := s.refuseScopeChange(); err != nil {
		return SessionInfo{}, err
	}
	c, err := m.conns.Get(ctx, s.info.ConnectionID)
	if err != nil {
		return SessionInfo{}, err
	}
	next, err := m.conns.Open(withConnection(ctx, c.ID), c, catalog, schema)
	if err != nil {
		return SessionInfo{}, err
	}
	s.mu.Lock()
	old := s.drv
	s.drv = next
	if catalog == "" {
		catalog = c.Database
	}
	s.info.Catalog, s.info.Schema = catalog, schema
	info := s.info
	// results of the old scope can no longer be paged
	execs := s.execs
	s.execs = nil
	s.mu.Unlock()
	for _, e := range execs {
		e.release()
	}
	_ = old.Close()
	return info, nil
}

// busy reports whether a statement holds the driver session.
func (s *Session) busy() bool {
	s.mu.Lock()
	sc := s.script
	s.mu.Unlock()
	return sc != nil && sc.running()
}

// WithMeta runs fn on the session's metadata reader. A session that is running a
// statement fails fast, because the driver would block until the cursor closes.
func (s *Session) WithMeta(fn func(driver.MetadataReader) error) error {
	if s.busy() {
		return errs.New(errs.SessionBusy, "The session is still running a statement.").
			WithHint("Use the connection's metadata session for the explorer.")
	}
	s.mu.Lock()
	drv, closed := s.drv, s.closed
	s.mu.Unlock()
	if closed {
		return errs.New(errs.SessionClosed, "That session is closed.")
	}
	return fn(drv.Meta())
}

func (s *Session) driverSession() driver.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drv
}
