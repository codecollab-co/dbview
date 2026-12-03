package cli_test

import (
	"github.com/codecollab-co/dbview/secret"
	"reflect"

	"bytes"
	"context"
	"github.com/codecollab-co/dbview/core/ddl"
	"net/url"
	"strconv"
	"time"

	"encoding/json"
	"github.com/codecollab-co/dbview/internal/cli"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `connections groups` is the CLI way to make a group; --group then works by name or id (audit G2).
func TestConnectionsGroupsCommands(t *testing.T) {
	w, _ := groupWorld(t)
	var one struct {
		Data struct {
			ID, Name, Color string
		}
	}
	empty := w.step(t, 0, "", "connections", "groups", "list")
	if !strings.Contains(empty, "groups create") {
		t.Fatalf("empty list does not say how to create one: %s", empty)
	}
	if err := json.Unmarshal([]byte(w.step(t, 0, "", "connections", "groups", "create", "Staging", "--colour", "blue", "--json")), &one); err != nil {
		t.Fatal(err)
	}
	if one.Data.Name != "Staging" || one.Data.Color != "blue" || one.Data.ID == "" {
		t.Fatalf("created: %+v", one)
	}
	w.step(t, 1, "", "connections", "groups", "create", "staging", "--json") // CONFLICT: names are unique ignoring case
	w.step(t, 2, "", "connections", "groups", "create", "Bad", "--colour", "not a colour!", "--json")

	w.step(t, 0, "", "connections", "update", "main", "--group", one.Data.ID, "--json") // by id
	list := w.step(t, 0, "", "connections", "groups", "list", "--json")
	if !strings.Contains(list, `"connections":1`) {
		t.Fatalf("group list has no count: %s", list)
	}
	w.step(t, 0, "", "connections", "groups", "rename", "Staging", "Stage", "--json")
	if !strings.Contains(w.step(t, 0, "", "connections", "list", "--group", "stage"), "Stage") { // by name, ignoring case
		t.Fatal("list --group by the new name did not show the group")
	}
	w.step(t, 2, "", "connections", "groups", "rename", "Stage", "--json") // nothing to change
	w.step(t, 4, "", "connections", "groups", "delete", "Stage", "--json") // needs --yes
	w.step(t, 0, "", "connections", "groups", "delete", "Stage", "--yes", "--json")
	out := w.step(t, 5, "", "connections", "list", "--group", "Stage", "--json")
	if !strings.Contains(out, "groups list") {
		t.Fatalf("the error does not name a command that exists: %s", out)
	}
	w.step(t, 0, "", "connections", "list", "--json") // the connection stayed, ungrouped
}

func TestTransferExportOfAFailingSelectReportsTheServerError(t *testing.T) {
	r := newXferRig(t)
	out := filepath.Join(r.dir, "nope.csv")
	got := r.step(t, 5, "transfer", "export", "main", "--sql", "select * from nope", "--format", "csv", "--out", out, "--json")
	if !strings.Contains(got, "NOT_FOUND") {
		t.Fatalf("a missing table must stay NOT_FOUND: %s", got)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a failed export left a file")
	}
	// An empty result is not an error: the header is written and the summary says so.
	empty := r.step(t, 0, "transfer", "export", "main", "--sql", "select id, name from person where id < 0", "--out", out)
	if !strings.Contains(empty, "no rows") {
		t.Fatalf("an empty export does not say it is empty: %s", empty)
	}
	if b, _ := os.ReadFile(out); string(b) != "id,name\n" { //nolint:gosec // test path
		t.Fatalf("empty export file: %q", b)
	}
}

// pgRig is the transfer rig with one PostgreSQL connection "pg" (full mode) and a private schema that is dropped at the end.
// It skips when DBVIEW_TEST_PG is not set.
func pgRig(t *testing.T) (*xferRig, string) {
	t.Helper()
	dsn := os.Getenv("DBVIEW_TEST_PG")
	if dsn == "" {
		t.Skip("DBVIEW_TEST_PG is not set")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	r := newXferRig(t)
	var out, errb bytes.Buffer
	code := cli.Execute(context.Background(), []string{"connections", "create", "--name", "pg", "--type", "postgres", "--host", u.Hostname(), "--port", u.Port(),
		"--database", strings.TrimPrefix(u.Path, "/"), "--user", u.User.Username(), "--tls", "disable", "--mode", "full", "--password-stdin", "--json"}, cli.Env{
		In: strings.NewReader(pw), Out: &out, Err: &errb, IDs: fixedIDs{}, Now: time.Now,
		Open: func(context.Context) (*cli.Services, func() error, error) {
			return r.svc, func() error { return nil }, nil
		},
	})
	if code != 0 {
		t.Fatalf("create pg connection: %d %s %s", code, out.String(), errb.String())
	}
	schema := "w4_cli_t" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	r.must(t, "sql", "query", "pg", "--sql", "CREATE SCHEMA "+schema, "--allow-write", "--yes", "--json")
	t.Cleanup(func() {
		r.exec(t, "sql", "query", "pg", "--sql", "DROP SCHEMA "+schema+" CASCADE", "--allow-write", "--yes", "--json")
		r.exec(t, "connections", "delete", "pg", "--yes", "--json")
	})
	return r, schema
}

func TestTransferExportOfAFailingSelectOnPostgres(t *testing.T) {
	r, _ := pgRig(t)
	out := filepath.Join(r.dir, "nope.csv")
	got := r.step(t, 5, "transfer", "export", "pg", "--sql", "select * from w4_cli_nope_table", "--format", "csv", "--out", out, "--json")
	if !strings.Contains(got, "NOT_FOUND") {
		t.Fatalf("a missing table must stay NOT_FOUND: %s", got)
	}
}

// "already exists" is CONFLICT in a SQL file run, as it is for `ddl apply` (audit B4).
func TestRunFileAlreadyExistsIsConflict(t *testing.T) {
	r := newXferRig(t)
	f := r.file(t, "dup.sql", "CREATE TABLE person (id INTEGER);\n")
	got := r.step(t, 1, "transfer", "run-file", "main", f, "--allow-write", "--yes", "--on-error", "continue", "--json")
	if !strings.Contains(got, `"code":"CONFLICT"`) || strings.Contains(got, "SYNTAX_ERROR") {
		t.Fatalf("sqlite: %s", got)
	}
}

func TestRunFileAlreadyExistsIsConflictOnPostgres(t *testing.T) {
	r, schema := pgRig(t)
	f := r.file(t, "dup.sql", "CREATE TABLE "+schema+".t (id int);\nCREATE TABLE "+schema+".t (id int);\n")
	got := r.step(t, 1, "transfer", "run-file", "pg", f, "--allow-write", "--yes", "--on-error", "continue", "--json")
	if !strings.Contains(got, `"code":"CONFLICT"`) || strings.Contains(got, "SYNTAX_ERROR") {
		t.Fatalf("postgres: %s", got)
	}
}

// The DATABASE column is cut in the table and whole in the JSON, and every connection has its place in the tree (audit G7).
func TestConnectionsListCutsLongDatabaseAndNumbersPositions(t *testing.T) {
	r := newXferRig(t) // "main" and "ro" share one SQLite file
	long := filepath.Join(r.dir, strings.Repeat("deep-folder-", 6), "data.db")
	if err := os.MkdirAll(filepath.Dir(long), 0o750); err != nil {
		t.Fatal(err)
	}
	makeSQLiteFile(t, long)
	r.must(t, "connections", "create", "--name", "zlong", "--type", "sqlite", "--database", long, "--json")
	human := r.must(t, "connections", "list")
	for _, line := range strings.Split(human, "\n") {
		if strings.Contains(line, "zlong") && (strings.Contains(line, r.dir) || !strings.Contains(line, "...") || !strings.Contains(line, "/data.db")) {
			t.Fatalf("the DATABASE cell is not cut at the front: %q", line)
		}
	}
	var env struct {
		Data []struct {
			Name, Database string
			Position       int
		}
	}
	if err := json.Unmarshal([]byte(r.must(t, "connections", "list", "--json")), &env); err != nil {
		t.Fatal(err)
	}
	for i, c := range env.Data {
		if c.Position != i {
			t.Errorf("%s has position %d, want %d", c.Name, c.Position, i)
		}
		if c.Name == "zlong" && c.Database != long {
			t.Errorf("the JSON must keep the full path, got %q", c.Database)
		}
	}
	if len(env.Data) != 3 {
		t.Fatalf("%+v", env.Data)
	}
}

// --gzip names the file .gz and refuses a spreadsheet (audit G8).
func TestExportGzipNamesTheFile(t *testing.T) {
	r := newXferRig(t)
	out := filepath.Join(r.dir, "p.csv")
	got := r.step(t, 0, "transfer", "export", "main", "--table", "person", "--out", out, "--gzip", "--json")
	if !strings.Contains(got, "p.csv.gz") {
		t.Fatalf("the result does not name the .gz file: %s", got)
	}
	if _, err := os.Stat(out + ".gz"); err != nil {
		t.Fatalf("no p.csv.gz: %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a gzip file was written under the plain name")
	}
	r.step(t, 1, "transfer", "export", "main", "--table", "person", "--out", out, "--gzip", "--json") // CONFLICT: p.csv.gz exists
	r.step(t, 2, "transfer", "export", "main", "--table", "person", "--format", "xlsx", "--out", filepath.Join(r.dir, "p.xlsx"), "--gzip", "--json")
}

// The reference CLI's flag names are accepted but hidden (audit G9).
func TestHiddenReferenceFlagAliases(t *testing.T) {
	r := newXferRig(t)
	want := r.step(t, 0, "sql", "query", "main", "--sql", "select 1 as a; select 2 as b", "--result-set", "2", "--json")
	got := r.step(t, 0, "sql", "query", "--data-source-id", "main", "--sql", "select 1 as a; select 2 as b", "--result-set-id", "2", "--json")
	if got != want {
		t.Fatalf("aliases differ:\n%s\n%s", got, want)
	}
	r.step(t, 0, "meta", "tables", "--data-source-id=main", "--json")
	r.step(t, 0, "--json", "meta", "tables", "--data-source-id", "main")
	r.step(t, 2, "connections", "list", "--data-source-id", "main", "--json") // a command without a connection argument still refuses it
	for _, args := range [][]string{{"sql", "query", "--help"}, {"meta", "tables", "--help"}} {
		_, errOut, _ := r.exec(t, args...)
		if strings.Contains(errOut, "data-source-id") || strings.Contains(errOut, "result-set-id") {
			t.Errorf("%v lists a hidden alias:\n%s", args, errOut)
		}
	}
}

// `ddl plan --help` names every field a definition file accepts (audit G10). Reflection keeps the text from going stale.
func TestDDLPlanHelpListsTheSpecFields(t *testing.T) {
	w := newWorld()
	_, help, _ := runWith(t, w.svc, "", "ddl", "plan", "--help")
	var walk func(rt reflect.Type)
	seen := map[reflect.Type]bool{}
	walk = func(rt reflect.Type) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name != "" && name != "-" && !strings.Contains(help, name) {
				t.Errorf("ddl plan --help does not mention the field %q of %s", name, rt.Name())
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(ddl.Spec{}))
	for _, a := range ddl.Actions {
		if !strings.Contains(help, string(a)) {
			t.Errorf("ddl plan --help does not list the action %q", a)
		}
	}
}

// `import --create` gives the table a key when the file has a unique integer id, and a second load of the same file into
// a keyless table is refused unless --allow-duplicates is given (audit G11).
func TestImportCreateKeysAndRefusesTheSameFileAgain(t *testing.T) {
	r := newXferRig(t)
	count := func(table string) string {
		return r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from "+table, "--format", "csv", "--no-row-number")
	}
	withID := r.file(t, "with_id.csv", "id,name\n1,Ann\n2,Bob\n3,Cy\n")
	out := r.must(t, "transfer", "import", "main", withID, "--table", "keyed", "--create", "--allow-write", "--yes")
	if !strings.Contains(out, "PRIMARY KEY (\"id\")") || !strings.Contains(out, "primary key id") {
		t.Fatalf("the created table has no key from the id column:\n%s", out)
	}
	r.step(t, 1, "transfer", "import", "main", withID, "--table", "keyed", "--allow-write", "--yes", "--json") // the key refuses the second load
	if !strings.Contains(count("keyed"), "3") {
		t.Fatalf("rows doubled: %s", count("keyed"))
	}

	// ids that repeat give no key
	dup := r.file(t, "dup_id.csv", "id,name\n1,Ann\n1,Bob\n")
	out = r.must(t, "transfer", "import", "main", dup, "--table", "nokey", "--create", "--allow-write", "--yes")
	if strings.Contains(out, "PRIMARY KEY") || !strings.Contains(out, "no primary key") || !strings.Contains(out, "--key") {
		t.Fatalf("a file with repeating ids must warn and offer --key:\n%s", out)
	}
	got := r.step(t, 1, "transfer", "import", "main", dup, "--table", "nokey", "--allow-write", "--yes", "--json")
	if !strings.Contains(got, "CONFLICT") || !strings.Contains(got, "--allow-duplicates") {
		t.Fatalf("the same file into a keyless table must be refused:\n%s", got)
	}
	if !strings.Contains(count("nokey"), "2") {
		t.Fatalf("rows doubled: %s", count("nokey"))
	}
	r.must(t, "transfer", "import", "main", dup, "--table", "nokey", "--allow-duplicates", "--allow-write", "--yes")
	if !strings.Contains(count("nokey"), "4") {
		t.Fatalf("--allow-duplicates did not add the rows: %s", count("nokey"))
	}

	// --key names the key of the new table
	out = r.must(t, "transfer", "import", "main", dup, "--table", "bykey", "--create", "--key", "name", "--allow-write", "--yes")
	if !strings.Contains(out, "PRIMARY KEY (\"name\")") {
		t.Fatalf("--key was not used:\n%s", out)
	}
	r.step(t, 2, "transfer", "import", "main", dup, "--table", "badkey", "--create", "--key", "nope", "--allow-write", "--yes", "--json")
}

// A data folder whose socket path is too long is refused before a runtime is spawned (audit G13).
func TestRuntimeStartWithALongHomeFailsBeforeSpawning(t *testing.T) {
	home := filepath.Join(t.TempDir(), strings.Repeat("long-folder-", 8))
	var out, errb bytes.Buffer
	code := cli.Execute(context.Background(), []string{"runtime", "start", "--json"}, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, Home: home, Now: time.Now,
		Agent: &cli.AgentEnv{Home: home, Tokens: secret.NewMemory(), Version: "test", Executable: "/bin/false"},
	})
	if code != 2 || !strings.Contains(out.String(), "INVALID_ARGUMENT") || !strings.Contains(out.String(), "DBVIEW_HOME") {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(home, "runtime")); err == nil {
		t.Fatal("the runtime folder (and a log) was created, so a child was started")
	}
}

// `runtime stop` says it rolls back open manual transactions and needs --yes for that (audit G14).
func TestRuntimeStopWithAnOpenManualTransactionNeedsYes(t *testing.T) {
	r := dataRig(t)
	r.startTxnRuntime(t)
	if out, code := r.run(t, "", "sql", "query", "main", "--manual", "--sql", "DELETE FROM item WHERE id = 1", "--allow-write", "--yes", "--json"); code != 0 {
		t.Fatalf("manual delete: %d\n%s", code, out)
	}
	out, code := r.run(t, "", "runtime", "stop", "--json")
	if code != 4 || !strings.Contains(out, "NEEDS_APPROVAL") || !strings.Contains(out, "rolls back") || !strings.Contains(out, `"rolledBack"`) {
		t.Fatalf("stop without --yes: %d\n%s", code, out)
	}
	if out, code := r.run(t, "", "txn", "status", "main", "--json"); code != 0 || !strings.Contains(out, `"open":true`) {
		t.Fatalf("the refusal must leave the transaction open: %d\n%s", code, out)
	}
	out, code = r.run(t, "", "runtime", "stop", "--yes")
	if code != 0 || !strings.Contains(out, "Rolled back") || !strings.Contains(out, "main (1 statement(s))") {
		t.Fatalf("stop --yes: %d\n%s", code, out)
	}
	if rows, _ := r.run(t, "", "sql", "query", "main", "--sql", "SELECT COUNT(*) FROM item", "--format", "csv", "--no-row-number", "--headless"); !strings.Contains(rows, "3") {
		t.Fatalf("the delete was not rolled back: %s", rows)
	}
	// nothing open: stop needs no --yes
	r2 := dataRig(t)
	r2.startTxnRuntime(t)
	if out, code := r2.run(t, "", "runtime", "stop"); code != 0 || !strings.Contains(out, "stopped") {
		t.Fatalf("plain stop: %d\n%s", code, out)
	}
}

// The agent skill names every command group, so a new command cannot be left out of it (audit G12).
func TestSkillCoversEveryCommandGroup(t *testing.T) {
	raw, err := os.ReadFile("../../../skill/dbview/references/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	skill := string(raw)
	// groups an agent has no use for: they are not the skill's business
	skip := map[string]bool{"skill": true, "completions": true, "commands": true, "version": true, "logs": true}
	seen := map[string]bool{}
	for _, c := range commandTree(t) {
		w := strings.Fields(c.Path)
		key := w[0]
		if len(w) > 1 {
			key += " " + w[1]
		}
		if skip[w[0]] || seen[key] {
			continue
		}
		seen[key] = true
		if !strings.Contains(skill, "dbview "+w[0]) {
			t.Errorf("skill/dbview/references/commands.md does not mention %q", w[0])
		}
	}
}

// Cosmetics (audit G15): flag help without a stray argument name or a doubled default, readable column types.
func TestSQLQueryHelpAndColumnTypes(t *testing.T) {
	w := newWorld()
	_, help, _ := runWith(t, w.svc, "", "sql", "query", "--help")
	for _, line := range strings.Split(help, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--manual") && !strings.HasPrefix(strings.TrimSpace(line), "--manual   ") {
			t.Errorf("--manual shows a stray argument name: %q", line)
		}
		if strings.Count(line, "(default") > 1 {
			t.Errorf("a doubled default: %q", line)
		}
	}
	r := newXferRig(t)
	out := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n, 'x' as s from person", "--json")
	if strings.Contains(out, `"typeName":""`) || !strings.Contains(out, `"typeName":"expression"`) {
		t.Fatalf("an aggregate column has no type name: %s", out)
	}
}

func TestPostgresVoidColumnHasAName(t *testing.T) {
	r, _ := pgRig(t)
	out := r.must(t, "sql", "query", "pg", "--sql", "select pg_sleep(0) as v", "--json")
	if strings.Contains(out, "oid:") || !strings.Contains(out, `"typeName":"void"`) {
		t.Fatalf("a void column: %s", out)
	}
}
