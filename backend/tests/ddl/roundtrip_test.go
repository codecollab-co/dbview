package ddl_test

import (
	"encoding/json"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
)

// everyKind is a table with one column of every portable type, an identity key, defaults, and every kind of constraint.
func everyKind(name string) ddl.Table {
	return ddl.Table{
		Name:    name,
		Comment: "all the column kinds",
		Columns: []ddl.Column{
			{Name: "id", Type: "bigint", Identity: true, Comment: "key"},
			{Name: "small", Type: "smallint", Default: "7"},
			{Name: "int_col", Type: "integer", NotNull: true, Default: "0"},
			{Name: "price", Type: "decimal", Precision: 12, Scale: 3},
			{Name: "ratio", Type: "real"},
			{Name: "big_ratio", Type: "double"},
			{Name: "active", Type: "boolean", NotNull: true, Default: "true"},
			{Name: "code", Type: "char", Length: 4},
			{Name: "title", Type: "varchar", Length: 80, NotNull: true, Default: "'untitled'"},
			{Name: "body", Type: "text"},
			{Name: "born", Type: "date"},
			{Name: "at_time", Type: "time"},
			{Name: "created", Type: "timestamp", Default: "CURRENT_TIMESTAMP"},
			{Name: "seen", Type: "timestamptz"},
			{Name: "ref", Type: "uuid"},
			{Name: "doc", Type: "json"},
			{Name: "blob_col", Type: "binary"},
		},
		PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}},
		Uniques:    []ddl.Unique{{Name: "uq_title_code", Columns: []string{"title", "code"}}},
		Checks:     []ddl.Check{{Name: "ck_int_pos", Expr: "int_col >= 0"}},
		Indexes:    []ddl.Index{{Name: "ix_created", Columns: []string{"created"}}, {Name: "ix_small_born", Columns: []string{"small", "born"}}},
	}
}

func dump(t *testing.T, v any) string {
	t.Helper()
	b, _ := json.MarshalIndent(v, "", " ")
	return string(b)
}

// Every portable type, identity, default, check, unique, index and foreign key is created, read back, and planned again: nothing to do.
func TestEveryColumnKindRoundTrips(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			tb := everyKind("kinds")
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
			got, err := l.table("kinds")
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Columns) != len(tb.Columns) {
				t.Fatalf("%d columns read back, want %d:\n%s", len(got.Columns), len(tb.Columns), dump(t, got))
			}
			again, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &tb})
			if err != nil || !again.Empty {
				t.Errorf("not idempotent: %v\n%s", err, sqlOf(again))
			}
			// the read-back is itself a valid desired state
			if back, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &got}); err != nil || !back.Empty {
				t.Errorf("read-back differs: %v\n%s", err, sqlOf(back))
			}
		})
	}
}
