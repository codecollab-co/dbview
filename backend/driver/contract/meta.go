package contract

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Names of the tables the metadata checks create.
const (
	metaParent = "contract_meta_parent"
	metaChild  = "contract_meta_child"
)

// MetaFixture is the SQL that builds the two tables the metadata checks read. Create must make
//
//	contract_meta_parent (id auto-increment primary key, name NOT NULL), with the table comment "contract parent" and
//	  the comment "contract name" on column name, unless the harness lists Comments as unsupported;
//	contract_meta_child (id primary key, parent_id NOT NULL, label), a foreign key parent_id -> parent(id)
//	  ON DELETE CASCADE, and a plain index contract_meta_label_idx on (label).
//
// Drop removes them (child first); its errors are ignored. A nil Harness.Meta uses the built-in SQL of
// PostgreSQL, MySQL, MariaDB and SQLite.
type MetaFixture struct {
	Create, Drop []string
}

func builtinMeta(f flavor) *MetaFixture {
	drop := []string{"DROP TABLE IF EXISTS " + metaChild, "DROP TABLE IF EXISTS " + metaParent}
	switch f {
	case flavorPG:
		return &MetaFixture{Drop: drop, Create: []string{
			"CREATE TABLE " + metaParent + " (id serial PRIMARY KEY, name text NOT NULL)",
			"COMMENT ON TABLE " + metaParent + " IS 'contract parent'",
			"COMMENT ON COLUMN " + metaParent + ".name IS 'contract name'",
			"CREATE TABLE " + metaChild + " (id int PRIMARY KEY, parent_id int NOT NULL REFERENCES " + metaParent + " (id) ON DELETE CASCADE, label text)",
			"CREATE INDEX contract_meta_label_idx ON " + metaChild + " (label)",
		}}
	case flavorMySQL:
		return &MetaFixture{Drop: drop, Create: []string{
			"CREATE TABLE " + metaParent + " (id int NOT NULL AUTO_INCREMENT PRIMARY KEY, name varchar(50) NOT NULL COMMENT 'contract name') COMMENT='contract parent'",
			"CREATE TABLE " + metaChild + " (id int NOT NULL PRIMARY KEY, parent_id int NOT NULL, label varchar(50), " +
				"CONSTRAINT contract_meta_fk FOREIGN KEY (parent_id) REFERENCES " + metaParent + " (id) ON DELETE CASCADE, INDEX contract_meta_label_idx (label))",
		}}
	case flavorSQLite:
		return &MetaFixture{Drop: drop, Create: []string{
			"CREATE TABLE " + metaParent + " (id INTEGER PRIMARY KEY, name TEXT NOT NULL)",
			"CREATE TABLE " + metaChild + " (id INT PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES " + metaParent + " (id) ON DELETE CASCADE, label TEXT)",
			"CREATE INDEX contract_meta_label_idx ON " + metaChild + " (label)",
		}}
	}
	return nil
}

// metaTables builds the fixture on a read-write session and removes it when the test ends. It returns nil and
// skips the test when there is no fixture for the product.
func (h Harness) metaTables(t *testing.T) driver.Session {
	t.Helper()
	s := h.Open(t, false)
	fx := h.Meta
	if fx == nil {
		fx = builtinMeta(flavorOf(productOf(t, s)))
	}
	if fx == nil {
		t.Skip("no metadata fixture for this product (set Harness.Meta)")
	}
	drop := func() {
		for _, q := range fx.Drop {
			_, _, _ = run(t, s, q)
		}
	}
	drop()
	t.Cleanup(drop)
	for _, q := range fx.Create {
		mustRun(t, s, q)
	}
	return s
}

func (h Harness) detail(t *testing.T, m driver.MetadataReader, name string) domain.TableDetail {
	t.Helper()
	d, err := m.Table(context.Background(), domain.ObjectRef{Name: h.name(name), Kind: domain.KindTable})
	if err != nil {
		t.Fatalf("Table(%s): %v", name, err)
	}
	return d
}

func lower(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = strings.ToLower(s)
	}
	return out
}

// tableMetadata creates two linked tables and reads them back: key, auto-increment column, comments, index, foreign key.
func tableMetadata(t *testing.T, h Harness) {
	m := h.metaTables(t).Meta()
	parent, child := h.detail(t, m, metaParent), h.detail(t, m, metaChild)

	if !reflect.DeepEqual(lower(parent.PrimaryKey), []string{"id"}) || !strings.EqualFold(parent.Columns[0].Name, "id") || !parent.Columns[0].AutoIncrement {
		t.Errorf("the auto-increment key: %+v key %v", parent.Columns, parent.PrimaryKey)
	}
	if parent.Columns[1].AutoIncrement || child.Columns[0].AutoIncrement {
		t.Errorf("only the generated column is auto-increment: %+v %+v", parent.Columns, child.Columns)
	}
	if _, no := h.Unsupported[Comments]; !no {
		if parent.Comment != "contract parent" || parent.Columns[1].Comment != "contract name" {
			t.Errorf("comments: table %q column %q", parent.Comment, parent.Columns[1].Comment)
		}
	}
	if _, no := h.Unsupported[KeyIndex]; !no && !hasPrimary(parent.Indexes) {
		t.Errorf("the primary key must be listed as an index: %+v", parent.Indexes)
	}

	var label *domain.IndexInfo
	for i, ix := range child.Indexes {
		if strings.EqualFold(ix.Name, "contract_meta_label_idx") {
			label = &child.Indexes[i]
		}
	}
	if label == nil || !reflect.DeepEqual(lower(label.Columns), []string{"label"}) || label.Unique || label.Primary {
		t.Errorf("index contract_meta_label_idx: %+v", child.Indexes)
	}

	if len(child.ForeignKeys) != 1 {
		t.Fatalf("foreign keys: %+v", child.ForeignKeys)
	}
	fk := child.ForeignKeys[0] // OnUpdate is "" when the database has no ON UPDATE
	if !reflect.DeepEqual(lower(fk.Columns), []string{"parent_id"}) || !strings.EqualFold(fk.RefTable, metaParent) || !reflect.DeepEqual(lower(fk.RefColumns), []string{"id"}) ||
		fk.OnDelete != "CASCADE" || (fk.OnUpdate != "NO ACTION" && fk.OnUpdate != "RESTRICT" && fk.OnUpdate != "") {
		t.Errorf("foreign key: %+v", fk)
	}

	// every list is a list, and the JSON has no null in it
	for _, d := range []domain.TableDetail{parent, child} {
		if d.Columns == nil || d.PrimaryKey == nil || d.Indexes == nil || d.ForeignKeys == nil || d.Uniques == nil || d.Checks == nil {
			t.Errorf("a nil list in %+v", d)
		}
		if b, _ := json.Marshal(d); strings.Contains(string(b), ":null") {
			t.Errorf("null in %s", b)
		}
		if d.Ref.Kind != domain.KindTable {
			t.Errorf("kind: %q", d.Ref.Kind)
		}
	}
}

func hintOf(err error) string {
	if e, ok := errs.As(err); ok {
		return e.Hint
	}
	return ""
}

func hasPrimary(ixs []domain.IndexInfo) bool {
	for _, ix := range ixs {
		if ix.Primary {
			return true
		}
	}
	return false
}

// objectLists lists every kind: a database either lists it, or has none (empty), or says NOT_SUPPORTED; never an error of another kind.
func objectLists(t *testing.T, h Harness) {
	m := h.metaTables(t).Meta()
	ctx := context.Background()
	for _, kind := range domain.ObjectKinds {
		refs, err := m.Objects(ctx, "", kind)
		if err != nil {
			if errs.CodeOf(err) != errs.NotSupported {
				t.Errorf("%s: %v", kind, err)
			} else if hintOf(err) == "" {
				t.Errorf("%s: NOT_SUPPORTED needs a hint: %v", kind, err)
			}
			continue
		}
		if refs == nil {
			t.Errorf("%s: a nil list", kind)
		}
		for _, r := range refs {
			if r.Name == "" || r.Kind != kind {
				t.Errorf("%s: bad entry %+v", kind, r)
			}
		}
	}
	tables, err := m.Objects(ctx, "", domain.KindTable)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range tables {
		seen[strings.ToLower(r.Name)] = true
	}
	if !seen[metaParent] || !seen[metaChild] {
		t.Errorf("tables: %v", tables)
	}
	if indexes, err := m.Objects(ctx, "", domain.KindIndex); err == nil {
		found := false
		for _, ix := range indexes {
			found = found || strings.EqualFold(ix.Name, "contract_meta_label_idx") && strings.EqualFold(ix.Table, metaChild)
		}
		if !found {
			t.Errorf("index list: %+v", indexes)
		}
	}
}

// columnSearch finds a column by part of its name, with a limit.
func columnSearch(t *testing.T, h Harness) {
	m := h.metaTables(t).Meta()
	hits, err := m.SearchColumns(context.Background(), "", "PARENT_ID", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range hits {
		found = found || strings.EqualFold(c.Object.Name, metaChild) && strings.EqualFold(c.Column, "parent_id")
	}
	if !found {
		t.Errorf("hits: %+v", hits)
	}
	if one, err := m.SearchColumns(context.Background(), "", "id", 1); err != nil || len(one) != 1 {
		t.Errorf("the limit is not applied: %+v %v", one, err)
	}
	if none, err := m.SearchColumns(context.Background(), "", "no_such_column_zz", 5); err != nil || none == nil || len(none) != 0 {
		t.Errorf("no match must be an empty list: %#v %v", none, err)
	}
}

// ddlRoundTrip takes the DDL of both tables, then (unless the database cannot say it again) drops them, runs the DDL and
// reads the tables again: the metadata must be the same.
func ddlRoundTrip(t *testing.T, h Harness) {
	h.skipIf(t, DDL)
	s := h.metaTables(t)
	m := s.Meta()
	ctx := context.Background()
	before := map[string]domain.TableDetail{}
	var script []string
	for _, name := range []string{metaParent, metaChild} {
		text, err := m.DDL(ctx, domain.ObjectRef{Name: h.name(name), Kind: domain.KindTable})
		if err != nil {
			t.Fatalf("DDL(%s): %v", name, err)
		}
		if !strings.Contains(strings.ToLower(text), name) {
			t.Errorf("the DDL does not mention the table:\n%s", text)
		}
		script = append(script, text)
		before[name] = comparable(h.detail(t, m, name))
	}
	if _, err := m.DDL(ctx, domain.ObjectRef{Name: h.name("contract_meta_nope"), Kind: domain.KindTable}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("a missing table must be NOT_FOUND, got %v", err)
	}
	h.skipIf(t, DDLRerun)
	for _, q := range []string{"DROP TABLE " + metaChild, "DROP TABLE " + metaParent} {
		mustRun(t, s, q)
	}
	for _, text := range script {
		for _, stmt := range strings.Split(text, "\n\n") { // the DDL is statements separated by a blank line
			if stmt = strings.TrimSpace(stmt); stmt != "" {
				mustRun(t, s, stmt)
			}
		}
	}
	for _, name := range []string{metaParent, metaChild} {
		after := comparable(h.detail(t, m, name))
		if !reflect.DeepEqual(before[name], after) {
			bj, _ := json.MarshalIndent(before[name], "", " ")
			aj, _ := json.MarshalIndent(after, "", " ")
			t.Errorf("%s differs after running its DDL\nbefore:\n%s\nafter:\n%s", name, bj, aj)
		}
	}
}

// comparable drops what two correct copies of a table may differ in: the size estimates, and the default of an
// auto-increment column (Oracle names the sequence behind an identity column itself).
func comparable(d domain.TableDetail) domain.TableDetail {
	d.Stats = nil
	d.Columns = append([]domain.ColumnInfo(nil), d.Columns...)
	for i, c := range d.Columns {
		if c.AutoIncrement {
			d.Columns[i].Default = ""
		}
	}
	return d
}
