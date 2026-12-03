package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// --table schema.table is read as a schema and a table, not as one table named "schema.table".
func TestQualifiedTableNames(t *testing.T) {
	r := newXferRig(t)
	plain := r.step(t, 0, "transfer", "export", "main", "--table", "person", "--out", filepath.Join(r.dir, "a.csv"), "--json")
	dotted := r.step(t, 0, "transfer", "export", "main", "--table", "main.person", "--out", filepath.Join(r.dir, "b.csv"), "--json")
	if want := strings.ReplaceAll(plain, "a.csv", "b.csv"); dotted != want {
		t.Fatalf("export of main.person differs from person:\n%s\n%s", dotted, want)
	}
	r.step(t, 0, "transfer", "export", "main", "--table", `"main"."person"`, "--schema", "main", "--out", filepath.Join(r.dir, "c.csv"), "--json")

	good := r.file(t, "in.csv", "id,name,score\n10,Cy,3.5\n")
	golden(t, "transfer_preview_qualified_json", r.step(t, 0, "transfer", "preview", good, "--connection", "main", "--table", "main.person", "--json"))
	r.step(t, 0, "transfer", "import", "main", good, "--table", "main.person", "--allow-write", "--yes", "--json")
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from person", "--json"); !strings.Contains(n, `"rows":[[4]]`) {
		t.Errorf("the import of main.person: %s", n)
	}

	// an explicit --schema that names another schema is a conflict, and malformed names are refused
	golden(t, "transfer_export_qualified_conflict", r.step(t, 2, "transfer", "export", "main", "--table", "main.person", "--schema", "other", "--out", filepath.Join(r.dir, "d.csv")))
	for _, bad := range []string{"a.b.c", ".person", "main.", `"main.person`} {
		r.step(t, 2, "transfer", "preview", good, "--connection", "main", "--table", bad, "--json")
	}

	// a table that does not exist: the hint must not push --create when the name may be the problem
	golden(t, "transfer_preview_missing_table_human", r.step(t, 0, "transfer", "preview", good, "--connection", "main", "--table", "main.ghost"))
}

func TestMetaTableQualifiedName(t *testing.T) {
	w := newFakeWorld(t)
	plain := w.step(t, 0, "", "meta", "table", "main", "orders", "--schema", "public", "--json")
	if dotted := w.step(t, 0, "", "meta", "table", "main", "public.orders", "--json"); dotted != plain {
		t.Fatalf("meta table public.orders differs from --schema public orders:\n%s\n%s", dotted, plain)
	}
	w.step(t, 0, "", "meta", "table", "main", `"public"."orders"`, "--schema", "public", "--json")
	w.step(t, 2, "", "meta", "table", "main", "public.orders", "--schema", "other", "--json")
}
