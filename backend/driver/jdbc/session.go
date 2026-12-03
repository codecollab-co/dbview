package jdbc

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// Driver returns the driver.Driver for one database type, backed by this bridge.
func (b *Bridge) Driver(s Spec) driver.Driver {
	if err := s.validate(); err != nil {
		panic(err)
	}
	return &drv{b: b, spec: s}
}

type drv struct {
	b    *Bridge
	spec Spec
}

var handleSeq atomic.Int64

// connectTimeout bounds opening when the caller's context has no deadline.
const connectTimeout = 30 * time.Second

// Open connects. The session is bound to cfg.Database.
func (d *drv) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, connectTimeout)
		defer cancel()
	}
	t, err := d.spec.build(cfg, cfg.Schema)
	if err != nil {
		return nil, err
	}
	p, err := d.b.acquire(ctx)
	if err != nil {
		return nil, err
	}
	s := &session{b: d.b, p: p, spec: d.spec, readOnly: cfg.ReadOnly, password: cfg.Secret.Reveal(), handle: "c" + strconv.FormatInt(handleSeq.Add(1), 10)}
	if err := d.b.ensureDriver(ctx, p, d.spec); err != nil {
		d.b.release(p)
		return nil, err
	}
	params := map[string]any{
		"conn": s.handle, "driver": d.spec.DriverID, "url": t.url, "props": t.props,
		"readOnly": cfg.ReadOnly,
	}
	if cfg.User != "" {
		params["user"] = cfg.User
	}
	if cfg.Schema != "" {
		params["schema"] = cfg.Schema
	}
	if !cfg.Secret.Empty() {
		params["password"] = cfg.Secret.Reveal()
	}
	var res struct {
		Product, Version, Catalog, Schema string
	}
	if err := p.call(ctx, "conn.open", params, &res, ""); err != nil {
		// A late success of an abandoned open would leak a connection; the sidecar closes it
		// when it finds the handle closed.
		_ = p.call(context.Background(), "conn.close", map[string]any{"conn": s.handle}, nil, "")
		d.b.release(p)
		err = s.mapRPCErr(err)
		if e := errs.From(err); e.Code == errs.DatabaseError { // while connecting, an unclassified failure means "cannot reach it"
			err = errs.Wrap(errs.ConnFailed, "Could not connect to the database.", e).WithDetail(e.Detail).
				WithHint("Check the host, port, database name and the TLS setting.").AsRetryable()
		}
		return nil, err
	}
	s.info = driver.ServerInfo{Product: res.Product, Version: res.Version}
	s.catalog, s.schema = res.Catalog, res.Schema
	if d.spec.NoCatalogs && s.catalog == "" {
		s.catalog = cfg.Database
	}
	if d.spec.Page != "" {
		return pagedSession{s}, nil
	}
	return s, nil
}

type session struct {
	b        *Bridge
	p        *proc
	spec     Spec
	handle   string
	readOnly bool
	password string // only to scrub it from messages
	info     driver.ServerInfo
	catalog  string // the database the session is bound to; empty when the driver has none
	schema   string // the default schema

	mu     sync.Mutex
	busy   bool // a cursor is open
	closed bool
	once   sync.Once
}

// pagedSession is a session of a type that can wrap a SELECT in a page query.
type pagedSession struct{ *session }

// WrapPage implements driver.Pager.
func (s pagedSession) WrapPage(sql string, limit, offset int) string {
	return s.spec.wrapPage(sql, limit, offset)
}

func (s *session) markDead() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.once.Do(func() { s.b.release(s.p) })
}

// enter marks the session busy for one statement. It fails when closed or already busy.
func (s *session) enter() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return errs.New(errs.SessionClosed, "The session is closed.")
	case s.busy:
		return errs.New(errs.SessionBusy, "The session is still running another statement.").WithHint("Wait for it to finish or cancel it.")
	}
	s.busy = true
	return nil
}

func (s *session) leave() {
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
}

// idle runs a short metadata or control call; it needs the session free.
func (s *session) idle(ctx context.Context, method string, params map[string]any, out any) error {
	if err := s.enter(); err != nil {
		return err
	}
	defer s.leave()
	params["conn"] = s.handle
	return s.mapRPCErr(s.p.call(ctx, method, params, out, ""))
}

func (s *session) Ping(ctx context.Context) error {
	s.mu.Lock()
	closed, busy := s.closed, s.busy
	s.mu.Unlock()
	switch {
	case closed || !s.p.alive():
		s.markDead()
		return errs.New(errs.SessionClosed, "The session is closed.")
	case busy:
		return nil // a statement is running, so the connection is in use and the process is alive
	}
	return s.idle(ctx, "conn.ping", map[string]any{"timeoutSec": 5}, nil)
}

func (s *session) ServerInfo(context.Context) (driver.ServerInfo, error) { return s.info, nil }

func (s *session) Meta() driver.MetadataReader { return meta{s} }

// Close closes the connection. It never blocks for long: a dead or stuck bridge is given up on.
func (s *session) Close() error {
	s.mu.Lock()
	already := s.closed
	s.closed = true
	s.mu.Unlock()
	if !already && s.p.alive() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.p.call(ctx, "conn.close", map[string]any{"conn": s.handle}, nil, "")
	}
	s.once.Do(func() { s.b.release(s.p) })
	return nil
}

// txStatements are the transaction commands the driver runs through the JDBC API, because
// JDBC connections have their own transaction state and a BEGIN sent as SQL would not hold.
var txStatements = []struct {
	re *regexp.Regexp
	op string
}{
	{regexp.MustCompile(`(?i)^\s*(BEGIN|START)(\s+(TRAN|TRANSACTION|WORK))?\s*;?\s*$`), "begin"},
	{regexp.MustCompile(`(?i)^\s*(COMMIT|END)(\s+(TRAN|TRANSACTION|WORK))?\s*;?\s*$`), "commit"},
	{regexp.MustCompile(`(?i)^\s*ROLLBACK(\s+(TRAN|TRANSACTION|WORK))?\s*;?\s*$`), "rollback"},
}

func txOp(sql string) string {
	for _, t := range txStatements {
		if t.re.MatchString(sql) {
			return t.op
		}
	}
	return ""
}

// Query starts one statement.
func (s *session) Query(ctx context.Context, st driver.Statement) (driver.Cursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, errs.From(err)
	}
	if len(st.Args) > 0 {
		return nil, errs.New(errs.NotSupported, "This database cannot bind statement values through the bridge yet.").
			WithHint("Editing rows is available for PostgreSQL, MySQL, MariaDB and SQLite.")
	}
	if s.readOnly && !s.spec.NativeReadOnly {
		// The JDBC driver does not enforce read-only, so this is the second layer behind the Guard.
		d, err := guard.Check(guard.Caller{Type: guard.CallerUI}, domain.ModeReadOnly, s.spec.Type.Dialect, st.SQL)
		if err != nil {
			return nil, err
		}
		if d.Verdict == guard.Block {
			return nil, errs.New(errs.ReadonlyBlocked, "This session is read-only and the statement would change something.").
				WithDetail(d.Reason).WithRisk("write")
		}
	}
	if err := s.enter(); err != nil {
		return nil, err
	}
	if op := txOp(st.SQL); op != "" {
		err := s.mapRPCErr(s.p.call(ctx, "conn.tx", map[string]any{"conn": s.handle, "op": op}, nil, ""))
		if err != nil {
			s.leave()
			return nil, err
		}
		return &cursor{s: s, serverDone: true}, nil
	}
	sql := st.SQL
	if s.spec.StripSemicolon {
		sql = stripSemicolon(sql)
	}
	c := &cursor{s: s, ctx: ctx, id: "s" + strconv.FormatInt(handleSeq.Add(1), 10)}
	var res struct {
		Columns     []colInfo           `json:"columns"`
		Rows        [][]json.RawMessage `json:"rows"`
		Done        bool                `json:"done"`
		UpdateCount int64               `json:"updateCount"`
	}
	err := s.p.call(ctx, "stmt.execute", map[string]any{"conn": s.handle, "stmt": c.id, "sql": sql, "fetchSize": fetchSize, "max": fetchSize}, &res, c.id)
	if err != nil {
		s.leave()
		return nil, s.queryErr(ctx, err)
	}
	c.setColumns(res.Columns)
	if len(res.Columns) == 0 && res.UpdateCount >= 0 {
		c.affected, c.hasAffected = res.UpdateCount, true
	}
	c.buf = c.decode(res.Rows)
	c.serverDone = res.Done
	return c, nil
}

// fetchSize is the rows per round trip. The sidecar also cuts a batch at about 1 MB.
const fetchSize = 500

// queryErr prefers the caller's own cancellation over the driver's wording for it.
func (s *session) queryErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return errs.From(cerr)
	}
	return s.mapRPCErr(err)
}

type cursor struct {
	s   *session
	ctx context.Context
	id  string

	cols        []domain.Column
	kinds       []int
	buf         []domain.Row // rows received but not yet returned
	serverDone  bool         // the sidecar has no more rows
	closed      bool
	affected    int64
	hasAffected bool
}

func (c *cursor) Columns() []domain.Column { return c.cols }

func (c *cursor) RowsAffected() (int64, bool) {
	return c.affected, c.hasAffected && c.serverDone && len(c.buf) == 0
}

// Next returns up to max rows, fetching from the sidecar as needed.
func (c *cursor) Next(limit int) ([]domain.Row, bool, error) {
	if c.closed {
		return nil, true, nil
	}
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			c.abort()
			return nil, true, errs.From(err)
		}
	}
	var out []domain.Row
	take := func() {
		n := min(limit-len(out), len(c.buf))
		out = append(out, c.buf[:n]...)
		c.buf = c.buf[n:]
	}
	take()
	for len(out) < limit && !c.serverDone {
		var res struct {
			Rows [][]json.RawMessage `json:"rows"`
			Done bool                `json:"done"`
		}
		err := c.s.p.call(c.ctx, "stmt.fetch", map[string]any{"stmt": c.id, "max": max(limit-len(out), fetchSize)}, &res, c.id)
		if err != nil {
			c.serverDone = true // the sidecar frees a statement that fails
			return out, true, c.s.queryErr(c.ctx, err)
		}
		c.buf = c.decode(res.Rows)
		c.serverDone = res.Done
		take()
	}
	return out, c.serverDone && len(c.buf) == 0, nil
}

// abort ends the statement after a cancel and frees the session.
func (c *cursor) abort() {
	c.serverDone = true
	c.buf = nil
	_ = c.Close()
}

// Close stops the statement if rows remain, without reading them, and frees the session.
func (c *cursor) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	defer c.s.leave()
	if !c.serverDone && c.id != "" && c.s.p.alive() {
		ctx, cancel := context.WithTimeout(context.Background(), c.s.p.grace)
		defer cancel()
		if err := c.s.p.call(ctx, "stmt.close", map[string]any{"stmt": c.id, "cancel": c.s.spec.CancelOnClose}, nil, ""); errors.Is(err, context.DeadlineExceeded) {
			c.s.p.kill() // a statement that will not stop would hold the session for ever
		}
	}
	return nil // abandoning a statement is not an error
}

// stripSemicolon removes one trailing semicolon unless it ends a PL/SQL block ("END;"), where Oracle needs it.
func stripSemicolon(sql string) string {
	t := strings.TrimRight(sql, " \t\r\n")
	if !strings.HasSuffix(t, ";") || strings.HasSuffix(strings.ToUpper(t), "END;") {
		return sql
	}
	return strings.TrimRight(t[:len(t)-1], " \t\r\n")
}
