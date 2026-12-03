package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/store"
)

// fakeWorld is every service the CLI uses: a fake PostgreSQL-dialect driver with scripted results and a
// real store in a temporary folder for history, saved queries and settings.
type fakeWorld struct {
	*world
}

func newFakeWorld(t *testing.T) *fakeWorld {
	t.Helper()
	w := newWorld()
	count := []domain.Column{{Position: 1, Name: "count", Kind: domain.CellInt}}
	plan := []domain.Column{{Position: 1, Name: "QUERY PLAN", Kind: domain.CellText}}
	w.drv.Objects["main/public/view"] = []domain.ObjectRef{{Schema: "public", Name: "order_totals", Kind: domain.KindView}}
	w.drv.Results = map[string]testkit.Result{
		"SELECT 1": {Columns: []domain.Column{{Position: 1, Name: "n", Kind: domain.CellInt}}, Rows: []domain.Row{{domain.Int(1)}}},
		"SELECT COUNT(*) FROM (SELECT * FROM orders\n) AS _dbview_count": {Columns: count, Rows: []domain.Row{{domain.Int(7)}}},
		"EXPLAIN SELECT * FROM orders":                                   {Columns: plan, Rows: []domain.Row{{domain.Text("Seq Scan on orders")}, {domain.Text("  Filter: (id > 1)")}}},
		"EXPLAIN (ANALYZE) SELECT * FROM orders":                         {Columns: plan, Rows: []domain.Row{{domain.Text("Seq Scan on orders (actual time=0.01)")}}},
	}
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, w.drv)
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Second)
	conns := conn.New(db.Connections(), w.secrets, reg, ids, clock).WithCloudAccess(&fakeCloud{})
	w.svc = &cli.Services{
		Connections: conns, Schema: schema.New(conns), Query: query.New(conns, db.History(), ids, clock),
		Saved: query.NewSaved(conns, db.SavedQueries(), ids, clock), Settings: settings.New(db.Settings(), clock),
	}
	w.step(t, 0, "right", strings.Fields(createArgs)...)
	return &fakeWorld{w}
}

func TestMetaDDLAndSearch(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "meta_ddl_human", w.step(t, 0, "", "meta", "ddl", "main", "orders"))
	golden(t, "meta_ddl_json", w.step(t, 0, "", "meta", "ddl", "main", "orders", "--json"))
	w.step(t, 5, "", "meta", "ddl", "main", "ghost", "--json")
	w.step(t, 5, "", "meta", "ddl", "main", "orders", "--kind", "sequence", "--json") // the fake has no such sequence
	w.step(t, 2, "", "meta", "ddl", "main", "orders", "--kind", "bogus", "--json")
	golden(t, "meta_search_human", w.step(t, 0, "", "meta", "search", "main", "ORD", "--database", "main"))
	golden(t, "meta_search_json", w.step(t, 0, "", "meta", "search", "main", "ord", "--json"))
	golden(t, "meta_search_none_human", w.step(t, 0, "", "meta", "search", "main", "zzz"))
	w.step(t, 2, "", "meta", "search", "main", "  ", "--json")
	if out := w.step(t, 0, "", "meta", "tables", "main", "--schema", "public", "--search", "ORD"); !strings.Contains(out, "public.orders") {
		t.Fatalf("tables --search: %s", out)
	}
}

func TestSQLCountExplainFormat(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "sql_count_json", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--json"))
	if out := strings.TrimSpace(w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders;")); out != "7" {
		t.Fatalf("count: %q", out)
	}
	w.step(t, 2, "", "sql", "count", "main", "--sql", "DELETE FROM orders", "--json")
	w.step(t, 2, "", "sql", "count", "main", "--sql", "SELECT 1; SELECT 2", "--json")
	golden(t, "sql_explain_human", w.step(t, 0, "", "sql", "explain", "main", "--sql", "SELECT * FROM orders"))
	golden(t, "sql_explain_json", w.step(t, 0, "", "sql", "explain", "main", "--sql", "SELECT * FROM orders", "--analyze", "--json"))
	w.step(t, 4, "", "sql", "explain", "main", "--sql", "DELETE FROM orders", "--analyze", "--json")

	before := len(w.drv.Executed())
	golden(t, "sql_format_human", w.step(t, 0, "", "sql", "format", "main", "--sql", "select a,b from t where a=1 and b='x  y' order by a"))
	golden(t, "sql_format_json", w.step(t, 0, "", "sql", "format", "--dialect", "mysql", "--sql", "select 1", "--json"))
	w.step(t, 2, "", "sql", "format", "--sql", "select 1")                               // no dialect
	w.step(t, 2, "", "sql", "format", "main", "--dialect", "mysql", "--sql", "select 1") // both
	w.step(t, 2, "", "sql", "format", "--dialect", "postgres", "--sql", "select 'oops")  // unclosed quote
	if len(w.drv.Executed()) != before {
		t.Fatalf("format must not touch the database: %v", w.drv.Executed())
	}
}

func TestResultSetSelectionAlsoFiltersJSON(t *testing.T) {
	w := newFakeWorld(t)
	w.drv.Results["SELECT 2"] = testkit.Result{Columns: []domain.Column{{Position: 1, Name: "n", Kind: domain.CellInt}}, Rows: []domain.Row{{domain.Int(2)}}}
	out := w.step(t, 0, "", "sql", "query", "main", "--sql", "SELECT 1; SELECT 2", "--result-set", "2", "--json")
	var env struct {
		Data struct{ Statements []struct{ Index int } }
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Data.Statements) != 1 || env.Data.Statements[0].Index != 2 {
		t.Fatalf("%s %v", out, err)
	}
	w.step(t, 2, "", "sql", "query", "main", "--sql", "SELECT 1", "--result-set", "3", "--json")
}

func TestSettingsCommandsAndTheirEffect(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "settings_get_all_human", w.step(t, 0, "", "settings", "get"))
	golden(t, "settings_set_json", w.step(t, 0, "", "settings", "set", "query.limit", "5", "--json"))
	if out := strings.TrimSpace(w.step(t, 0, "", "settings", "get", "query.limit")); out != "5" {
		t.Fatalf("%q", out)
	}
	// The setting is the default of --limit; a flag still wins.
	rows := make([]domain.Row, 8)
	for i := range rows {
		rows[i] = domain.Row{domain.Int(int64(i))}
	}
	w.drv.Results["SELECT * FROM t"] = testkit.Result{Columns: []domain.Column{{Position: 1, Name: "n", Kind: domain.CellInt}}, Rows: rows}
	if out := w.step(t, 0, "", "sql", "query", "main", "--sql", "SELECT * FROM t"); !strings.Contains(out, "(5 row(s) shown; more exist") {
		t.Fatalf("setting not applied: %s", out)
	}
	if out := w.step(t, 0, "", "sql", "query", "main", "--sql", "SELECT * FROM t", "--limit", "7"); !strings.Contains(out, "(7 row(s) shown") {
		t.Fatalf("flag must win: %s", out)
	}
	golden(t, "settings_unset_json", w.step(t, 0, "", "settings", "unset", "query.limit", "--json"))
	w.step(t, 2, "", "settings", "set", "query.limit", "lots", "--json")
	w.step(t, 2, "", "settings", "set", "query.nope", "1", "--json")
	w.step(t, 2, "", "settings", "get", "query.nope", "--json")
}

func TestSavedQueriesCommands(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "queries_list_empty_human", w.step(t, 0, "", "queries", "list"))
	golden(t, "queries_save_json", w.step(t, 0, "", "queries", "save", "--name", "orders count", "--sql", "SELECT count(*) FROM orders", "--connection", "main", "--folder", "reports", "--json"))
	w.step(t, 1, "", "queries", "save", "--name", "ORDERS COUNT", "--sql", "SELECT 1", "--connection", "main", "--folder", "reports", "--json") // duplicate: CONFLICT
	w.step(t, 0, "SELECT 2\n", "queries", "save", "--name", "orders count", "--file", "-", "--connection", "main", "--folder", "reports", "--overwrite")
	golden(t, "queries_list_human", w.step(t, 0, "", "queries", "list"))
	if out := strings.TrimSpace(w.step(t, 0, "", "queries", "get", "orders count")); out != "SELECT 2" {
		t.Fatalf("get prints the SQL alone: %q", out)
	}
	w.step(t, 0, "", "queries", "save", "--name", "x", "--sql", "SELECT 1", "--dry-run")
	if out := w.step(t, 0, "", "queries", "list", "--connection", "main", "--json"); strings.Count(out, `"name"`) != 1 {
		t.Fatalf("a dry run must save nothing: %s", out)
	}
	w.step(t, 2, "", "queries", "save", "--name", "bad", "--sql", " ", "--json")
	w.step(t, 5, "", "queries", "get", "ghost", "--json")
	w.step(t, 4, "", "queries", "delete", "orders count", "--json")
	w.step(t, 0, "", "queries", "delete", "orders count", "--dry-run")
	golden(t, "queries_delete_json", w.step(t, 0, "", "queries", "delete", "orders count", "--yes", "--json"))
	w.step(t, 5, "", "queries", "delete", "orders count", "--yes", "--json")
}

func TestConnectionsURLDryRunAndAdHocTest(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "conn_create_dry_run_json", w.step(t, 0, "", "connections", "create", "--name", "viaurl", "--url", "postgres://app@db.example:6543/shop?sslmode=require", "--dry-run", "--json"))
	if out := w.step(t, 0, "", "connections", "list", "--json"); strings.Contains(out, "viaurl") {
		t.Fatal("a dry run saved a connection")
	}
	w.step(t, 0, "", "connections", "create", "--name", "viaurl", "--url", "postgres://app@db.example:6543/shop?sslmode=require")
	got := w.step(t, 0, "", "connections", "get", "viaurl", "--json")
	for _, want := range []string{`"host":"db.example"`, `"port":6543`, `"database":"shop"`, `"user":"app"`, `"tls":"require"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for name, args := range map[string][]string{
		"password in url":  {"--url", "postgres://app:secret@h/db"},
		"url and host":     {"--url", "postgres://h/db", "--host", "other"},
		"bad scheme":       {"--url", "oracle://h/db"},
		"unknown option":   {"--url", "postgres://h/db?connect_timeout=5"},
		"bad tls":          {"--url", "postgres://h/db?sslmode=verify-ca"},
		"not a url":        {"--url", "just words"},
		"both passwords":   {"--host", "h", "--password-stdin", "--password", "x"},
		"password-env gap": {"--host", "h", "--password", ""},
	} {
		args = append([]string{"connections", "create", "--name", "n", "--json"}, args...)
		if out, errOut, code := runWith(t, w.svc, "pw", args...); code != 2 || strings.Contains(out+errOut, "secret") {
			t.Errorf("%s: exit %d\n%s%s", name, code, out, errOut)
		}
	}

	// Ad hoc test: the password is used once and nothing is saved.
	golden(t, "conn_test_adhoc_json", w.step(t, 0, "right", "connections", "test", "--host", "h", "--password-stdin", "--json"))
	w.step(t, 3, "wrong", "connections", "test", "--host", "h", "--password-stdin", "--json")
	w.step(t, 2, "", "connections", "test", "--json")                        // nothing to test
	w.step(t, 2, "", "connections", "test", "main", "--host", "h", "--json") // both
	if out := w.step(t, 0, "", "connections", "list", "--json"); strings.Contains(out, "unsaved") || w.secrets.Len() != 1 {
		t.Fatalf("an ad hoc test must store nothing: %d secrets\n%s", w.secrets.Len(), out)
	}

	// --password works but warns on stderr, and the password still never reaches stdout.
	stdout, stderr, code := runWith(t, w.svc, "", "connections", "create", "--name", "flagpw", "--host", "h", "--password", "hunter2", "--json")
	if code != 0 || !strings.Contains(stderr, "--password-stdin") || strings.Contains(stdout+stderr, "hunter2") {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", code, stdout, stderr)
	}
}

func TestConnectionsDryRunUpdateAndDelete(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "conn_update_dry_run_json", w.step(t, 0, "", "connections", "update", "main", "--mode", "full", "--dry-run", "--json"))
	if !strings.Contains(w.step(t, 0, "", "connections", "get", "main"), "read-only") {
		t.Fatal("a dry run changed the mode")
	}
	w.step(t, 2, "", "connections", "update", "main", "--tls", "sometimes", "--dry-run", "--json")
	golden(t, "conn_delete_dry_run_json", w.step(t, 0, "", "connections", "delete", "main", "--dry-run", "--json"))
	w.step(t, 0, "", "connections", "get", "main")
}

func TestExportImportRoundTrip(t *testing.T) {
	w := newFakeWorld(t)
	w.step(t, 0, "", "connections", "create", "--name", "writer", "--host", "w", "--mode", "ask")
	exported := w.step(t, 0, "", "connections", "export")
	if strings.Contains(exported, "right") || strings.Contains(exported, "00000000-0000") {
		t.Fatalf("an export has no password and no id:\n%s", exported)
	}
	golden(t, "conn_export_json", w.step(t, 0, "", "connections", "export", "main", "--json"))

	file := filepath.Join(t.TempDir(), "conns.json")
	w.step(t, 0, "", "connections", "export", "--file", file)
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("export file: %v %v", fi, err)
	}
	w.step(t, 2, "", "connections", "export", "--file", file, "--json") // exists
	w.step(t, 0, "", "connections", "export", "--file", file, "--force")

	other := newFakeWorld(t)
	other.step(t, 0, "", "connections", "delete", "main", "--yes")
	golden(t, "conn_import_dry_run_human", other.step(t, 0, "", "connections", "import", "--file", file, "--dry-run"))
	if out := other.step(t, 0, "", "connections", "list", "--json"); strings.Contains(out, "writer") {
		t.Fatal("a dry run imported something")
	}
	other.step(t, 4, "", "connections", "import", "--file", file, "--json") // "writer" can write: needs --yes
	golden(t, "conn_import_human", other.step(t, 0, "", "connections", "import", "--file", file, "--yes"))
	golden(t, "conn_import_again_human", other.step(t, 0, "", "connections", "import", "--file", file, "--yes", "--on-conflict", "rename"))
	if get := other.step(t, 0, "", "connections", "get", "writer", "--json"); !strings.Contains(get, `"hasPassword":false`) {
		t.Fatalf("imported connections have no password: %s", get)
	}
	other.step(t, 2, "", "connections", "import", "--json")                         // no file
	other.step(t, 2, "{not json", "connections", "import", "--file", "-", "--json") // bad file
	other.step(t, 2, "", "connections", "import", "--file", file, "--on-conflict", "merge", "--yes", "--json")
}
