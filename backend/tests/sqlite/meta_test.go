package sqlite_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

const metaSQL = `
CREATE TABLE parent (id INTEGER PRIMARY KEY, code TEXT NOT NULL UNIQUE, note TEXT);
CREATE TABLE child (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE ON UPDATE SET NULL,
  label TEXT,
  qty INTEGER CHECK (qty > 0),
  "we, ird" TEXT DEFAULT 'a,b(',
  total INTEGER GENERATED ALWAYS AS (qty * (2 + 1)) STORED,
  virt INTEGER AS (qty + 1),
  CONSTRAINT label_len CHECK (length(label) < 100)
);
CREATE INDEX child_label_idx ON child (label, qty) WHERE qty > 1;
CREATE INDEX child_lower_idx ON child (lower(label), (qty + 1) DESC);
CREATE UNIQUE INDEX child_uq ON child (parent_id, label);
CREATE VIEW child_v AS SELECT id, label FROM child;
CREATE TRIGGER child_audit BEFORE INSERT ON child BEGIN SELECT 1; END;
CREATE TABLE pairs (a, b, UNIQUE (a, b));
CREATE TABLE refs (x, y, FOREIGN KEY (x) REFERENCES pairs (a), FOREIGN KEY (y) REFERENCES parent);
CREATE TABLE kv (k TEXT PRIMARY KEY, v) WITHOUT ROWID;
`

func metaDB(t *testing.T, path string) {
	t.Helper()
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(metaSQL); err != nil {
		t.Fatal(err)
	}
}

func TestTableDetailIsDeep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta.db")
	metaDB(t, path)
	m := open(t, cfg(path, true)).Meta()
	ctx := context.Background()
	get := func(name string) domain.TableDetail {
		d, err := m.Table(ctx, domain.ObjectRef{Name: name, Kind: domain.KindTable})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return d
	}

	child := get("child")
	if !child.Columns[0].AutoIncrement || child.Columns[1].AutoIncrement {
		t.Errorf("auto-increment: %+v", child.Columns)
	}
	if g := child.Columns[5].Generated; g == nil || !g.Stored || g.Expression != "qty * (2 + 1)" {
		t.Errorf("stored column: %+v", child.Columns[5])
	}
	if g := child.Columns[6].Generated; g == nil || g.Stored || g.Expression != "qty + 1" {
		t.Errorf("virtual column: %+v", child.Columns[6])
	}
	if child.Columns[4].Name != "we, ird" || child.Columns[4].Default != "'a,b('" {
		t.Errorf("a name and a default with commas: %+v", child.Columns[4])
	}
	if !reflect.DeepEqual(child.ForeignKeys, []domain.ForeignKey{{Columns: []string{"parent_id"}, RefSchema: "main", RefTable: "parent", RefColumns: []string{"id"}, OnUpdate: "SET NULL", OnDelete: "CASCADE"}}) {
		t.Errorf("foreign keys: %+v", child.ForeignKeys)
	}
	wantChecks := []domain.CheckConstraint{{Expression: "qty > 0"}, {Name: "label_len", Expression: "length(label) < 100"}}
	if !reflect.DeepEqual(child.Checks, wantChecks) {
		t.Errorf("checks: %+v", child.Checks)
	}
	byName := map[string]domain.IndexInfo{}
	for _, ix := range child.Indexes {
		byName[ix.Name] = ix
	}
	if ix := byName["child_label_idx"]; !reflect.DeepEqual(ix.Columns, []string{"label", "qty"}) || ix.Where != "qty > 1" || ix.Unique || ix.Primary {
		t.Errorf("partial index: %+v", ix)
	}
	if ix := byName["child_lower_idx"]; !reflect.DeepEqual(ix.Columns, []string{"(lower(label))", "(qty + 1)"}) {
		t.Errorf("expression index: %+v", ix)
	}
	if ix := byName["child_uq"]; !ix.Unique || !reflect.DeepEqual(ix.Columns, []string{"parent_id", "label"}) || ix.Method != "" || ix.Visible != nil {
		t.Errorf("unique index: %+v", ix)
	}

	parent := get("parent")
	if len(parent.Uniques) != 1 || parent.Uniques[0].Name != "" || !reflect.DeepEqual(parent.Uniques[0].Columns, []string{"code"}) {
		t.Errorf("uniques: %+v", parent.Uniques)
	}
	if !parent.Columns[0].AutoIncrement || parent.Comment != "" || parent.Owner != "" || parent.Stats != nil {
		t.Errorf("parent: %+v", parent)
	}
	// the key of "refs" is spelled out for a foreign key that names no column
	refs := get("refs")
	if len(refs.ForeignKeys) != 2 || !reflect.DeepEqual(refs.ForeignKeys[0].RefColumns, []string{"id"}) || !reflect.DeepEqual(refs.ForeignKeys[1].RefColumns, []string{"a"}) {
		t.Errorf("implicit key: %+v", refs.ForeignKeys)
	}
	if kv := get("kv"); kv.Columns[0].AutoIncrement || !reflect.DeepEqual(kv.PrimaryKey, []string{"k"}) {
		t.Errorf("a WITHOUT ROWID table has no rowid alias: %+v", kv)
	}
	if v, err := m.Table(ctx, domain.ObjectRef{Name: "child_v"}); err != nil || v.Ref.Kind != domain.KindView || len(v.Indexes) != 0 {
		t.Errorf("view: %+v %v", v, err)
	}
	if b, _ := json.Marshal(child); strings.Contains(string(b), ":null") {
		t.Errorf("null in %s", b)
	}
}

func TestObjectsAndColumnSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta.db")
	metaDB(t, path)
	m := open(t, cfg(path, true)).Meta()
	ctx := context.Background()
	triggers, err := m.Objects(ctx, "", domain.KindTrigger)
	if err != nil || len(triggers) != 1 || triggers[0].Name != "child_audit" || triggers[0].Table != "child" {
		t.Errorf("triggers: %+v %v", triggers, err)
	}
	indexes, err := m.Objects(ctx, "", domain.KindIndex)
	var names []string
	for _, ix := range indexes {
		names = append(names, ix.Table+"."+ix.Name)
	}
	if err != nil || strings.Join(names, " ") != "child.child_label_idx child.child_lower_idx child.child_uq" {
		t.Errorf("indexes: %v %v", names, err)
	}
	for _, kind := range []domain.ObjectKind{domain.KindFunction, domain.KindProcedure, domain.KindSequence, domain.KindMaterializedView, domain.KindType} {
		if got, err := m.Objects(ctx, "", kind); err != nil || len(got) != 0 {
			t.Errorf("%s: %v %v", kind, got, err)
		}
	}
	hits, err := m.SearchColumns(ctx, "", "LABEL", 10)
	if err != nil || len(hits) != 2 || hits[0].Object.Name != "child" || hits[1].Object.Name != "child_v" || hits[1].Object.Kind != domain.KindView {
		t.Errorf("column search: %+v %v", hits, err)
	}
	if hits, _ := m.SearchColumns(ctx, "", "a", 3); len(hits) != 3 {
		t.Errorf("limit: %d", len(hits))
	}
}

func TestDDLRoundTripInAFreshFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	metaDB(t, src)
	m := open(t, cfg(src, true)).Meta()
	ctx := context.Background()
	var script []string
	for _, name := range []string{"parent", "child", "pairs", "refs", "kv"} {
		text, err := m.DDL(ctx, domain.ObjectRef{Name: name, Kind: domain.KindTable})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		script = append(script, text)
	}
	for _, o := range []domain.ObjectRef{{Name: "child_v", Kind: domain.KindView}, {Name: "child_audit", Kind: domain.KindTrigger}} {
		text, err := m.DDL(ctx, o)
		if err != nil || !strings.Contains(text, o.Name) {
			t.Fatalf("%s: %q %v", o.Name, text, err)
		}
	}
	if text, err := m.DDL(ctx, domain.ObjectRef{Name: "child_uq", Kind: domain.KindIndex}); err != nil || text != "CREATE UNIQUE INDEX child_uq ON child (parent_id, label);" {
		t.Errorf("index DDL: %q %v", text, err)
	}
	dst := filepath.Join(dir, "dst.db")
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dst}).String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(strings.Join(script, "\n")); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(script, "\n"))
	}
	_ = db.Close()
	c := open(t, cfg(dst, true)).Meta()
	for _, name := range []string{"parent", "child", "pairs", "refs", "kv"} {
		a, _ := m.Table(ctx, domain.ObjectRef{Name: name, Kind: domain.KindTable})
		b, err := c.Table(ctx, domain.ObjectRef{Name: name, Kind: domain.KindTable})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			aj, _ := json.MarshalIndent(a, "", " ")
			bj, _ := json.MarshalIndent(b, "", " ")
			t.Errorf("%s differs after the round trip\noriginal:\n%s\nclone:\n%s", name, aj, bj)
		}
	}
	for _, tc := range []struct {
		ref  domain.ObjectRef
		code errs.Code
	}{
		{domain.ObjectRef{Name: "ghost", Kind: domain.KindTable}, errs.NotFound},
		{domain.ObjectRef{Name: "ghost", Kind: domain.KindTrigger}, errs.NotFound},
		{domain.ObjectRef{Name: "x", Kind: domain.KindFunction}, errs.NotSupported},
		{domain.ObjectRef{Name: "x", Kind: domain.KindSequence}, errs.NotSupported},
	} {
		if _, err := m.DDL(ctx, tc.ref); errs.CodeOf(err) != tc.code {
			t.Errorf("%s %s: want %s, got %v", tc.ref.Kind, tc.ref.Name, tc.code, err)
		}
	}
}
