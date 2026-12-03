package dataedit

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// Limits of one edit.
const (
	MaxChanges  = 10_000
	maxEdits    = 50
	editIdleTTL = time.Hour
)

// Service keeps open edits (staged changes against one table) and commits them.
type Service struct {
	conns   *conn.Service
	history query.History
	ids     domain.IDGenerator
	now     func() time.Time

	mu    sync.Mutex
	edits map[string]*edit
}

// New returns a Service.
func New(conns *conn.Service, history query.History, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{conns: conns, history: history, ids: ids, now: now, edits: map[string]*edit{}}
}

// edit is one open edit. mu serialises staging and commit on it.
type edit struct {
	mu         sync.Mutex
	id         string
	connection domain.Connection
	database   string
	schema     string
	info       TableInfo
	keyCols    []string
	keySource  string
	risky      bool
	changes    []Change
	compiled   []staged
	warnings   []string
	result     *CommitResult // the stored answer of a finished commit (commits are idempotent)
	touched    time.Time
}

// OpenRequest starts an edit. Give Table, or the SELECT the rows came from in SQL.
type OpenRequest struct {
	Connection string `json:"connection"` // name or id
	Database   string `json:"database,omitempty"`
	Schema     string `json:"schema,omitempty"`
	Table      string `json:"table,omitempty"`
	SQL        string `json:"sql,omitempty"`
	// Columns are the names of the result's columns; each must be a column of the table.
	Columns []string `json:"columns,omitempty"`
	// ResultColumns are the columns of the result the rows came from. When they say which table they belong to
	// (Table is set on every one) that table is used and SQL is not parsed.
	ResultColumns []domain.Column `json:"-"`
}

// Info describes an open edit.
type Info struct {
	ID           string              `json:"id"`
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Table        TableInfo           `json:"table"`
	// KeyColumns find a row; empty when the table has no key (insert still works).
	KeyColumns []string `json:"keyColumns"`
	// KeySource is "primary key", "unique key" or "chosen columns".
	KeySource string `json:"keySource,omitempty"`
	// Risk is set when the key columns may match more than one row.
	Risk string `json:"risk,omitempty"`
	// ReadOnlyReason is why update and delete are unavailable ("" when they are).
	ReadOnlyReason string   `json:"readOnlyReason,omitempty"`
	Mode           string   `json:"mode"`
	Changes        []Change `json:"changes"`
	Warnings       []string `json:"warnings,omitempty"`
}

func (s *Service) get(id string) (*edit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.edits[id]
	if !ok {
		return nil, errs.New(errs.NotFound, "That edit is not open any more.").WithHint("Open the table for editing again.")
	}
	e.touched = s.now()
	return e, nil
}

func (e *edit) view() Info {
	i := Info{ID: e.id, ConnectionID: e.connection.ID, Table: e.info, KeyColumns: nonNil(e.keyCols), KeySource: e.keySource,
		Mode: string(e.connection.Mode), Changes: nonNil(e.changes), Warnings: e.warnings}
	if e.risky {
		i.Risk = "The columns " + strings.Join(e.keyCols, ", ") + " are not unique, so a change may match more than one row. " +
			"The commit refuses to touch more than one row per change."
	}
	if len(e.keyCols) == 0 {
		i.ReadOnlyReason = "The table has no primary key or unique key, so rows cannot be found one by one. Insert still works; pick key columns to accept the risk."
	}
	return i
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Open resolves the table, reads its columns and keys, and starts an edit with nothing staged.
func (s *Service) Open(ctx context.Context, req OpenRequest) (Info, error) {
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return Info{}, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return Info{}, err
	}
	if !supported(d) {
		return Info{}, unsupported(d)
	}
	ref := domain.ObjectRef{Name: req.Table, Schema: req.Schema, Kind: domain.KindTable}
	switch {
	case len(req.ResultColumns) > 0 && req.ResultColumns[0].Table != "":
		var names []string
		if ref, names, err = fromResultColumns(req.ResultColumns); err != nil {
			return Info{}, err
		}
		req.Columns = names
	case req.Table != "" && req.SQL != "":
		return Info{}, errs.New(errs.InvalidArgument, "Give the table or the SQL, not both.").WithDetail("field: sql")
	case req.SQL != "":
		if ref, err = ResolveSourceTable(d, req.SQL); err != nil {
			return Info{}, err
		}
		if ref.Schema == "" {
			ref.Schema = req.Schema
		}
	case req.Table == "":
		return Info{}, errs.New(errs.InvalidArgument, "A table or a SELECT is required.").WithDetail("field: table")
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, conn.ReadOnly())
	if err != nil {
		return Info{}, err
	}
	defer func() { _ = sess.Close() }()
	info, err := Describe(ctx, sess, d, ref)
	if err != nil {
		return Info{}, err
	}
	for _, name := range req.Columns {
		if _, ok := info.column(name); !ok {
			return Info{}, errs.Newf(errs.NotSupported, "The result column %q is not a column of %s, so the result is not a plain view of the table.", name, info.Ref.Name).
				WithHint("Select the table's own columns, without expressions or aliases, to edit them.")
		}
	}
	e := &edit{id: s.ids.New(), connection: c, database: req.Database, schema: req.Schema, info: info, touched: s.now()}
	switch {
	case len(info.PrimaryKey) > 0:
		e.keyCols, e.keySource = info.PrimaryKey, "primary key"
	case len(info.UniqueKeys) > 0:
		e.keyCols, e.keySource = info.UniqueKeys[0], "unique key"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, old := range s.edits { // forget edits nobody touched for an hour
		if s.now().Sub(old.touched) > editIdleTTL {
			delete(s.edits, id)
		}
	}
	if len(s.edits) >= maxEdits {
		return Info{}, errs.New(errs.Conflict, "Too many edits are open.").WithHint("Commit or discard some of them.")
	}
	s.edits[e.id] = e
	return e.view(), nil
}

// SetKey chooses the columns that find a row, for a table without a usable key or to override it. Columns that
// are not a primary or unique key need acceptRisk; the commit still refuses a change that matches several rows.
// Staged update and delete changes are dropped, because they were typed for the old key.
func (s *Service) SetKey(id string, cols []string, acceptRisk bool) (Info, error) {
	e, err := s.get(id)
	if err != nil {
		return Info{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(cols) == 0 {
		return Info{}, errs.New(errs.InvalidArgument, "Pick at least one key column.").WithDetail("field: keyColumns")
	}
	seen := map[string]bool{}
	for _, c := range cols {
		if _, ok := e.info.column(c); !ok || seen[c] {
			return Info{}, errs.Newf(errs.InvalidArgument, "%q is not a (single) column of the table.", c).WithDetail("field: keyColumns")
		}
		seen[c] = true
	}
	risky := !e.info.IsUnique(cols)
	if risky && !acceptRisk {
		return Info{}, errs.New(errs.NoPrimaryKey, "These columns are not a primary or unique key, so a change could match several rows.").
			WithNextAction("confirm").WithRisk("write").WithHint("Accept the risk to use them; a change that matches more than one row is refused at commit.")
	}
	e.keyCols, e.risky, e.keySource = cols, risky, "unique key"
	if risky {
		e.keySource = "chosen columns"
	} else if len(cols) == len(e.info.PrimaryKey) && e.info.IsUnique(cols) && sameSet(cols, e.info.PrimaryKey) {
		e.keySource = "primary key"
	}
	var kept []Change
	var keptC []staged
	for i, ch := range e.changes {
		if ch.Op == OpInsert {
			kept, keptC = append(kept, ch), append(keptC, e.compiled[i])
		}
	}
	e.changes, e.compiled = kept, keptC
	e.result = nil
	return e.view(), nil
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, x := range b {
		if !m[x] {
			return false
		}
	}
	return true
}

// Stage adds changes to an edit. They are checked together: if one is invalid none is added.
func (s *Service) Stage(id string, changes ...Change) (Info, error) {
	e, err := s.get(id)
	if err != nil {
		return Info{}, err
	}
	d, err := s.conns.Dialect(e.connection)
	if err != nil {
		return Info{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.changes)+len(changes) > MaxChanges {
		return Info{}, errs.Newf(errs.InvalidArgument, "An edit holds at most %d changes.", MaxChanges).WithDetail("field: changes")
	}
	var add []staged
	var kept []Change
	var warns []string
	for i, ch := range changes {
		st, err := compile(d, e.info, e.keyCols, ch)
		if err != nil {
			return Info{}, errs.From(err).WithDetail(strings.TrimSpace("change " + itoa(i+1) + ". " + errs.From(err).Detail))
		}
		if st.noop() {
			warns = append(warns, "Change "+itoa(i+1)+" sets every column to the value it already has, so it was left out.")
			continue
		}
		add, kept = append(add, st), append(kept, ch)
	}
	e.compiled, e.changes = append(e.compiled, add...), append(e.changes, kept...)
	e.warnings = warns
	e.result = nil
	return e.view(), nil
}

// Unstage removes the change at index (0-based).
func (s *Service) Unstage(id string, index int) (Info, error) {
	e, err := s.get(id)
	if err != nil {
		return Info{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if index < 0 || index >= len(e.changes) {
		return Info{}, errs.New(errs.InvalidArgument, "There is no staged change with that number.").WithDetail("field: index")
	}
	e.changes = append(e.changes[:index:index], e.changes[index+1:]...)
	e.compiled = append(e.compiled[:index:index], e.compiled[index+1:]...)
	e.result = nil
	return e.view(), nil
}

// Discard drops an edit and everything staged in it. Discarding twice is fine.
func (s *Service) Discard(id string) {
	s.mu.Lock()
	delete(s.edits, id)
	s.mu.Unlock()
}

// Get returns the state of an open edit.
func (s *Service) Get(id string) (Info, error) {
	e, err := s.get(id)
	if err != nil {
		return Info{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.view(), nil
}

// statements builds the statements of every staged change.
func (e *edit) statements(d domain.Dialect) []Statement {
	out := make([]Statement, len(e.compiled))
	for i, st := range e.compiled {
		sql, args, find, lock, fargs := build(d, e.info.Ref, st, true)
		disp, _, _, _, _ := build(d, e.info.Ref, st, false)
		out[i] = Statement{Change: i, Op: st.op, SQL: sql, Args: nonNil(args), Display: disp, Expect: 1,
			CountSQL: find, LockSQL: lock, FindArgs: fargs}
	}
	return out
}

// decide runs the Guard over the statements of an edit.
func decide(caller guard.Caller, c domain.Connection, d domain.Dialect, stmts []Statement) (guard.Decision, error) {
	sqls := make([]string, len(stmts))
	for i, st := range stmts {
		sqls[i] = st.SQL
	}
	dec, err := guard.Check(caller, c.Mode, d, strings.Join(sqls, ";\n"))
	if err != nil {
		return dec, err
	}
	if len(dec.Statements) != len(stmts) { // the placeholders confused the splitter: refuse rather than guess
		return dec, errs.New(errs.Internal, "The statements could not be checked one by one.")
	}
	return dec, nil
}

func (s *Service) record(ctx context.Context, c domain.Connection, caller guard.Caller, database, schema, sql, status string, rows *int64, runErr error, d time.Duration) {
	h := query.HistoryEntry{ID: s.ids.New(), At: s.now().UTC(), ConnectionID: c.ID, ConnectionName: c.Name, Catalog: database, Schema: schema,
		Kind: "query", SQL: sql, Status: status, DurationMs: d.Milliseconds(), Rows: rows, Caller: string(caller.Type)}
	if runErr != nil {
		pe := errs.From(runErr)
		h.ErrorCode, h.ErrorMessage = string(pe.Code), pe.Message
	}
	_ = s.history.Add(context.WithoutCancel(ctx), h) // a history failure never fails an edit
}

// fromResultColumns reads the source table from the columns of a result: every column must come from the same
// table (not an expression or a join), and the table's names for them are returned.
func fromResultColumns(cols []domain.Column) (domain.ObjectRef, []string, error) {
	ref := domain.ObjectRef{Schema: cols[0].Schema, Name: cols[0].Table, Kind: domain.KindTable}
	names := make([]string, len(cols))
	for i, c := range cols {
		if c.Table == "" || c.Table != ref.Name || c.Schema != ref.Schema {
			return ref, nil, errs.Newf(errs.NotSupported, "The result column %q does not come from one plain table column, so the result cannot be edited.", c.Name).
				WithHint("Select the table's own columns, without expressions or joins, to edit them.")
		}
		names[i] = c.Name
		if c.SourceName != "" {
			names[i] = c.SourceName
		}
	}
	return ref, names, nil
}
