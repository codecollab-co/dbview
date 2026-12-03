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

// MySQLFamilyEnv connects RunMySQLFamilyMeta to a MySQL or MariaDB server.
type MySQLFamilyEnv struct {
	MariaDB bool
	// Open returns a session on database db.
	Open func(t *testing.T, db string) driver.Session
	// Exec runs one statement as an administrator, with db as the default database ("" for none).
	Exec func(t *testing.T, db, sql string)
}

// RunMySQLFamilyMeta builds a database (r2_meta) with every kind of object the metadata reader describes, checks what it
// reads, and then recreates the objects in a second database from the DDL it returns and compares the result.
func RunMySQLFamilyMeta(t *testing.T, e MySQLFamilyEnv) {
	ctx := context.Background()
	const db, clone = "r2_meta", "r2_meta_clone"
	hidden := "INVISIBLE"
	if e.MariaDB {
		hidden = "IGNORED"
	}
	for _, name := range []string{db, clone} {
		e.Exec(t, "", "DROP DATABASE IF EXISTS "+name)
	}
	t.Cleanup(func() {
		for _, name := range []string{db, clone} {
			e.Exec(t, "", "DROP DATABASE IF EXISTS "+name)
		}
	})
	e.Exec(t, "", "CREATE DATABASE "+db)
	for _, stmt := range []string{
		"CREATE TABLE parent (id int NOT NULL AUTO_INCREMENT PRIMARY KEY, code varchar(20) NOT NULL COMMENT 'business code', UNIQUE KEY parent_code_key (code)) " +
			"ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='the parent table'",
		"CREATE TABLE child (id int NOT NULL AUTO_INCREMENT, parent_id int NOT NULL, label varchar(50) NULL, qty int NULL, " +
			"total int GENERATED ALWAYS AS (qty * 2) STORED, virt int GENERATED ALWAYS AS (qty + 1) VIRTUAL, " +
			"PRIMARY KEY (id), KEY child_label_idx (label, qty), KEY child_hidden (qty) " + hidden + ", " +
			"CONSTRAINT child_parent_fk FOREIGN KEY (parent_id) REFERENCES parent (id) ON DELETE CASCADE ON UPDATE RESTRICT, " +
			"CONSTRAINT qty_positive CHECK (qty > 0))",
		"CREATE VIEW child_v AS SELECT id, label FROM child",
		"CREATE FUNCTION twice(a int) RETURNS int DETERMINISTIC RETURN a * 2",
		"CREATE PROCEDURE bump() SELECT 1",
		"CREATE TRIGGER child_audit BEFORE INSERT ON child FOR EACH ROW SET NEW.qty = COALESCE(NEW.qty, 1)",
	} {
		e.Exec(t, db, stmt)
	}
	m := e.Open(t, db).Meta()
	get := func(m driver.MetadataReader, schema, name string) domain.TableDetail {
		t.Helper()
		d, err := m.Table(ctx, domain.ObjectRef{Schema: schema, Name: name, Kind: domain.KindTable})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return d
	}

	parent := get(m, db, "parent")
	if parent.Comment != "the parent table" || parent.Engine != "InnoDB" || !strings.HasPrefix(parent.Collation, "utf8mb4_unicode_ci") || parent.Charset != "utf8mb4" ||
		parent.Stats == nil || parent.Stats.DataBytes == nil || parent.Stats.CreatedAt == nil || parent.Owner != "" {
		t.Errorf("parent facts: %+v stats %+v", parent, parent.Stats)
	}
	if !parent.Columns[0].AutoIncrement || parent.Columns[1].Comment != "business code" {
		t.Errorf("parent columns: %+v", parent.Columns)
	}
	if len(parent.Uniques) != 1 || parent.Uniques[0].Name != "parent_code_key" || !reflect.DeepEqual(parent.Uniques[0].Columns, []string{"code"}) {
		t.Errorf("uniques: %+v", parent.Uniques)
	}
	if len(parent.Indexes) != 2 || !parent.Indexes[0].Primary || parent.Indexes[0].Name != "PRIMARY" || parent.Indexes[0].Method != "btree" || !parent.Indexes[1].Unique {
		t.Errorf("parent indexes: %+v", parent.Indexes)
	}

	child := get(m, db, "child")
	if child.Columns[4].Generated == nil || !child.Columns[4].Generated.Stored || child.Columns[4].Default != "" ||
		child.Columns[5].Generated == nil || child.Columns[5].Generated.Stored {
		t.Errorf("generated columns: %+v %+v", child.Columns[4], child.Columns[5])
	}
	if !strings.Contains(strings.ReplaceAll(child.Columns[4].Generated.Expression, "`", ""), "qty * 2") {
		t.Errorf("generation expression: %q", child.Columns[4].Generated.Expression)
	}
	if len(child.ForeignKeys) != 1 {
		t.Fatalf("foreign keys: %+v", child.ForeignKeys)
	}
	if fk := child.ForeignKeys[0]; fk.Name != "child_parent_fk" || !reflect.DeepEqual(fk.Columns, []string{"parent_id"}) || fk.RefSchema != db || fk.RefTable != "parent" ||
		!reflect.DeepEqual(fk.RefColumns, []string{"id"}) || fk.OnDelete != "CASCADE" || fk.OnUpdate != "RESTRICT" || fk.Deferrable {
		t.Errorf("foreign key: %+v", fk)
	}
	if len(child.Checks) != 1 || child.Checks[0].Name != "qty_positive" || !strings.Contains(strings.ReplaceAll(child.Checks[0].Expression, "`", ""), "qty") {
		t.Errorf("checks: %+v", child.Checks)
	}
	idx := map[string]domain.IndexInfo{}
	for _, ix := range child.Indexes {
		idx[ix.Name] = ix
	}
	if !reflect.DeepEqual(idx["child_label_idx"].Columns, []string{"label", "qty"}) || idx["child_label_idx"].Visible == nil || !*idx["child_label_idx"].Visible {
		t.Errorf("index: %+v", idx["child_label_idx"])
	}
	if h := idx["child_hidden"]; h.Visible == nil || *h.Visible {
		t.Errorf("a hidden index must say visible=false: %+v", h)
	}

	view, err := m.Table(ctx, domain.ObjectRef{Schema: db, Name: "child_v"})
	if err != nil || view.Ref.Kind != domain.KindView || view.Stats != nil || view.Comment != "" || len(view.Columns) != 2 {
		t.Errorf("view: %+v %v", view, err)
	}
	if b, _ := json.Marshal(parent); strings.Contains(string(b), ":null") {
		t.Errorf("null in %s", b)
	}

	// objects of every kind
	listed := func(kind domain.ObjectKind) string {
		refs, err := m.Objects(ctx, db, kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		var out []string
		for _, r := range refs {
			s := r.Name
			if r.Table != "" {
				s = r.Table + "." + s
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	for kind, want := range map[domain.ObjectKind]string{
		domain.KindTable: "child parent", domain.KindView: "child_v", domain.KindFunction: "twice", domain.KindProcedure: "bump",
		domain.KindTrigger: "child.child_audit", domain.KindMaterializedView: "", domain.KindType: "",
	} {
		if got := listed(kind); got != want {
			t.Errorf("%s: got %q, want %q", kind, got, want)
		}
	}
	if got := listed(domain.KindIndex); got != "child.PRIMARY child.child_hidden child.child_label_idx child.child_parent_fk parent.PRIMARY parent.parent_code_key" {
		t.Errorf("indexes: %s", got)
	}

	// columns by name
	hits, err := m.SearchColumns(ctx, db, "LAB", 10)
	if err != nil || len(hits) != 2 || hits[0].Object.Name != "child" || hits[1].Object.Name != "child_v" || hits[1].Object.Kind != domain.KindView {
		t.Errorf("column search: %+v %v", hits, err)
	}

	// DDL: the server's own text, and what it does not give is refused clearly
	ddl := func(kind domain.ObjectKind, name, table string) string {
		t.Helper()
		s, err := m.DDL(ctx, domain.ObjectRef{Schema: db, Name: name, Kind: kind, Table: table})
		if err != nil {
			t.Fatalf("%s %s: %v", kind, name, err)
		}
		return s
	}
	script := []string{ddl(domain.KindTable, "parent", ""), ddl(domain.KindTable, "child", ""), ddl(domain.KindFunction, "twice", ""),
		ddl(domain.KindProcedure, "bump", ""), ddl(domain.KindTrigger, "child_audit", ""), ddl(domain.KindView, "child_v", "")}
	if idxDDL := ddl(domain.KindIndex, "child_label_idx", "child"); !strings.Contains(idxDDL, "CREATE INDEX `child_label_idx` ON `r2_meta`.`child` (`label`, `qty`)") {
		t.Errorf("index DDL: %s", idxDDL)
	}
	if _, err := m.DDL(ctx, domain.ObjectRef{Schema: db, Name: "x", Kind: domain.KindMaterializedView}); errs.CodeOf(err) != errs.NotSupported {
		t.Errorf("a materialized view must be NOT_SUPPORTED: %v", err)
	}
	for _, ref := range []domain.ObjectRef{
		{Schema: db, Name: "ghost", Kind: domain.KindTable}, {Schema: db, Name: "ghost", Kind: domain.KindFunction}, {Schema: db, Name: "ghost", Kind: domain.KindTrigger},
		{Schema: db, Name: "ghost", Kind: domain.KindIndex},
	} {
		if _, err := m.DDL(ctx, ref); errs.CodeOf(err) != errs.NotFound {
			t.Errorf("%s: want NOT_FOUND, got %v", ref.Kind, err)
		}
	}

	e.Exec(t, "", "CREATE DATABASE "+clone)
	for _, s := range script {
		e.Exec(t, clone, s)
	}
	c := e.Open(t, clone).Meta()
	for _, name := range []string{"parent", "child"} {
		a, b := get(m, db, name), get(c, clone, name)
		a.Stats, b.Stats = nil, nil
		a.Ref.Schema, b.Ref.Schema = "", ""
		for i := range a.ForeignKeys { // the clone's keys point into the clone
			a.ForeignKeys[i].RefSchema = ""
		}
		for i := range b.ForeignKeys {
			b.ForeignKeys[i].RefSchema = ""
		}
		if !reflect.DeepEqual(a, b) {
			aj, _ := json.MarshalIndent(a, "", " ")
			bj, _ := json.MarshalIndent(b, "", " ")
			t.Errorf("%s differs after the round trip\noriginal:\n%s\nclone:\n%s", name, aj, bj)
		}
	}
	for _, kind := range []domain.ObjectKind{domain.KindFunction, domain.KindProcedure, domain.KindTrigger, domain.KindView} {
		a, _ := m.Objects(ctx, db, kind)
		b, _ := c.Objects(ctx, clone, kind)
		if len(a) != 1 || len(b) != 1 {
			t.Errorf("%s: original %d, clone %d", kind, len(a), len(b))
		}
	}
}
