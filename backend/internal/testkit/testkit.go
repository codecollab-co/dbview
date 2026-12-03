// Package testkit has in-memory fakes of the core's ports, shared by tests.
package testkit

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// SeqIDs makes ids that are valid UUIDv7 text and increase by one each call.
type SeqIDs struct{ n atomic.Uint64 }

// New returns the next id.
func (s *SeqIDs) New() string {
	return fmt.Sprintf("00000000-0000-7000-8000-%012d", s.n.Add(1))
}

// FixedClock returns a clock that starts at start and moves forward step per reading.
func FixedClock(start time.Time, step time.Duration) func() time.Time {
	var n atomic.Int64
	return func() time.Time { return start.Add(time.Duration(n.Add(1)-1) * step) }
}

// Repo is an in-memory connection repository.
type Repo struct {
	mu sync.Mutex
	m  map[domain.ConnectionID]domain.Connection
}

// NewRepo returns an empty repository.
func NewRepo() *Repo { return &Repo{m: make(map[domain.ConnectionID]domain.Connection)} }

// List returns all connections ordered by name.
func (r *Repo) List(context.Context) ([]domain.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Connection, 0, len(r.m))
	for _, c := range r.m {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// Get returns a connection by id.
func (r *Repo) Get(_ context.Context, id domain.ConnectionID) (domain.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.m[id]
	if !ok {
		return domain.Connection{}, errs.New(errs.NotFound, "No connection has that id.")
	}
	return c, nil
}

// FindByName returns a connection by name, ignoring case.
func (r *Repo) FindByName(_ context.Context, name string) (domain.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.m {
		if strings.EqualFold(c.Name, name) {
			return c, nil
		}
	}
	return domain.Connection{}, errs.New(errs.NotFound, "No connection has that name.")
}

// Save inserts or updates by id.
func (r *Repo) Save(_ context.Context, c domain.Connection) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.m {
		if o.ID != c.ID && strings.EqualFold(o.Name, c.Name) {
			return errs.Newf(errs.Conflict, "A connection called %q already exists.", c.Name)
		}
	}
	r.m[c.ID] = c
	return nil
}

// Delete removes a connection.
func (r *Repo) Delete(_ context.Context, id domain.ConnectionID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[id]; !ok {
		return errs.New(errs.NotFound, "No connection has that id.")
	}
	delete(r.m, id)
	return nil
}

// Driver is a fake database driver. It accepts one password (or any when
// Password is empty) and serves fixed metadata.
type Driver struct {
	Password domain.Secret
	OpenErr  error
	Info     driver.ServerInfo
	Catalogs []domain.Catalog
	Schemas  map[string][]domain.Schema    // by database
	Objects  map[string][]domain.ObjectRef // by "database/schema/kind"
	Tables   map[string]domain.TableDetail // by "database/schema/name"
	Results  map[string]Result             // by exact SQL text
	DDLs     map[string]string             // by "database/schema/kind/name"
	Columns  []domain.ColumnMatch          // what SearchColumns finds, filtered by name and schema
	mu       sync.Mutex
	opened   []driver.OpenConfig
	executed []string
}

// Result is what the fake returns for one SQL text.
type Result struct {
	Columns  []domain.Column
	Rows     []domain.Row
	Affected *int64
	Err      error
	// WritesData makes the statement fail with READONLY_BLOCKED on a read-only session,
	// like a server whose session is read-only.
	WritesData bool
	// WaitForCancel makes the first Next block until the statement's context ends.
	WaitForCancel bool
}

// Executed returns the SQL text of every statement run so far, in order.
func (d *Driver) Executed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.executed...)
}

// Opened returns the configs of every Open call so far.
func (d *Driver) Opened() []driver.OpenConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]driver.OpenConfig(nil), d.opened...)
}

// Open returns a fake session.
func (d *Driver) Open(_ context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	d.mu.Lock()
	d.opened = append(d.opened, cfg)
	d.mu.Unlock()
	if d.OpenErr != nil {
		return nil, d.OpenErr
	}
	if d.Password != "" && cfg.Secret != d.Password {
		return nil, errs.New(errs.AuthFailed, "The server rejected the user name or password.")
	}
	return &session{d: d, db: cfg.Database, readOnly: cfg.ReadOnly}, nil
}

type session struct {
	d        *Driver
	db       string
	readOnly bool
	closed   bool
	busy     bool
}

func (s *session) Ping(context.Context) error                            { return nil }
func (s *session) ServerInfo(context.Context) (driver.ServerInfo, error) { return s.d.Info, nil }
func (s *session) Meta() driver.MetadataReader                           { return s }
func (s *session) Close() error                                          { s.closed = true; return nil }

func (s *session) Catalogs(context.Context) ([]domain.Catalog, error) { return s.d.Catalogs, nil }
func (s *session) Schemas(context.Context) ([]domain.Schema, error)   { return s.d.Schemas[s.db], nil }

func (s *session) Objects(_ context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	if schema == "" {
		schema = "public"
	}
	return s.d.Objects[fmt.Sprintf("%s/%s/%s", s.db, schema, kind)], nil
}

func (s *session) Table(_ context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	if ref.Schema == "" {
		ref.Schema = "public"
	}
	t, ok := s.d.Tables[fmt.Sprintf("%s/%s/%s", s.db, ref.Schema, ref.Name)]
	if !ok {
		return domain.TableDetail{}, errs.Newf(errs.NotFound, "relation %q does not exist", ref.Name)
	}
	return t, nil
}

func (s *session) DDL(_ context.Context, ref domain.ObjectRef) (string, error) {
	if ref.Schema == "" {
		ref.Schema = "public"
	}
	ddl, ok := s.d.DDLs[fmt.Sprintf("%s/%s/%s/%s", s.db, ref.Schema, ref.Kind, ref.Name)]
	if !ok {
		return "", errs.Newf(errs.NotFound, "%q does not exist", ref.Name)
	}
	return ddl, nil
}

func (s *session) SearchColumns(_ context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error) {
	out := []domain.ColumnMatch{}
	for _, c := range s.d.Columns {
		if (schema == "" || c.Object.Schema == schema) && strings.Contains(strings.ToLower(c.Column), strings.ToLower(text)) && len(out) < limit {
			out = append(out, c)
		}
	}
	return out, nil
}

var pageRe = regexp.MustCompile(`^SELECT \* FROM \((.*)\) AS _dbview_page LIMIT (\d+) OFFSET (\d+)$`)

// WrapPage implements driver.Pager in the same shape as the real driver.
func (s *session) WrapPage(sql string, limit, offset int) string {
	return fmt.Sprintf("SELECT * FROM (%s) AS _dbview_page LIMIT %d OFFSET %d", sql, limit, offset)
}

// Query runs a scripted statement. A paging wrapper is understood and applied to the scripted rows.
func (s *session) Query(ctx context.Context, st driver.Statement) (driver.Cursor, error) {
	if s.busy {
		return nil, errs.New(errs.SessionBusy, "The session is still running another statement.")
	}
	s.d.mu.Lock()
	s.d.executed = append(s.d.executed, st.SQL)
	s.d.mu.Unlock()

	sql, limit, offset := st.SQL, -1, 0
	if m := pageRe.FindStringSubmatch(st.SQL); m != nil {
		sql = m[1]
		limit, _ = strconv.Atoi(m[2])
		offset, _ = strconv.Atoi(m[3])
	}
	r, ok := s.d.Results[sql]
	if !ok {
		return nil, errs.Newf(errs.SyntaxError, "the fake driver has no result for %q", sql)
	}
	if r.WritesData && s.readOnly {
		return nil, errs.New(errs.ReadonlyBlocked, "The database refused the change because this connection is read-only.")
	}
	if r.Err != nil {
		return nil, r.Err
	}
	rows := r.Rows
	if offset > len(rows) {
		offset = len(rows)
	}
	rows = rows[offset:]
	if limit >= 0 && limit < len(rows) {
		rows = rows[:limit]
	}
	s.busy = true
	return &cursor{s: s, ctx: ctx, res: r, rows: rows}, nil
}

type cursor struct {
	s    *session
	ctx  context.Context
	res  Result
	rows []domain.Row
	pos  int
	done bool
}

func (c *cursor) Columns() []domain.Column { return c.res.Columns }

func (c *cursor) Next(max int) ([]domain.Row, bool, error) {
	if c.res.WaitForCancel {
		<-c.ctx.Done()
		return nil, true, errs.From(c.ctx.Err())
	}
	end := min(c.pos+max, len(c.rows))
	out := c.rows[c.pos:end]
	c.pos = end
	c.done = c.pos >= len(c.rows)
	return out, c.done, nil
}

func (c *cursor) RowsAffected() (int64, bool) {
	if c.res.Affected == nil || !c.done {
		return 0, false
	}
	return *c.res.Affected, true
}

func (c *cursor) Close() error { c.s.busy = false; return nil }

// History is an in-memory operation log. Set FailAdd to make Add fail.
type History struct {
	mu      sync.Mutex
	Entries []query.HistoryEntry
	FailAdd error
}

// Add appends an entry.
func (h *History) Add(_ context.Context, e query.HistoryEntry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.FailAdd != nil {
		return h.FailAdd
	}
	h.Entries = append(h.Entries, e)
	return nil
}

// List returns entries newest first, optionally for one connection.
func (h *History) List(_ context.Context, f query.HistoryFilter) ([]query.HistoryEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []query.HistoryEntry{}
	for i := len(h.Entries) - 1; i >= 0; i-- {
		if f.ConnectionID == "" || h.Entries[i].ConnectionID == f.ConnectionID {
			out = append(out, h.Entries[i])
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}
