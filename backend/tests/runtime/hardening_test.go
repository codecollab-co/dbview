package runtime_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// F6 and F7 of the security review: what a person reads before approving must show the database and schema,
// and must never carry control or direction characters as they are.
func TestApprovalsShowTargetAndEscapeHiddenCharacters(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	hostile := "SELECT 1 -- \x1b[2A\x1b[2K approved: SELECT 1\u202e\r\nDELETE FROM items\u2066\x07"
	a, err := r.app.Approvals.Request(ctx, approval.NewRequest{
		ConnectionID: r.conn.ID, ConnectionName: "sam\x1bple", Database: "scratch", Schema: "tmp", SQL: hostile, Kind: "write", Caller: "mcp",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := func(s string) bool { return strings.ContainsAny(s, "\x1b\x07\r\u202e\u2066") }

	list, _, code := r.execute(ctx, nil, "approvals", "list")
	if code != 0 || raw(list) || !strings.Contains(list, "scratch") || !strings.Contains(list, "tmp") || !strings.Contains(list, `\x1b`) {
		t.Fatalf("list (code %d) shows raw characters or misses the target: %q", code, list)
	}
	_, prompt, code := r.execute(ctx, nil, "approvals", "approve", a.ID)
	if code != 4 || raw(prompt) {
		t.Fatalf("approve prompt (code %d) carries raw characters: %q", code, prompt)
	}
	for _, want := range []string{"database scratch", "schema tmp", `\x1b[2A`, `\u{202e}`, `\u{2066}`, `\x07`, "control or direction characters"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("approve prompt misses %q: %q", want, prompt)
		}
	}
}

// F4 for the CLI and the runtime: --database is a file path on a SQLite connection, and a script or agent with a
// shell must not be able to point the saved connection at another file. The CLI forwards the flag to these calls.
func TestCoreRefusesAnotherDatabaseFileForSQLite(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	other := filepath.Join(r.home, "other.db")
	seed(t, other)
	_, errRun := r.local.Run(ctx, query.RunRequest{Connection: "sample", SQL: "SELECT * FROM items", Database: other, Caller: guard.Caller{Type: guard.CallerCLI}})
	_, errSchemas := r.local.Schemas(ctx, "sample", other)
	_, errObjects := r.local.Objects(ctx, "sample", other, "", domain.KindTable)
	_, errTable := r.local.Table(ctx, "sample", other, "", "items")
	for name, err := range map[string]error{"run": errRun, "schemas": errSchemas, "objects": errObjects, "table": errTable} {
		if errs.CodeOf(err) != errs.InvalidArgument || errs.From(err).Hint == "" {
			t.Errorf("%s: want INVALID_ARGUMENT with a hint, got %v", name, err)
		}
	}
	if _, err := r.local.Run(ctx, query.RunRequest{Connection: "sample", SQL: "SELECT count(*) FROM items", Caller: guard.Caller{Type: guard.CallerCLI}}); err != nil {
		t.Fatalf("the saved file itself must still work: %v", err)
	}
}
