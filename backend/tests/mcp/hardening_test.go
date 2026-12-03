package mcp_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// pgConnection saves a PostgreSQL connection of the test server (DBVIEW_TEST_PG) in the given mode.
func pgConnection(t *testing.T, r *rig, name string, mode domain.AccessMode) domain.Connection {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_PG")
	if raw == "" {
		t.Skip("DBVIEW_TEST_PG is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	pw := domain.Secret(pass)
	c, err := r.app.Connections.Save(context.Background(), conn.SaveInput{Password: &pw, Connection: domain.Connection{
		Name: name, TypeID: "postgres", Host: u.Hostname(), Port: port, User: u.User.Username(), Database: u.Path[1:],
		Mode: mode, TLS: domain.TLSDisable,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// F3: an agent with policy read on an `ask` connection used to get a writable session, so a function the guard
// cannot see into wrote rows with no approval. The session itself must refuse.
func TestAgentOnAskConnectionCannotWriteThroughAFunction(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	c := pgConnection(t, r, "pg-ask", domain.ModeAsk)
	if err := r.app.Agent.SetPolicy(ctx, c.ID, guard.PolicyRead); err != nil {
		t.Fatal(err)
	}
	suffix := time.Now().UnixNano()
	table, fn := fmt.Sprintf("hd_t_%d", suffix), fmt.Sprintf("hd_w_%d", suffix)
	t.Cleanup(func() {
		for _, s := range []string{"DROP FUNCTION IF EXISTS " + fn + "()", "DROP TABLE IF EXISTS " + table} {
			q := queryReq("pg-ask", s)
			q.Approved = true
			_, _ = r.local.Run(ctx, q)
		}
	})
	for _, s := range []string{
		"CREATE TABLE " + table + " (n int)",
		"CREATE FUNCTION " + fn + "() RETURNS int LANGUAGE sql AS 'INSERT INTO " + table + " VALUES (1) RETURNING n'",
	} {
		q := queryReq("pg-ask", s)
		q.Approved = true
		if _, err := r.local.Run(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	cs := r.session(t)
	res := call(t, cs, "run_query", map[string]any{"connection": "pg-ask", "sql": "SELECT " + fn + "()"})
	if !res.IsError || !strings.Contains(strings.ToLower(res.Text), "read-only") {
		t.Fatalf("the write through a function must fail in a read-only session: %s", res.Text)
	}
	if n := ok(t, cs, "run_query", map[string]any{"connection": "pg-ask", "sql": "SELECT count(*) FROM " + table}).Body["rows"].([]any)[0].([]any)[0]; n != float64(0) {
		t.Fatalf("the function wrote %v rows", n)
	}
}

// F4: the `database` argument is a file path for SQLite; an agent must not be able to open another file.
func TestDatabaseOverrideIsRefusedForFileBasedConnections(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ask", guard.PolicyRead)
	other := filepath.Join(r.home, "other.db")
	seed(t, other)
	cs := r.session(t)
	for tool, args := range map[string]map[string]any{
		"run_query":      {"connection": "ask", "database": other, "sql": "SELECT * FROM items"},
		"explain_query":  {"connection": "ask", "database": other, "sql": "SELECT * FROM items"},
		"list_tables":    {"connection": "ask", "database": other},
		"list_schemas":   {"connection": "ask", "database": other},
		"describe_table": {"connection": "ask", "database": other, "table": "items"},
		"get_ddl":        {"connection": "ask", "database": other, "table": "items"},
	} {
		got := call(t, cs, tool, args)
		if got.errCode() != string(errs.InvalidArgument) || strings.Contains(got.Text, other) {
			t.Errorf("%s with a foreign database file: %s", tool, got.Text)
		}
		if h, _ := got.Body["error"].(map[string]any)["hint"].(string); h == "" {
			t.Errorf("%s: the refusal needs a hint", tool)
		}
	}
	ok(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "SELECT * FROM items"}) // its own file still works
}

// F6 through MCP on a real server: an approval given for one schema does not run the same SQL in another.
func TestApprovalDoesNotMoveToAnotherSchema(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	c := pgConnection(t, r, "pg-f6", domain.ModeAsk)
	if err := r.app.Agent.SetPolicy(ctx, c.ID, guard.PolicyWriteWithApproval); err != nil {
		t.Fatal(err)
	}
	cs := r.session(t)
	sqlText := "CREATE TEMP TABLE hd_f6_tmp (n int)"
	first := call(t, cs, "run_query", map[string]any{"connection": "pg-f6", "schema": "public", "sql": sqlText})
	if first.errCode() != string(errs.NeedsApproval) {
		t.Fatalf("first call: %s", first.Text)
	}
	id := first.Body["approvalId"].(string)
	if _, err := r.app.Approvals.Approve(ctx, id, "cli"); err != nil {
		t.Fatal(err)
	}
	moved := call(t, cs, "run_query", map[string]any{"connection": "pg-f6", "schema": "pg_catalog", "sql": sqlText, "approvalId": id})
	if moved.errCode() != string(errs.PermissionDenied) {
		t.Fatalf("the approval for schema public must not run in pg_catalog: %s", moved.Text)
	}
	ok(t, cs, "run_query", map[string]any{"connection": "pg-f6", "schema": "public", "sql": sqlText, "approvalId": id})
}

// F9: error bodies carry no host:port or file path; the name of a wrong argument stays.
func TestToolErrorsDoNotLeakHostsOrPaths(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	down, err := r.app.Connections.Save(ctx, conn.SaveInput{Connection: domain.Connection{
		Name: "down", TypeID: "postgres", Host: "db.internal.example", Port: 1, User: "u", Database: "d", Mode: domain.ModeAsk, TLS: domain.TLSDisable,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.ConnectionID{down.ID, r.conns["ro"].ID} {
		if err := r.app.Agent.SetPolicy(ctx, id, guard.PolicyRead); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(r.home, "ro.db")); err != nil {
		t.Fatal(err)
	}
	cs := r.session(t)
	for _, name := range []string{"down", "ro"} {
		got := call(t, cs, "run_query", map[string]any{"connection": name, "sql": "SELECT 1"})
		if !got.IsError {
			t.Fatalf("%s: want an error, got %s", name, got.Text)
		}
		for _, leak := range []string{"db.internal.example", ":1", r.home, "ro.db"} {
			if strings.Contains(got.Text, leak) {
				t.Errorf("%s: the error body contains %q: %s", name, leak, got.Text)
			}
		}
		if _, has := got.Body["error"].(map[string]any)["detail"]; has {
			t.Errorf("%s: detail must be absent: %s", name, got.Text)
		}
	}
	bad := call(t, cs, "run_query", map[string]any{"connection": "down", "sql": "   "})
	if d, _ := bad.Body["error"].(map[string]any)["detail"].(string); d != "field: sql" {
		t.Errorf("a validation error keeps the field name: %s", bad.Text)
	}
}
