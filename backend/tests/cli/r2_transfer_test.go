package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

// xferRig is the CLI over a real app and a SQLite file, with the task engine, so imports and exports really run.
type xferRig struct {
	dir string
	app *app.App
	svc *cli.Services
}

func newXferRig(t *testing.T) *xferRig {
	t.Helper()
	dir := t.TempDir()
	a, err := app.OpenWith(context.Background(), app.Options{Home: filepath.Join(dir, "home"), Secrets: secret.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Millisecond)
	r := &xferRig{dir: dir, app: a, svc: &cli.Services{
		Connections: a.Connections, Schema: a.Schema, Query: a.Query, History: a.History, Transfer: a.Transfer, Tasks: a.Tasks, TestData: a.TestData,
		Saved: query.NewSaved(a.Connections, a.Saved, &testkit.SeqIDs{}, clock), Settings: settings.New(a.Settings, clock),
	}}
	db := filepath.Join(dir, "data.db")
	makeSQLiteFile(t, db)
	for _, mode := range []string{"full", "read-only"} {
		name := "main"
		if mode == "read-only" {
			name = "ro"
		}
		r.must(t, "connections", "create", "--name", name, "--type", "sqlite", "--database", db, "--mode", mode, "--json")
	}
	r.must(t, "sql", "query", "main", "--sql", "CREATE TABLE person (id INTEGER PRIMARY KEY, name TEXT NOT NULL, score REAL, note TEXT); INSERT INTO person VALUES (1,'Ada',1.5,'hello, \"world\"'),(2,'Bob',NULL,''),(3,'=cmd',2.25,'line1\nline2')", "--allow-write", "--yes", "--json")
	return r
}

var (
	reUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}`)
	reTime = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z`)
	reLogT = regexp.MustCompile(`\b\d{2}:\d{2}:\d{2}\b`)
	reMs   = regexp.MustCompile(`"durationMs":\s*\d+`)
)

// norm makes output reproducible: ids, times and the temp folder become fixed text.
func (r *xferRig) norm(s string) string {
	s = strings.ReplaceAll(s, r.dir, "<dir>")
	s = reUUID.ReplaceAllString(s, "<id>")
	s = reTime.ReplaceAllString(s, "<time>")
	s = reMs.ReplaceAllString(s, `"durationMs":0`)
	return reLogT.ReplaceAllString(s, "<clock>")
}

func (r *xferRig) exec(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	n := 0
	code = cli.Execute(context.Background(), args, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, OS: "x", Arch: "y", GoVer: "z",
		Now: func() time.Time { n++; return time.Date(2026, 12, 2, 10, 0, n, 0, time.UTC) },
		Open: func(context.Context) (*cli.Services, func() error, error) {
			return r.svc, func() error { return nil }, nil
		},
	})
	return out.String(), errb.String(), code
}

func (r *xferRig) must(t *testing.T, args ...string) string {
	t.Helper()
	out, errb, code := r.exec(t, args...)
	if code != 0 {
		t.Fatalf("%v: exit %d\n%s\n%s", args, code, out, errb)
	}
	return out
}

// step runs a command, checks the exit code and returns normalized stdout plus stderr.
func (r *xferRig) step(t *testing.T, want int, args ...string) string {
	t.Helper()
	out, errb, code := r.exec(t, args...)
	if code != want {
		t.Fatalf("%v: exit %d, want %d\n%s\n%s", args, code, want, out, errb)
	}
	return r.norm(out + "|stderr|" + errb)
}

func (r *xferRig) file(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTransferExportGolden(t *testing.T) {
	r := newXferRig(t)
	csv := filepath.Join(r.dir, "p.csv")
	golden(t, "transfer_export_human", r.step(t, 0, "transfer", "export", "main", "--table", "person", "--out", csv))
	if got, _ := os.ReadFile(csv); string(got) != "id,name,score,note\n1,Ada,1.5,\"hello, \"\"world\"\"\"\n2,Bob,,\"\"\n3,'=cmd,2.25,\"line1\nline2\"\n" { //nolint:gosec // test path
		t.Errorf("csv: %q", got)
	}
	golden(t, "transfer_export_json", r.step(t, 0, "transfer", "export", "main", "--sql", "select id, name from person where id < 3 order by id", "--format", "jsonl", "--out", filepath.Join(r.dir, "q.jsonl"), "--json"))
	golden(t, "transfer_export_exists", r.step(t, 1, "transfer", "export", "main", "--table", "person", "--out", csv, "--json"))
	r.step(t, 0, "transfer", "export", "main", "--table", "person", "--out", csv, "--overwrite", "--json")
	golden(t, "transfer_export_no_source", r.step(t, 2, "transfer", "export", "main", "--out", csv+"2", "--json"))
	golden(t, "transfer_export_bad_select", r.step(t, 2, "transfer", "export", "main", "--sql", "delete from person", "--out", csv+"3", "--json"))
	r.step(t, 2, "transfer", "export", "main", "--table", "person", "--json") // no --out
	r.step(t, 5, "transfer", "export", "ghost", "--table", "person", "--out", csv+"4", "--json")
	r.step(t, 2, "transfer", "export", "main", "--table", "person", "--format", "pdf", "--out", csv+"5", "--json")
}

func TestTransferImportGolden(t *testing.T) {
	r := newXferRig(t)
	good := r.file(t, "in.csv", "id,name,score\n10,Cy,3.5\n11,Di,\n")
	golden(t, "transfer_import_dry_run_human", r.step(t, 0, "transfer", "import", "main", good, "--table", "person", "--dry-run"))
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from person", "--json"); !strings.Contains(n, `"rows":[[3]]`) {
		t.Errorf("a dry run wrote rows: %s", n)
	}
	// Without both flags the write is refused (exit 4); read-only refuses too.
	golden(t, "transfer_import_needs_approval", r.step(t, 4, "transfer", "import", "main", good, "--table", "person", "--json"))
	r.step(t, 4, "transfer", "import", "main", good, "--table", "person", "--allow-write", "--json")
	golden(t, "transfer_import_read_only", r.step(t, 4, "transfer", "import", "ro", good, "--table", "person", "--allow-write", "--yes", "--json"))
	golden(t, "transfer_import_human", r.step(t, 0, "transfer", "import", "main", good, "--table", "person", "--allow-write", "--yes"))
	// A duplicate fails with the database's own code and leaves a resumable task.
	golden(t, "transfer_import_duplicate_json", r.step(t, 1, "transfer", "import", "main", good, "--table", "person", "--allow-write", "--yes", "--json"))
	golden(t, "transfer_import_skip_json", r.step(t, 0, "transfer", "import", "main", good, "--table", "person", "--policy", "skip", "--allow-write", "--yes", "--json"))
	// Create a table, map columns, set bad rows aside.
	golden(t, "transfer_import_create_human", r.step(t, 0, "transfer", "import", "main", good, "--table", "made", "--create", "--allow-write", "--yes"))
	bad := r.file(t, "bad.csv", "Id,Full name,score\n20,Ed,1\n21,,2\n22,Flo,oops\n23,Gus,4\n")
	rej := filepath.Join(r.dir, "rejects.csv")
	golden(t, "transfer_import_rejects_human", r.step(t, 0, "transfer", "import", "main", bad, "--table", "person", "--map", "Full name=name", "--on-error", "skip", "--rejects", rej, "--allow-write", "--yes"))
	if got, _ := os.ReadFile(rej); !strings.Contains(string(got), "oops") || !strings.Contains(string(got), "21,") { //nolint:gosec // test path
		t.Errorf("rejects: %q", got)
	}
	golden(t, "transfer_import_bad_map", r.step(t, 2, "transfer", "import", "main", good, "--table", "person", "--map", "nope", "--allow-write", "--yes", "--json"))
	r.step(t, 5, "transfer", "import", "main", filepath.Join(r.dir, "none.csv"), "--table", "person", "--allow-write", "--yes", "--json")
	r.step(t, 2, "transfer", "import", "main", good, "--allow-write", "--yes", "--json") // no --table
	r.step(t, 2, "transfer", "import", "main", good, "--table", "person", "--policy", "merge", "--allow-write", "--yes", "--json")
	golden(t, "transfer_preview_human", r.step(t, 0, "transfer", "preview", bad, "--connection", "main", "--table", "person", "--map", "Full name=name"))
	golden(t, "transfer_preview_json", r.step(t, 0, "transfer", "preview", good, "--rows", "1", "--json"))
}

func TestTransferRunFileGolden(t *testing.T) {
	r := newXferRig(t)
	ok := r.file(t, "ok.sql", "-- setup\nCREATE TABLE t (a INTEGER PRIMARY KEY, b TEXT);\nINSERT INTO t VALUES (1, 'x;y'), (2, 'z');\n")
	golden(t, "transfer_runfile_needs_approval", r.step(t, 4, "transfer", "run-file", "main", ok, "--json"))
	golden(t, "transfer_runfile_read_only", r.step(t, 4, "transfer", "run-file", "ro", ok, "--allow-write", "--yes", "--json"))
	golden(t, "transfer_runfile_human", r.step(t, 0, "transfer", "run-file", "main", ok, "--allow-write", "--yes"))
	broken := r.file(t, "broken.sql", "INSERT INTO t VALUES (3, 'c');\nINSERT INTO t VALUES (1, 'dup');\nINSERT INTO t VALUES (4, 'd');\nSELEC 1;\n")
	golden(t, "transfer_runfile_stop_json", r.step(t, 1, "transfer", "run-file", "main", broken, "--allow-write", "--yes", "--json"))
	golden(t, "transfer_runfile_continue_human", r.step(t, 1, "transfer", "run-file", "main", broken, "--on-error", "continue", "--allow-write", "--yes"))
	r.step(t, 2, "transfer", "run-file", "main", broken, "--on-error", "maybe", "--allow-write", "--yes", "--json")
	r.step(t, 2, "transfer", "run-file", "main", broken, "--transaction", "--on-error", "continue", "--allow-write", "--yes", "--json")
	r.step(t, 5, "transfer", "run-file", "main", filepath.Join(r.dir, "none.sql"), "--allow-write", "--yes", "--json")
}

func TestTasksCommandsGolden(t *testing.T) {
	r := newXferRig(t)
	good := r.file(t, "in.csv", "id,name\n10,Cy\n11,Di\n")
	r.step(t, 0, "transfer", "import", "main", good, "--table", "person", "--allow-write", "--yes", "--json")
	r.step(t, 1, "transfer", "import", "main", good, "--table", "person", "--allow-write", "--yes", "--json") // duplicate: failed task
	golden(t, "tasks_list_human", r.step(t, 0, "tasks", "list"))
	golden(t, "tasks_list_failed_json", r.step(t, 0, "tasks", "list", "--state", "failed", "--json"))
	golden(t, "tasks_list_filter_empty", r.step(t, 0, "tasks", "list", "--kind", "export"))
	r.step(t, 0, "tasks", "list", "--connection", "main", "--limit", "1", "--json")
	r.step(t, 2, "tasks", "list", "--state", "weird", "--json")

	var env struct {
		Data []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.must(t, "tasks", "list", "--state", "failed", "--json")), &env); err != nil || len(env.Data) != 1 {
		t.Fatalf("%v %+v", err, env)
	}
	id := env.Data[0].ID
	golden(t, "tasks_get_human", r.step(t, 0, "tasks", "get", id))
	golden(t, "tasks_log_human", r.step(t, 0, "tasks", "log", id))
	r.step(t, 0, "tasks", "log", id, "--after", "1", "--limit", "1", "--json")
	golden(t, "tasks_cancel_ended", r.step(t, 0, "tasks", "cancel", id))
	// The failing row is still there, so a resume fails the same way (exit 1) and the task stays resumable.
	golden(t, "tasks_resume_json", r.step(t, 1, "tasks", "resume", id, "--json"))
	golden(t, "tasks_bad_id", r.step(t, 2, "tasks", "get", "nope", "--json"))
	r.step(t, 5, "tasks", "get", "018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f", "--json")
	r.step(t, 5, "tasks", "resume", "018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f", "--json")
	r.step(t, 2, "tasks", "log", "nope", "--json")
	r.step(t, 2, "tasks", "cancel", "nope", "--json")
}
