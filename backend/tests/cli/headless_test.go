package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"
)

// realWorld is the CLI over the real store and the real drivers, in a temporary data folder, with an
// in-memory secret store so nothing touches the system keychain.
type realWorld struct {
	svc     *cli.Services
	secrets *secret.Memory
	scrub   *strings.Replacer
	pw      string
}

func newRealWorld(t *testing.T, scrub ...string) *realWorld {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), 7*time.Millisecond)
	secrets := secret.NewMemory()
	conns := conn.New(db.Connections(), secrets, app.Registry(), ids, clock)
	return &realWorld{
		secrets: secrets, scrub: strings.NewReplacer(scrub...),
		svc: &cli.Services{
			Connections: conns, Schema: schema.New(conns), Query: query.New(conns, db.History(), ids, clock),
			Saved: query.NewSaved(conns, db.SavedQueries(), ids, clock), Settings: settings.New(db.Settings(), clock),
		},
	}
}

var (
	serverVersion = regexp.MustCompile(`(PostgreSQL|MySQL|SQLite|MariaDB) [0-9][0-9.]*[^"\n]*`)
	versionField  = regexp.MustCompile(`"version":"[^"]*"`)
	stepMillis    = regexp.MustCompile(`"durationMs":\d+`)
)

// step runs one command and returns stdout with machine-specific text (paths, server versions) replaced.
func (w *realWorld) step(t *testing.T, wantCode int, stdin string, args ...string) string {
	t.Helper()
	stdout, stderr, code := runWith(t, w.svc, stdin, args...)
	if code != wantCode {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, stdout, stderr)
	}
	if w.pw != "" && strings.Contains(stdout+stderr, w.pw) {
		t.Fatalf("%v: the password appears in the output", args)
	}
	return versionField.ReplaceAllString(serverVersion.ReplaceAllString(w.scrub.Replace(stdout), "$1 X"), `"version":"X"`)
}

// jsonData decodes the data object of an envelope.
func jsonData(t *testing.T, out string, into any) {
	t.Helper()
	var env struct {
		OK   bool
		Data json.RawMessage
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := json.Unmarshal(env.Data, into); err != nil {
		t.Fatal(err)
	}
}

// scenario is the whole path an agent takes: create a connection, test it, list schemas, query, page,
// export. kind is "pg" or "sqlite"; admin writes the fixture through a second connection that may write.
func scenario(t *testing.T, w *realWorld, kind string, main, admin []string, adminStdin string) {
	t.Helper()
	mk := func(code int, name string, extra []string, stdin string) string {
		args := append([]string{"connections", "create", "--name", name}, extra...)
		return w.step(t, code, stdin, append(args, "--json")...)
	}
	golden(t, kind+"_create_json", mk(0, "main", main, w.pw))
	mk(0, "admin", append(admin, "--mode", "full"), adminStdin)
	golden(t, kind+"_test_json", normaliseSteps(w.step(t, 0, "", "connections", "test", "main", "--json")))

	// A fixture of 25 rows, written through the admin connection with the approval the CLI requires.
	w.step(t, 4, "", "sql", "query", "admin", "--sql", "CREATE TABLE cli_golden_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)", "--json") // no approval
	const fill = "DROP TABLE IF EXISTS cli_golden_items; CREATE TABLE cli_golden_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL); " +
		"INSERT INTO cli_golden_items SELECT n, 'item ' || n FROM (SELECT 1 AS n UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9 UNION ALL SELECT 10 UNION ALL SELECT 11 UNION ALL SELECT 12 UNION ALL SELECT 13 UNION ALL SELECT 14 UNION ALL SELECT 15 UNION ALL SELECT 16 UNION ALL SELECT 17 UNION ALL SELECT 18 UNION ALL SELECT 19 UNION ALL SELECT 20 UNION ALL SELECT 21 UNION ALL SELECT 22 UNION ALL SELECT 23 UNION ALL SELECT 24 UNION ALL SELECT 25) x"
	t.Cleanup(func() {
		runWith(t, w.svc, "", "sql", "query", "admin", "--sql", "DROP TABLE IF EXISTS cli_golden_items", "--allow-write", "--yes")
	})
	w.step(t, 0, "", "sql", "query", "admin", "--sql", fill, "--allow-write", "--yes", "--json")

	// Structure.
	var schemas []struct{ Name string }
	jsonData(t, w.step(t, 0, "", "meta", "schemas", "main", "--json"), &schemas)
	wantSchema := map[string]string{"pg": "public", "sqlite": "main"}[kind]
	found := false
	for _, s := range schemas {
		found = found || s.Name == wantSchema
	}
	if !found {
		t.Fatalf("schemas %v do not include %s", schemas, wantSchema)
	}
	golden(t, kind+"_tables_search_json", w.step(t, 0, "", "meta", "tables", "main", "--search", "cli_golden", "--json"))
	golden(t, kind+"_table_human", w.step(t, 0, "", "meta", "table", "main", "cli_golden_items"))
	golden(t, kind+"_ddl_human", w.step(t, 0, "", "meta", "ddl", "main", "cli_golden_items"))
	golden(t, kind+"_search_human", w.step(t, 0, "", "meta", "search", "main", "golden_it"))

	// Query, page and count.
	q := []string{"sql", "query", "main", "--sql", "SELECT id, name FROM cli_golden_items ORDER BY id"}
	golden(t, kind+"_query_limit_human", w.step(t, 0, "", append(q, "--limit", "3")...))
	golden(t, kind+"_page1_json", w.step(t, 0, "", append(q, "--page-no", "1", "--page-size", "10", "--json")...))
	golden(t, kind+"_page3_human", w.step(t, 0, "", append(q, "--page-no", "3", "--page-size", "10")...))
	golden(t, kind+"_page3_no_rownum", w.step(t, 0, "", append(q, "--page-no", "3", "--page-size", "10", "--no-row-number", "--format", "csv")...))
	golden(t, kind+"_count_json", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM cli_golden_items WHERE id > 5", "--json"))
	if out := w.step(t, 0, "", "sql", "explain", "main", "--sql", "SELECT * FROM cli_golden_items WHERE id = 3"); !strings.Contains(strings.ToLower(out), "cli_golden_items") {
		t.Fatalf("plan: %s", out)
	}
	golden(t, kind+"_multi_json", w.step(t, 0, "", "sql", "query", "main", "--sql", "SELECT 1 AS a; SELECT 2 AS b", "--result-set", "2", "--json"))
	golden(t, kind+"_format_human", w.step(t, 0, "", "sql", "format", "main", "--sql", "select id,name from cli_golden_items where id>1 order by id"))

	// Export: the page as CSV, and the connections as a file.
	csv := w.step(t, 0, "", append(q, "--limit", "5", "--format", "csv")...)
	if strings.Count(csv, "\n") != 6 { // header and 5 rows
		t.Fatalf("csv:\n%s", csv)
	}
	exp := filepath.Join(t.TempDir(), "connections.json")
	w.step(t, 0, "", "connections", "export", "main", "--file", exp)
	b, _ := readFile(exp)
	if w.pw != "" && strings.Contains(string(b), w.pw) {
		t.Fatal("the export has the password")
	}

	// Refusals on the read-only connection, and a missing table.
	golden(t, kind+"_readonly_json", w.step(t, 4, "", "sql", "query", "main", "--sql", "DELETE FROM cli_golden_items", "--allow-write", "--yes", "--json"))
	golden(t, kind+"_dry_run_human", w.step(t, 0, "", "sql", "query", "main", "--sql", "SELECT 1; DELETE FROM cli_golden_items", "--dry-run"))
	w.step(t, 5, "", "sql", "query", "main", "--sql", "SELECT * FROM no_such_table_here", "--json") // the driver maps "no such table" to NOT_FOUND
	w.step(t, 5, "", "meta", "table", "main", "no_such_table_here", "--json")
	var count struct{ Count int }
	jsonData(t, w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM cli_golden_items", "--json"), &count)
	if count.Count != 25 {
		t.Fatalf("the read-only connection must not have deleted anything: %d rows", count.Count)
	}

	// The history has what ran, newest first, in UTC.
	var hist []struct{ Status, SQL, Caller string }
	jsonData(t, w.step(t, 0, "", "history", "list", "--connection", "main", "--limit", "100", "--json"), &hist)
	if len(hist) < 10 || hist[0].Caller != "cli" {
		t.Fatalf("history: %+v", hist)
	}
	if h := w.step(t, 0, "", "history", "list", "--connection", "main", "--limit", "1"); !regexp.MustCompile(`2026-12-02 10:\d\d:\d\d`).MatchString(h) {
		t.Fatalf("history times are UTC: %s", h)
	}

	// Settings and saved queries on the real store.
	w.step(t, 0, "", "settings", "set", "query.limit", "2", "--json")
	if out := w.step(t, 0, "", append(q, "--format", "csv")...); strings.Count(out, "\n") != 3 {

		t.Fatalf("setting not applied:\n%s", out)
	}
	w.step(t, 0, "", "queries", "save", "--name", "first", "--sql", "SELECT 1", "--connection", "main")
	w.step(t, 0, "", "queries", "delete", "first", "--yes")

	// Clean up the connections.
	w.step(t, 0, "", "connections", "delete", "main", "--yes")
	if w.secrets.Len() != 1 && kind == "pg" && w.pw != "" { // only admin's password remains
		t.Fatalf("secrets left: %d", w.secrets.Len())
	}
}

// normaliseSteps zeroes step timings that depend on how fast the server answered.
func normaliseSteps(s string) string { return stepMillis.ReplaceAllString(s, `"durationMs":0`) }

// makeSQLiteFile creates an empty SQLite database, because DBView never creates database files.
func makeSQLiteFile(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TABLE _init (x)"); err != nil {
		t.Fatal(err)
	}
}

func TestHeadlessScenarioSQLite(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "golden.db")
	makeSQLiteFile(t, file)
	w := newRealWorld(t, dir, "<TMP>")
	args := []string{"--type", "sqlite", "--database", file}
	scenario(t, w, "sqlite", args, args, "")
}

func TestHeadlessScenarioPostgres(t *testing.T) {
	dsn := os.Getenv("DBVIEW_TEST_PG")
	if dsn == "" {
		t.Skip("DBVIEW_TEST_PG is not set (make pg-up, then make test-pg shows the value)")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	w := newRealWorld(t)
	w.pw = pw
	args := []string{"--host", u.Hostname(), "--port", strconv.Itoa(port), "--database", strings.TrimPrefix(u.Path, "/"),
		"--user", u.User.Username(), "--tls", "disable", "--password-stdin"}
	scenario(t, w, "pg", args, args, pw)
}

func TestHeadlessOutputIsUTCInAnyTimezone(t *testing.T) {
	// Run the whole file with TZ=Asia/Tokyo too (`TZ=Asia/Tokyo go test`): the history and result times are UTC either way.
	w := newRealWorld(t, t.TempDir(), "<TMP>")
	file := filepath.Join(t.TempDir(), "tz.db")
	makeSQLiteFile(t, file)
	w.step(t, 0, "", "connections", "create", "--name", "tz", "--type", "sqlite", "--database", file, "--mode", "full")
	out := w.step(t, 0, "", "sql", "query", "tz", "--sql", "SELECT datetime(0, 'unixepoch') AS epoch", "--format", "csv")
	if !strings.Contains(out, "1970-01-01 00:00:00") {
		t.Fatalf("%s", out)
	}
	if h := w.step(t, 0, "", "history", "list"); !strings.Contains(h, "2026-12-02 10:00:") {
		t.Fatalf("%s", h)
	}
}
