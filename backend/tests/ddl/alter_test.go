package ddl_test

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
)

func parentTable() ddl.Table {
	return ddl.Table{Name: "parents", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "label", Type: "varchar", Length: 40}},
		PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
}

func sqlOf(p ddl.Plan) string {
	var b strings.Builder
	for _, s := range p.Steps {
		b.WriteString(s.SQL + ";\n")
	}
	return b.String()
}

func TestAlterSequence(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			parent := parentTable()
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
			l.exec("INSERT INTO parents (id, label) VALUES (1, 'one'), (2, 'two')")

			tb := everyKind("items")
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
			l.exec("INSERT INTO items (small, int_col, active, title, code, body) VALUES (1, 5, true, 't1', 'c1', 'hello'), (2, 6, false, 't2', 'c2', 'world')")

			// the desired state: add a column, rename one, retype one, add an index, a check and a foreign key
			want := tb
			want.Columns = append([]ddl.Column(nil), tb.Columns...)
			want.Columns = append(want.Columns, ddl.Column{Name: "parent_id", Type: "integer"})
			for i := range want.Columns {
				switch want.Columns[i].Name {
				case "body":
					want.Columns[i] = ddl.Column{Name: "notes", From: "body", Type: "text"}
				case "small":
					want.Columns[i].Type = "integer"
					want.Columns[i].Default = "7"
				}
			}
			want.Indexes = append(append([]ddl.Index(nil), tb.Indexes...), ddl.Index{Name: "ix_title", Columns: []string{"title"}})
			want.Checks = append(append([]ddl.Check(nil), tb.Checks...), ddl.Check{Name: "ck_parent", Expr: "parent_id IS NULL OR parent_id > 0"})
			want.ForeignKeys = []ddl.ForeignKey{{Name: "fk_parent", Columns: []string{"parent_id"}, RefTable: "parents", RefColumns: []string{"id"}, OnDelete: "CASCADE"}}

			p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if err != nil {
				t.Fatal(err)
			}
			t.Log("\n" + sqlOf(p))
			if p.Empty || len(p.Steps) == 0 {
				t.Fatal("expected changes")
			}
			sql := sqlOf(p)
			for _, frag := range []string{"parent_id", "notes", "ix_title", "ck_parent", "fk_parent"} {
				if !strings.Contains(sql, frag) {
					t.Errorf("plan lacks %q", frag)
				}
			}
			out := l.must(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if out.Failed != 0 {
				t.Fatalf("failed: %+v", out)
			}
			again, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if err != nil {
				t.Fatal(err)
			}
			if !again.Empty {
				t.Fatalf("not idempotent:\n%s", sqlOf(again))
			}
			if got := l.scalar("SELECT notes FROM items WHERE title = 't2'"); got != "world" {
				t.Errorf("data after rename: %q", got)
			}
			if got := l.scalar("SELECT count(*) FROM items"); got != "2" {
				t.Errorf("rows after alter: %s", got)
			}
			// what is read back is itself a valid desired state
			back, err := l.table("items")
			if err != nil {
				t.Fatal(err)
			}
			if p2, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &back}); err != nil || !p2.Empty {
				t.Errorf("read-back table is not stable: %v\n%s", err, sqlOf(p2))
			}
		})
	}
}
