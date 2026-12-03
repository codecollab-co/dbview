package ddl_test

import (
	"context"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func clone(t ddl.Table) ddl.Table {
	t.Columns = append([]ddl.Column(nil), t.Columns...)
	t.Uniques = append([]ddl.Unique(nil), t.Uniques...)
	t.Checks = append([]ddl.Check(nil), t.Checks...)
	t.ForeignKeys = append([]ddl.ForeignKey(nil), t.ForeignKeys...)
	t.Indexes = append([]ddl.Index(nil), t.Indexes...)
	if t.PrimaryKey != nil {
		pk := *t.PrimaryKey
		t.PrimaryKey = &pk
	}
	return t
}

func TestAlterVariants(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			parent := parentTable()
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
			l.exec("INSERT INTO parents (id, label) VALUES (1, 'one'), (2, 'two'), (3, 'three')")
			cur := ddl.Table{Name: "v", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "a", Type: "varchar", Length: 20}, {Name: "b", Type: "integer"}, {Name: "c", Type: "integer"}},
				PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &cur})
			l.exec("INSERT INTO v (id, a, b, c) VALUES (1, 'x', 10, 100), (2, 'y', 20, 200), (3, 'z', 30, 300)")

			steps := []struct {
				name   string
				mutate func(*ddl.Table)
				frag   string
			}{
				{"not null and default", func(x *ddl.Table) { x.Columns[2].NotNull, x.Columns[2].Default = true, "5" }, "5"},
				{"drop default", func(x *ddl.Table) { x.Columns[2].Default = "" }, "b"},
				{"allow null", func(x *ddl.Table) { x.Columns[2].NotNull = false }, "b"},
				{"retype to bigint", func(x *ddl.Table) { x.Columns[2].Type = "bigint" }, "b"},
				{"retype varchar to text", func(x *ddl.Table) { x.Columns[1].Type, x.Columns[1].Length = "text", 0 }, "a"},
				{"add unique", func(x *ddl.Table) { x.Uniques = []ddl.Unique{{Name: "uq_c", Columns: []string{"c"}}} }, "uq_c"},
				{"drop unique", func(x *ddl.Table) { x.Uniques = nil }, "uq_c"},
				{"add index", func(x *ddl.Table) { x.Indexes = []ddl.Index{{Name: "ix_bc", Columns: []string{"b", "c"}}} }, "ix_bc"},
				{"add check", func(x *ddl.Table) { x.Checks = []ddl.Check{{Name: "ck_c", Expr: "c > 0"}} }, "ck_c"},
				{"change check", func(x *ddl.Table) { x.Checks = []ddl.Check{{Name: "ck_c", Expr: "c > 50"}} }, "ck_c"},
				{"drop check and index", func(x *ddl.Table) { x.Checks, x.Indexes = nil, nil }, "ck_c"},
				{"add foreign key", func(x *ddl.Table) {
					x.ForeignKeys = []ddl.ForeignKey{{Name: "fk_b", Columns: []string{"id"}, RefTable: "parents", RefColumns: []string{"id"}}}
				}, "fk_b"},
				{"change foreign key action", func(x *ddl.Table) { x.ForeignKeys[0].OnDelete = "CASCADE" }, "fk_b"},
				{"drop foreign key", func(x *ddl.Table) { x.ForeignKeys = nil }, "fk_b"},
				{"change primary key", func(x *ddl.Table) { x.PrimaryKey = &ddl.PrimaryKey{Columns: []string{"id", "c"}} }, "PRIMARY KEY"},
				{"back to single key", func(x *ddl.Table) { x.PrimaryKey = &ddl.PrimaryKey{Columns: []string{"id"}} }, "PRIMARY KEY"},
				{"drop primary key", func(x *ddl.Table) { x.PrimaryKey = nil }, "id"},
				{"table comment", func(x *ddl.Table) { x.Comment = "a comment" }, "COMMENT"},
				{"drop a column", func(x *ddl.Table) { x.Columns = x.Columns[:3] }, "c"},
			}
			for _, st := range steps {
				if st.name == "table comment" && tgt.name == "sqlite" {
					continue
				}
				next := clone(cur)
				st.mutate(&next)
				p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &next})
				if err != nil {
					t.Fatalf("%s: %v", st.name, err)
				}
				if p.Empty {
					t.Fatalf("%s: the plan is empty", st.name)
				}
				if !strings.Contains(sqlOf(p), st.frag) && tgt.name != "sqlite" {
					t.Errorf("%s: the plan lacks %q:\n%s", st.name, st.frag, sqlOf(p))
				}
				if out, err := l.apply(context.Background(), "lab", l.at(ddl.Spec{Action: ddl.AlterTable, Table: &next})); err != nil {
					t.Fatalf("%s: %v\n%s\n%+v", st.name, err, sqlOf(p), out.Steps)
				}
				again, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &next})
				if err != nil || !again.Empty {
					t.Fatalf("%s: not idempotent: %v\n%s", st.name, err, sqlOf(again))
				}
				if got := l.scalar("SELECT count(*) FROM v"); got != "3" {
					t.Fatalf("%s: %s rows left", st.name, got)
				}
				cur = next
			}
			if got := l.scalar("SELECT a FROM v WHERE id = 3"); got != "z" {
				t.Errorf("data changed: %q", got)
			}
		})
	}
}

func TestSQLiteRebuildKeepsViewsAndTriggers(t *testing.T) {
	l := newLab(t, targets[3], "full")
	tb := ddl.Table{Name: "r", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "n", Type: "text"}}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
	l.must(ddl.Spec{Action: ddl.CreateView, Name: "r_view", Definition: "SELECT id, n FROM r"})
	l.must(ddl.Spec{Action: ddl.CreateRoutine, Routine: ddl.Trigger, Name: "r_log", Definition: "CREATE TRIGGER r_log AFTER INSERT ON r BEGIN UPDATE r SET n = upper(n) WHERE id = NEW.id; END"})
	l.exec("INSERT INTO r (id, n) VALUES (1, 'a')")

	want := clone(tb)
	want.Columns = append(want.Columns, ddl.Column{Name: "extra", Type: "integer", NotNull: true, Default: "0"})
	want.Checks = []ddl.Check{{Name: "ck_id", Expr: "id > 0"}} // a check forces the rebuild
	p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
	if err != nil {
		t.Fatal(err)
	}
	sql := sqlOf(p)
	for _, frag := range []string{"PRAGMA foreign_keys = OFF", "BEGIN", "DROP VIEW", "DROP TABLE", "RENAME TO", "CREATE VIEW", "CREATE TRIGGER", "COMMIT", "PRAGMA foreign_keys = ON"} {
		if !strings.Contains(sql, frag) {
			t.Errorf("rebuild plan lacks %q:\n%s", frag, sql)
		}
	}
	if !p.Transactional || !hasRisk(p, ddl.RiskRewrite) {
		t.Errorf("rebuild must be transactional and flagged as a rewrite: %+v", p)
	}
	l.must(ddl.Spec{Action: ddl.AlterTable, Table: &want})
	l.exec("INSERT INTO r (id, n) VALUES (2, 'b')")
	if got := l.scalar("SELECT n FROM r_view WHERE id = 2"); got != "B" {
		t.Errorf("the view or the trigger did not survive the rebuild: %q", got)
	}
	if got := l.scalar("SELECT extra FROM r WHERE id = 1"); got != "0" {
		t.Errorf("default for the new column: %q", got)
	}
}

func TestSQLiteForeignKeyCheckRollsBack(t *testing.T) {
	l := newLab(t, targets[3], "full")
	parent := parentTable()
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
	tb := ddl.Table{Name: "c", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "p", Type: "integer"}}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
	l.exec("INSERT INTO c (id, p) VALUES (1, 99)") // no parent 99
	want := clone(tb)
	want.ForeignKeys = []ddl.ForeignKey{{Name: "fk_p", Columns: []string{"p"}, RefTable: "parents", RefColumns: []string{"id"}}}
	out, err := l.apply(context.Background(), "lab", l.at(ddl.Spec{Action: ddl.AlterTable, Table: &want}))
	if errs.CodeOf(err) != errs.ConstraintViolation || !out.RolledBack {
		t.Fatalf("a row without a parent should fail the rebuild and roll it back: %v %+v", err, out)
	}
	got, _ := l.table("c")
	if len(got.ForeignKeys) != 0 || l.scalar("SELECT count(*) FROM c") != "1" {
		t.Errorf("the table changed: %+v", got)
	}
}

func TestNativeSQLiteAlterNeedsNoRebuild(t *testing.T) {
	l := newLab(t, targets[3], "full")
	tb := ddl.Table{Name: "n", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "x", Type: "text"}}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
	want := clone(tb)
	want.Columns = append(want.Columns, ddl.Column{Name: "y", Type: "integer"})
	want.Columns[1] = ddl.Column{Name: "x2", From: "x", Type: "text"}
	want.Indexes = []ddl.Index{{Name: "ix_y", Columns: []string{"y"}}}
	p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sqlOf(p), "DROP TABLE") || !strings.Contains(sqlOf(p), "RENAME COLUMN") || !strings.Contains(sqlOf(p), "ADD COLUMN") {
		t.Errorf("a rename, an add and an index should not rebuild:\n%s", sqlOf(p))
	}
}

func TestPostgresIdentityAndRename(t *testing.T) {
	l := newLab(t, targets[0], "full")
	tb := ddl.Table{Name: "idt", Columns: []ddl.Column{{Name: "id", Type: "integer", NotNull: true}, {Name: "v", Type: "text"}}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
	want := clone(tb)
	want.Columns[0].Identity = true
	if p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want}); err != nil || !strings.Contains(sqlOf(p), "ADD GENERATED BY DEFAULT AS IDENTITY") {
		t.Fatalf("%v\n%s", err, sqlOf(p))
	}
	l.must(ddl.Spec{Action: ddl.AlterTable, Table: &want})
	l.exec("INSERT INTO idt (v) VALUES ('a'), ('b')")
	if got := l.scalar("SELECT max(id) FROM idt"); got != "2" {
		t.Errorf("identity: %s", got)
	}
	want.Columns[0].Identity = false
	l.must(ddl.Spec{Action: ddl.AlterTable, Table: &want})
	if p, _ := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want}); !p.Empty {
		t.Errorf("not idempotent: %s", sqlOf(p))
	}
}

func TestMySQLEngineAndCharset(t *testing.T) {
	for _, tgt := range targets[1:3] {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			tb := ddl.Table{Name: "eng", Engine: "InnoDB", Charset: "utf8mb4", Collation: "utf8mb4_unicode_ci", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "t", Type: "varchar", Length: 10}}}
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
			if p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &tb}); err != nil || !p.Empty {
				t.Fatalf("not idempotent: %v %s", err, sqlOf(p))
			}
			want := clone(tb)
			want.Engine, want.Collation = "MyISAM", "utf8mb4_general_ci"
			p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if err != nil || !strings.Contains(sqlOf(p), "ENGINE") || !strings.Contains(sqlOf(p), "CONVERT TO CHARACTER SET") || !hasRisk(p, ddl.RiskRewrite) {
				t.Fatalf("%v\n%s", err, sqlOf(p))
			}
			l.must(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if p, _ := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want}); !p.Empty {
				t.Errorf("not idempotent: %s", sqlOf(p))
			}
			bad := clone(tb)
			bad.Engine = "x; DROP TABLE y"
			if _, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &bad}); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("engine injection: %v", err)
			}
		})
	}
	// other databases refuse the options instead of ignoring them
	l := newLab(t, targets[3], "full")
	tb := ddl.Table{Name: "e", Engine: "InnoDB", Columns: []ddl.Column{{Name: "id", Type: "integer"}}}
	if _, err := l.plan(ddl.Spec{Action: ddl.CreateTable, Table: &tb}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("engine on SQLite: %v", err)
	}
}

func TestPlanRefusesWrongFieldsAndUnknownJSON(t *testing.T) {
	l := newLab(t, targets[3], "full")
	tb := parentTable()
	for _, sp := range []ddl.Spec{
		{Action: "frobnicate"},
		{Action: ddl.DropTable, Name: "x", Table: &tb},
		{Action: ddl.CreateTable, Name: "x", Table: &tb},
		{Action: ddl.DropTable, Name: "x", NewName: "y"},
		{Action: ddl.DropTable, Name: "x", WithData: true},
		{Action: ddl.RenameTable, Name: "x", NewName: "y", Cascade: true},
		{Action: ddl.CreateTable, Table: nil},
	} {
		if _, err := l.plan(sp); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%+v: %v", sp, err)
		}
	}
	var sp ddl.Spec
	err := sp.UnmarshalJSON([]byte(`{"action":"drop_table","nmae":"x"}`))
	if errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown field: %v", err)
	}
	if err := sp.UnmarshalJSON([]byte(`{"action":"drop_table","name":"x"}`)); err != nil || sp.Name != "x" {
		t.Errorf("valid json: %v %+v", err, sp)
	}
}

func TestPortableTypePicker(t *testing.T) {
	for _, tgt := range targets {
		opts, err := ddl.Types(tgt.dialect)
		if err != nil || len(opts) != 17 {
			t.Fatalf("%s: %v %d", tgt.name, err, len(opts))
		}
		for _, o := range opts {
			if o.Native == "" || o.Label == "" {
				t.Errorf("%s %s: %+v", tgt.name, o.ID, o)
			}
		}
	}
	if _, err := ddl.Types("mssql"); errs.CodeOf(err) != errs.NotSupported {
		t.Errorf("mssql: %v", err)
	}
}

func TestHistoryRecordsEachStep(t *testing.T) {
	l := newLab(t, targets[3], "full")
	h := &memHistory{}
	svc := l.svc.WithHistory(h)
	tb := parentTable()
	req := ddl.Request{Connection: "lab", Caller: guard.Caller{Type: guard.CallerCLI}, Spec: ddl.Spec{Action: ddl.CreateTable, Table: &tb}}
	p, err := svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Apply(context.Background(), ddl.ApplyRequest{Request: req, Approved: true, Fingerprint: p.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	if len(h.entries) != len(p.Steps) || h.entries[0].Kind != "admin" || h.entries[0].Status != "ok" || !strings.Contains(h.entries[0].SQL, "CREATE TABLE") {
		t.Errorf("history: %+v", h.entries)
	}
}
