package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"

	_ "modernc.org/sqlite"
)

// ddlWorld has a read-only and an ask connection to the same empty SQLite file (the real driver, so plans are real).
func ddlWorld(t *testing.T) (*cli.Services, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "d.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), app.Registry(), &testkit.SeqIDs{}, time.Now)
	for name, mode := range map[string]domain.AccessMode{"ro": domain.ModeReadOnly, "rw": domain.ModeAsk} {
		if _, err := conns.Save(t.Context(), conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "sqlite", Database: path, Mode: mode}}); err != nil {
			t.Fatal(err)
		}
	}
	return &cli.Services{Connections: conns}, path
}

// version differs between SQLite builds; the rest of a plan is stable.
var reVersion = regexp.MustCompile(`"version":\s*"[^"]*"|SQLite [0-9.]+|sqlite [0-9.]+`)

func scrub(s string) string { return reVersion.ReplaceAllString(s, "VERSION") }

const widgets = `{"name":"widgets","columns":[{"name":"id","type":"integer","identity":true},{"name":"label","type":"varchar","length":30,"notNull":true}],
"primaryKey":{"columns":["id"]},"indexes":[{"name":"ix_label","columns":["label"]}]}`

func TestDDLPlanApplyAndRefusals(t *testing.T) {
	svc, _ := ddlWorld(t)
	file := filepath.Join(t.TempDir(), "widgets.json")
	if err := os.WriteFile(file, []byte(widgets), 0o600); err != nil {
		t.Fatal(err)
	}

	out, _, code := runWith(t, svc, "", "ddl", "plan", "rw", "--file", file, "--action", "create-table")
	if code != 0 {
		t.Fatalf("plan: %d", code)
	}
	golden(t, "ddl_plan_create_human", scrub(out))
	out, _, code = runWith(t, svc, "", "ddl", "plan", "rw", "--file", file, "--action", "create-table", "--json")
	if code != 0 {
		t.Fatalf("plan json: %d", code)
	}
	golden(t, "ddl_plan_create_json", scrub(out))

	// no --yes: the plan is printed, nothing runs, exit 4
	out, errOut, code := runWith(t, svc, "", "ddl", "apply", "rw", "--file", file, "--action", "create-table")
	if code != 4 || !strings.Contains(out, "CREATE TABLE") || !strings.Contains(errOut, "NEEDS_APPROVAL") {
		t.Fatalf("apply without --yes: %d\n%s\n%s", code, out, errOut)
	}
	// read-only refuses even with --yes
	if _, errOut, code = runWith(t, svc, "", "ddl", "apply", "ro", "--file", file, "--action", "create-table", "--yes"); code != 4 || !strings.Contains(errOut, "READONLY_BLOCKED") {
		t.Fatalf("read-only: %d %s", code, errOut)
	}
	// a stale fingerprint is refused
	if _, errOut, code = runWith(t, svc, "", "ddl", "apply", "rw", "--file", file, "--action", "create-table", "--yes", "--fingerprint", "deadbeef"); code != 1 || !strings.Contains(errOut, "CONFLICT") {
		t.Fatalf("fingerprint: %d %s", code, errOut)
	}
	out, errOut, code = runWith(t, svc, "", "ddl", "apply", "rw", "--file", file, "--action", "create-table", "--yes")
	if code != 0 {
		t.Fatalf("apply: %d\n%s\n%s", code, out, errOut)
	}
	golden(t, "ddl_apply_create_human", scrub(out))

	// read it back, edit nothing, plan again: nothing to do
	out, _, code = runWith(t, svc, "", "ddl", "table", "rw", "widgets")
	if code != 0 || !strings.Contains(out, `"identity": true`) {
		t.Fatalf("table: %d %s", code, out)
	}
	back := filepath.Join(t.TempDir(), "back.json")
	if err := os.WriteFile(back, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, code = runWith(t, svc, "", "ddl", "plan", "rw", "--file", back, "--action", "alter-table")
	if code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("second plan: %d %s", code, out)
	}

	// drop is labelled destructive
	out, _, code = runWith(t, svc, "", "ddl", "plan", "rw", "--action", "drop-table", "--name", "widgets")
	if code != 0 || !strings.Contains(out, "Destructive: YES") {
		t.Fatalf("drop plan: %d %s", code, out)
	}
	golden(t, "ddl_plan_drop_human", scrub(out))
}

func TestDDLBadInput(t *testing.T) {
	svc, _ := ddlWorld(t)
	for name, args := range map[string][]string{
		"no action":      {"ddl", "plan", "rw", "--name", "x"},
		"unknown action": {"ddl", "plan", "rw", "--action", "frobnicate", "--name", "x"},
		"missing file":   {"ddl", "plan", "rw", "--file", "/nonexistent.json"},
		"unknown flag":   {"ddl", "plan", "rw", "--nope"},
	} {
		if out, errOut, code := runWith(t, svc, "", args...); code != 2 {
			t.Errorf("%s: exit %d\n%s\n%s", name, code, out, errOut)
		}
	}
	// a typo inside the file is named, not ignored
	out, errOut, code := runWith(t, svc, `{"name":"x","colunms":[]}`, "ddl", "plan", "rw", "--file", "-", "--action", "create-table")
	if code != 2 || !strings.Contains(errOut, "colunms") {
		t.Errorf("typo: %d\n%s\n%s", code, out, errOut)
	}
	// types
	if out, _, code := runWith(t, svc, "", "ddl", "types", "rw"); code != 0 || !strings.Contains(out, "timestamptz") {
		t.Errorf("types: %d %s", code, out)
	}
}
