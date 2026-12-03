package mcp_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// TestPostgres runs the tools and the approval flow against a real PostgreSQL
// (make pg-up; set DBVIEW_TEST_PG as for tests/pg).
func TestPostgres(t *testing.T) {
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
	r := newRig(t)
	ctx := context.Background()
	c, err := r.app.Connections.Save(ctx, conn.SaveInput{Password: &pw, Connection: domain.Connection{
		Name: "pg", TypeID: "postgres", Host: u.Hostname(), Port: port, User: u.User.Username(), Database: u.Path[1:],
		Mode: domain.ModeAsk, TLS: domain.TLSDisable,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.app.Agent.SetPolicy(ctx, c.ID, guard.PolicyWriteWithApproval); err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("mcp_t_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		pr := queryReq("pg", "DROP TABLE IF EXISTS "+table)
		pr.Approved = true
		_, _ = r.local.Run(ctx, pr)
	})
	cs := r.session(t)

	q := ok(t, cs, "run_query", map[string]any{"connection": "pg", "sql": "SELECT 1 AS one, 'a'::text AS t"})
	if q.Body["rows"].([]any)[0].([]any)[0] != float64(1) {
		t.Fatalf("select = %s", q.Text)
	}
	if plan := ok(t, cs, "explain_query", map[string]any{"connection": "pg", "sql": "SELECT 1"}); len(plan.Body["rows"].([]any)) == 0 {
		t.Fatalf("explain = %s", plan.Text)
	}
	if v := ok(t, cs, "list_schemas", map[string]any{"connection": "pg"}); v.Body["items"] == nil {
		t.Fatal("no schemas")
	}

	create := "CREATE TABLE " + table + " (id int primary key, name text not null default 'x')"
	first := call(t, cs, "run_query", map[string]any{"connection": "pg", "sql": create})
	if first.errCode() != string(errs.NeedsApproval) {
		t.Fatalf("create = %s", first.Text)
	}
	id := first.Body["approvalId"].(string)
	if _, err := r.app.Approvals.Approve(ctx, id, "cli"); err != nil {
		t.Fatal(err)
	}
	ok(t, cs, "run_query", map[string]any{"connection": "pg", "sql": create, "approvalId": id})

	d := ok(t, cs, "describe_table", map[string]any{"connection": "pg", "schema": "public", "table": table})
	if len(d.Body["columns"].([]any)) != 2 || d.Body["primaryKey"].([]any)[0] != "id" || len(d.Body["indexes"].([]any)) != 1 {
		t.Fatalf("describe = %s", d.Text)
	}
	ddl := ok(t, cs, "get_ddl", map[string]any{"connection": "pg", "schema": "public", "table": table})
	if s := ddl.Body["ddl"].(string); !contains(s, `"public"."`+table+`"`) || !contains(s, "PRIMARY KEY") || ddl.Body["source"] != "catalog" {
		t.Fatalf("ddl = %s", s)
	}
	// a PG explain of a write is a plan, never an execution
	ok(t, cs, "explain_query", map[string]any{"connection": "pg", "sql": "INSERT INTO " + table + " VALUES (1, 'a')"})
	if n := ok(t, cs, "run_query", map[string]any{"connection": "pg", "sql": "SELECT count(*) FROM " + table}).Body["rows"].([]any)[0].([]any)[0]; n != float64(0) {
		t.Fatalf("explain inserted a row: %v", n)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
