// Package er builds the model behind an ER diagram: tables with their columns and keys, and the relationships the
// foreign keys declare. It reads structure only. The layout (where each table sits) belongs to the UI and is stored
// as a saved diagram.
package er

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// MaxTables is the largest model one call builds. A bigger schema is asked for in parts, by table name.
const MaxTables = 1000

// Column is one column of a table in the diagram.
type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	// PrimaryKey, ForeignKey and Unique mark the column's part in a key. Unique means a unique constraint or index
	// with this column alone.
	PrimaryKey bool `json:"primaryKey,omitempty"`
	ForeignKey bool `json:"foreignKey,omitempty"`
	Unique     bool `json:"unique,omitempty"`
	// Comment is the column's comment, when the server keeps one.
	Comment string `json:"comment,omitempty"`
}

// Table is one box of the diagram.
type Table struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"` // table or view
	Comment string   `json:"comment,omitempty"`
	Columns []Column `json:"columns"`
	// RowEstimate is the server's own estimate; nil when it keeps none.
	RowEstimate *int64 `json:"rowEstimate,omitempty"`
}

// Relation is one foreign key, drawn from the child table (which holds the key) to the parent it points at.
type Relation struct {
	Name          string   `json:"name,omitempty"`
	Child         string   `json:"child"`
	ChildColumns  []string `json:"childColumns"`
	Parent        string   `json:"parent"`
	ParentSchema  string   `json:"parentSchema,omitempty"`
	ParentColumns []string `json:"parentColumns"`
	OnDelete      string   `json:"onDelete,omitempty"`
	OnUpdate      string   `json:"onUpdate,omitempty"`
	// ParentOptional is true when a child row may have no parent (some key column allows NULL): zero or one parent.
	// Otherwise exactly one.
	ParentOptional bool `json:"parentOptional"`
	// ChildMany is true when a parent can have many children. It is false when the key columns are unique in the
	// child (a one-to-one link).
	ChildMany bool `json:"childMany"`
}

// Model is what GetModel returns.
type Model struct {
	Connection string         `json:"connection"`
	Dialect    domain.Dialect `json:"dialect"`
	Database   string         `json:"database,omitempty"`
	Schema     string         `json:"schema"`
	Tables     []Table        `json:"tables"`
	// Relations holds the foreign keys between tables of the model. A key that points outside the model is not drawn;
	// the column still has ForeignKey set, and Outside lists the targets.
	Relations []Relation `json:"relations"`
	Outside   []Outside  `json:"outside"`
	// Missing lists requested tables that do not exist.
	Missing []string `json:"missing"`
}

// Outside is a foreign key whose parent is not part of the model.
type Outside struct {
	Child        string   `json:"child"`
	ChildColumns []string `json:"childColumns"`
	Parent       string   `json:"parent"`
	ParentSchema string   `json:"parentSchema,omitempty"`
}

// Request asks for a model. Tables empty means every table of the schema.
type Request struct {
	Connection string // name or id
	Database   string
	Schema     string
	Tables     []string
	// Views adds the schema's views (columns only, no keys).
	Views bool
}

// Service builds models and keeps saved diagrams.
type Service struct {
	conns *conn.Service
	repo  Repo
	ids   domain.IDGenerator
	now   func() time.Time
}

// New returns a Service. repo may be nil when saved diagrams are not needed.
func New(conns *conn.Service, repo Repo, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{conns: conns, repo: repo, ids: ids, now: now}
}

// Model reads the tables and builds the model.
func (s *Service) Model(ctx context.Context, req Request) (Model, error) {
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return Model{}, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return Model{}, err
	}
	sess, err := s.conns.Open(ctx, c, req.Database, "", conn.ReadOnly())
	if err != nil {
		return Model{}, err
	}
	defer func() { _ = sess.Close() }()
	m := Model{Connection: c.Name, Dialect: d, Database: req.Database, Schema: req.Schema, Tables: []Table{}, Relations: []Relation{}, Outside: []Outside{}, Missing: []string{}}
	return build(ctx, sess, m, req)
}

func build(ctx context.Context, sess driver.Session, m Model, req Request) (Model, error) {
	meta := sess.Meta()
	kinds := []domain.ObjectKind{domain.KindTable}
	if req.Views {
		kinds = append(kinds, domain.KindView)
	}
	have := map[string]domain.ObjectKind{}
	for _, k := range kinds {
		refs, err := meta.Objects(ctx, req.Schema, k)
		if err != nil {
			return m, err
		}
		for _, r := range refs {
			have[r.Name] = k
		}
	}
	names := req.Tables
	if len(names) == 0 {
		for n := range have {
			names = append(names, n)
		}
		sort.Strings(names)
	}
	if len(names) > MaxTables {
		return m, errs.Newf(errs.InvalidArgument, "The diagram would hold %d tables; the limit is %d.", len(names), MaxTables).
			WithHint("Pick the tables to show.")
	}
	inModel := map[string]bool{}
	var details []domain.TableDetail
	for _, n := range names {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		kind, ok := have[n]
		if !ok {
			m.Missing = append(m.Missing, n)
			continue
		}
		det, err := meta.Table(ctx, domain.ObjectRef{Catalog: req.Database, Schema: req.Schema, Name: n, Kind: kind})
		if err != nil {
			return m, err
		}
		if inModel[n] {
			continue
		}
		inModel[n] = true
		details = append(details, det)
	}
	for _, det := range details {
		if m.Schema == "" { // the default schema was asked for: say which one it is
			m.Schema = det.Ref.Schema
		}
		t, rels, out := fromDetail(det, string(have[det.Ref.Name]), req.Schema, inModel)
		m.Tables = append(m.Tables, t)
		m.Relations = append(m.Relations, rels...)
		m.Outside = append(m.Outside, out...)
	}
	return m, nil
}

// fromDetail turns one table's metadata into a diagram table and its relations.
func fromDetail(det domain.TableDetail, kind, schema string, inModel map[string]bool) (Table, []Relation, []Outside) {
	det.Normalize()
	if det.Ref.Schema != "" {
		schema = det.Ref.Schema
	}
	pk := set(det.PrimaryKey)
	fk := map[string]bool{}
	for _, f := range det.ForeignKeys {
		for _, c := range f.Columns {
			fk[c] = true
		}
	}
	// A column is unique on its own when a unique constraint or a unique index covers just that column.
	solo := map[string]bool{}
	for _, u := range det.Uniques {
		if len(u.Columns) == 1 {
			solo[u.Columns[0]] = true
		}
	}
	for _, x := range det.Indexes {
		if x.Unique && len(x.Columns) == 1 && x.Where == "" {
			solo[x.Columns[0]] = true
		}
	}
	if len(det.PrimaryKey) == 1 {
		solo[det.PrimaryKey[0]] = true
	}
	nullable := map[string]bool{}
	t := Table{Name: det.Ref.Name, Kind: kind, Comment: det.Comment, Columns: make([]Column, 0, len(det.Columns))}
	if det.Stats != nil {
		t.RowEstimate = det.Stats.RowEstimate
	}
	for _, c := range det.Columns {
		nullable[c.Name] = c.Nullable
		t.Columns = append(t.Columns, Column{Name: c.Name, Type: c.TypeName, Nullable: c.Nullable && !pk[c.Name], PrimaryKey: pk[c.Name], ForeignKey: fk[c.Name], Unique: solo[c.Name], Comment: c.Comment})
	}
	var rels []Relation
	var out []Outside
	for _, f := range det.ForeignKeys {
		if f.RefSchema != "" && schema != "" && f.RefSchema != schema || !inModel[f.RefTable] {
			out = append(out, Outside{Child: t.Name, ChildColumns: f.Columns, Parent: f.RefTable, ParentSchema: f.RefSchema})
			continue
		}
		optional := false
		for _, c := range f.Columns {
			optional = optional || nullable[c] && !pk[c]
		}
		rels = append(rels, Relation{Name: f.Name, Child: t.Name, ChildColumns: f.Columns, Parent: f.RefTable, ParentColumns: f.RefColumns,
			OnDelete: f.OnDelete, OnUpdate: f.OnUpdate, ParentOptional: optional, ChildMany: !coversUnique(det, f.Columns)})
	}
	return t, rels, out
}

// coversUnique reports whether the columns, as a set, are the primary key or a unique constraint or index of the table.
func coversUnique(det domain.TableDetail, cols []string) bool {
	same := func(other []string) bool {
		if len(other) != len(cols) {
			return false
		}
		a, b := set(cols), set(other)
		for k := range a {
			if !b[k] {
				return false
			}
		}
		return true
	}
	if len(det.PrimaryKey) > 0 && same(det.PrimaryKey) {
		return true
	}
	for _, u := range det.Uniques {
		if same(u.Columns) {
			return true
		}
	}
	for _, x := range det.Indexes {
		if x.Unique && x.Where == "" && same(x.Columns) {
			return true
		}
	}
	return false
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// Diagram is a saved diagram. State is the UI's own document (tables, positions, collapsed boxes, view); the core
// checks that it is a JSON object and keeps it as it is.
type Diagram struct {
	ID           string              `json:"id"`
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Name         string              `json:"name"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	State        json.RawMessage     `json:"state"`
	CreatedAt    time.Time           `json:"createdAt"`
	UpdatedAt    time.Time           `json:"updatedAt"`
}
