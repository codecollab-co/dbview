package mcp_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/mcp"
)

func TestListsExactlyTheDocumentedTools(t *testing.T) {
	r := newRig(t)
	cs := r.session(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range list.Tools {
		got = append(got, tool.Name)
		if tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("tool %s has no description or schema", tool.Name)
		}
		// every schema must be a closed object
		if m, _ := tool.InputSchema.(map[string]any); m["additionalProperties"] != false {
			t.Errorf("tool %s schema is not closed: %v", tool.Name, m)
		}
	}
	slices.Sort(got)
	want := slices.Clone(mcp.ToolNames)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
	for _, name := range got {
		if strings.Contains(name, "approv") || strings.Contains(name, "reject") || strings.Contains(name, "save") ||
			strings.Contains(name, "delete") || strings.Contains(name, "create") {
			t.Errorf("tool %q must not exist: agents cannot approve or change connections", name)
		}
	}
	// the only tool that may write is run_query
	for _, tool := range list.Tools {
		if tool.Annotations != nil && !tool.Annotations.ReadOnlyHint && tool.Name != "run_query" {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
	}
	// calling an approve tool anyway is an error
	if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "approve", Arguments: map[string]any{"id": "x"}}); err == nil {
		t.Fatal("calling a tool that does not exist must fail")
	}
}

func TestEveryToolOnSQLite(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	cs := r.session(t)

	caps := ok(t, cs, "describe_capabilities", nil)
	if caps.Body["contractVersion"] != float64(1) || caps.Body["limits"].(map[string]any)["maxRows"] != float64(mcp.MaxRows) {
		t.Fatalf("capabilities = %v", caps.Body)
	}
	if !strings.Contains(caps.Text, `"sqlite"`) {
		t.Fatalf("capabilities miss the sqlite type: %s", caps.Text)
	}

	list := ok(t, cs, "list_connections", nil).Body["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["name"] != "ro" || list[0].(map[string]any)["agentPolicy"] != "read" {
		t.Fatalf("only the connection with a policy may be listed: %v", list)
	}

	got := ok(t, cs, "get_connection", map[string]any{"connection": "ro"})
	for _, secretField := range []string{"host", "port", "user", "database", "secretRef", "password", "options"} {
		if _, found := got.Body[secretField]; found {
			t.Errorf("get_connection leaks %q: %s", secretField, got.Text)
		}
	}
	if got.Body["hasPassword"] != false || got.Body["mode"] != "read-only" {
		t.Errorf("get_connection = %s", got.Text)
	}
	if strings.Contains(got.Text, r.home) {
		t.Errorf("get_connection leaks a local path: %s", got.Text)
	}

	if dbs := ok(t, cs, "list_databases", map[string]any{"connection": "ro"}).Body["items"].([]any); len(dbs) == 0 {
		t.Error("list_databases returned nothing")
	}
	if sch := ok(t, cs, "list_schemas", map[string]any{"connection": "ro"}).Body["items"].([]any); len(sch) == 0 {
		t.Error("list_schemas returned nothing")
	}
	tables := ok(t, cs, "list_tables", map[string]any{"connection": "ro"})
	if !strings.Contains(tables.Text, `"items"`) || !strings.Contains(tables.Text, `"pairs"`) || tables.Body["truncated"] != false {
		t.Errorf("list_tables = %s", tables.Text)
	}

	desc := ok(t, cs, "describe_table", map[string]any{"connection": "ro", "table": "items"})
	if cols := desc.Body["columns"].([]any); len(cols) != 4 || desc.Body["primaryKey"].([]any)[0] != "id" {
		t.Errorf("describe_table = %s", desc.Text)
	}

	ddl := ok(t, cs, "get_ddl", map[string]any{"connection": "ro", "table": "pairs"})
	d := ddl.Body["ddl"].(string)
	if !strings.Contains(d, `CREATE TABLE pairs`) || !strings.Contains(d, `PRIMARY KEY (a, b)`) || ddl.Body["source"] != "server" {
		t.Errorf("get_ddl = %s", ddl.Text)
	}
	if e := call(t, cs, "get_ddl", map[string]any{"connection": "ro", "table": "pairs", "kind": "bogus"}); e.errCode() != string(errs.InvalidArgument) {
		t.Errorf("get_ddl with a bad kind = %s", e.Text)
	}
	if desc.Body["indexes"] == nil || desc.Body["foreignKeys"] == nil || desc.Body["checks"] == nil {
		t.Errorf("describe_table must carry the metadata lists: %s", desc.Text)
	}

	q := ok(t, cs, "run_query", map[string]any{"connection": "ro", "sql": "SELECT id, name, price, note FROM items ORDER BY id"})
	rows := q.Body["rows"].([]any)
	if len(rows) != 3 || q.Body["rowCount"] != float64(3) || q.Body["kind"] != "read" || q.Body["hasMore"] != false {
		t.Fatalf("run_query = %s", q.Text)
	}
	if rows[1].([]any)[2] != nil || rows[0].([]any)[1] != "apple" || rows[0].([]any)[2] != 1.5 {
		t.Errorf("cells are wrong: %v", rows)
	}

	plan := ok(t, cs, "explain_query", map[string]any{"connection": "ro", "sql": "SELECT * FROM items WHERE id = 1"})
	if len(plan.Body["rows"].([]any)) == 0 {
		t.Errorf("explain_query = %s", plan.Text)
	}
	// a plan never runs the statement, even a DELETE
	ok(t, cs, "explain_query", map[string]any{"connection": "ro", "sql": "DELETE FROM items"})
	if n := itemCount(t, r, "ro"); n != 3 {
		t.Fatalf("explain_query ran the statement: %d rows left", n)
	}
	// and ANALYZE, which would run it, cannot be asked for
	for _, sql := range []string{"EXPLAIN SELECT 1", "analyze select 1", "(analyze) select 1"} {
		if e := call(t, cs, "explain_query", map[string]any{"connection": "ro", "sql": sql}); !e.IsError {
			t.Errorf("explain_query(%q) should fail: %s", sql, e.Text)
		}
	}
}

func TestPolicyNoneHidesTheConnection(t *testing.T) {
	r := newRig(t) // every policy starts as none
	cs := r.session(t)
	if items := ok(t, cs, "list_connections", nil).Body["items"].([]any); len(items) != 0 {
		t.Fatalf("a policy of none must hide the connection: %v", items)
	}
	for tool, args := range map[string]map[string]any{
		"get_connection": {"connection": "ro"}, "list_databases": {"connection": "ro"}, "list_schemas": {"connection": "ro"},
		"list_tables": {"connection": "ro"}, "describe_table": {"connection": "ro", "table": "items"},
		"get_ddl": {"connection": "ro", "table": "items"}, "run_query": {"connection": "ro", "sql": "SELECT 1"},
		"explain_query": {"connection": "ro", "sql": "SELECT 1"},
	} {
		if e := call(t, cs, tool, args); !e.IsError || e.errCode() != string(errs.PermissionDenied) {
			t.Errorf("%s on a hidden connection = %s, want PERMISSION_DENIED", tool, e.Text)
		}
	}
}

func TestBadArgumentsAreRejected(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	cs := r.session(t)
	cases := map[string]map[string]any{
		"run_query": {"connection": "ro", "sql": "SELECT 1", "approved": true}, // no way to self-approve
	}
	for tool, args := range cases {
		if e := call(t, cs, tool, args); e.errCode() != string(errs.InvalidArgument) {
			t.Errorf("%s with unknown field = %s, want INVALID_ARGUMENT", tool, e.Text)
		}
	}
	for name, args := range map[string]map[string]any{
		"missing sql":     {"connection": "ro"},
		"limit too big":   {"connection": "ro", "sql": "SELECT 1", "limit": 1001},
		"limit negative":  {"connection": "ro", "sql": "SELECT 1", "limit": -1},
		"timeout too big": {"connection": "ro", "sql": "SELECT 1", "timeoutMs": 999999999},
		"no connection":   {"sql": "SELECT 1"},
	} {
		if e := call(t, cs, "run_query", args); e.errCode() != string(errs.InvalidArgument) {
			t.Errorf("%s = %s, want INVALID_ARGUMENT", name, e.Text)
		}
	}
	if e := call(t, cs, "describe_table", map[string]any{"connection": "ro"}); e.errCode() != string(errs.InvalidArgument) {
		t.Errorf("describe_table without table = %s", e.Text)
	}
	if e := call(t, cs, "describe_table", map[string]any{"connection": "ro", "table": "nope"}); !e.IsError {
		t.Errorf("describe_table of a missing table should fail: %s", e.Text)
	}
}

func TestGuardBlocksWritesByDefault(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	count := func(name string) float64 {
		res, err := r.local.Run(ctx, queryReq(name, "SELECT count(*) FROM items"))
		if err != nil {
			t.Fatal(err)
		}
		return float64(res.Statements[0].Rows[0][0].Int)
	}

	// policy read: even a full-access connection refuses a write, and nothing is asked.
	r.policy(t, "full", guard.PolicyRead)
	cs := r.session(t)
	for _, sql := range []string{
		"DELETE FROM items", "INSERT INTO items(name) VALUES ('x')", "DROP TABLE items", "UPDATE items SET name='z'",
		"SELECT 1; DELETE FROM items", "WITH d AS (DELETE FROM items RETURNING *) SELECT * FROM d", "PRAGMA writable_schema=1",
	} {
		e := call(t, cs, "run_query", map[string]any{"connection": "full", "sql": sql})
		if !e.IsError || (e.errCode() != string(errs.PermissionDenied) && e.errCode() != string(errs.SyntaxError)) {
			t.Errorf("%q on policy read = %s", sql, e.Text)
		}
		if _, asked := e.Body["approvalId"]; asked {
			t.Errorf("%q: a read-only policy must not create an approval request", sql)
		}
	}
	if n := count("full"); n != 3 {
		t.Fatalf("rows changed by blocked writes: count = %v", n)
	}

	// policy write-with-approval on a read-only connection: the mode still blocks.
	r.policy(t, "ro", guard.PolicyWriteWithApproval)
	e := call(t, cs, "run_query", map[string]any{"connection": "ro", "sql": "DELETE FROM items"})
	if e.errCode() != string(errs.ReadonlyBlocked) {
		t.Fatalf("write on a read-only connection = %s, want READONLY_BLOCKED", e.Text)
	}
	if pending, _ := r.app.Approvals.List(ctx, approvalFilter()); len(pending) != 0 {
		t.Fatalf("a blocked write must not leave an approval request: %v", pending)
	}
}

// SQLite applies flag pragmas while preparing, even under EXPLAIN, so explain_query must refuse them.
func TestExplainQueryRefusesPragmaAssignments(t *testing.T) {
	r := newRig(t)
	r.policy(t, "full", guard.PolicyRead)
	cs := r.session(t)
	for _, sql := range []string{"PRAGMA query_only = 0", "PRAGMA foreign_keys = 0", "PRAGMA writable_schema = 1"} {
		e := call(t, cs, "explain_query", map[string]any{"connection": "full", "sql": sql})
		if !e.IsError || e.errCode() != string(errs.PermissionDenied) {
			t.Errorf("explain_query %q = %s, want PERMISSION_DENIED", sql, e.Text)
		}
	}
	ok(t, cs, "explain_query", map[string]any{"connection": "full", "sql": "SELECT * FROM items"})
}

func TestResultLimits(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	cs := r.session(t)
	big := `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n < 1500) SELECT n, hex(zeroblob(512)) AS pad FROM c`

	// 1500 rows of 1 KB: the row cap and the byte cap both apply.
	res := ok(t, cs, "run_query", map[string]any{"connection": "ro", "sql": big})
	if res.Body["truncated"] != true || res.Body["hasMore"] != true {
		t.Fatalf("a result over the byte limit must say it was cut: truncated=%v hasMore=%v", res.Body["truncated"], res.Body["hasMore"])
	}
	if len(res.Text) > mcp.MaxResultBytes+4096 {
		t.Fatalf("answer is %d bytes, limit is %d", len(res.Text), mcp.MaxResultBytes)
	}
	if n := len(res.Body["rows"].([]any)); n == 0 || n >= 1000 || res.Body["rowCount"] != float64(n) {
		t.Fatalf("kept %d rows (rowCount %v)", n, res.Body["rowCount"])
	}

	// small rows: the row cap of 1000 applies and hasMore says so, without byte truncation.
	many := `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n < 1500) SELECT n FROM c`
	res = ok(t, cs, "run_query", map[string]any{"connection": "ro", "sql": many})
	if n := len(res.Body["rows"].([]any)); n != mcp.MaxRows || res.Body["hasMore"] != true || res.Body["truncated"] != false {
		t.Fatalf("row cap: %d rows, hasMore=%v truncated=%v", n, res.Body["hasMore"], res.Body["truncated"])
	}
	res = ok(t, cs, "run_query", map[string]any{"connection": "ro", "sql": many, "limit": 10})
	if n := len(res.Body["rows"].([]any)); n != 10 || res.Body["hasMore"] != true {
		t.Fatalf("limit 10: %d rows", n)
	}

	huge := strings.Repeat("x", mcp.MaxSQLBytes+1)
	if e := call(t, cs, "run_query", map[string]any{"connection": "ro", "sql": "SELECT '" + huge + "'"}); e.errCode() != string(errs.InvalidArgument) {
		t.Fatalf("oversized SQL = %.200s", e.Text)
	}
}

func TestRateLimit(t *testing.T) {
	r := newRig(t)
	cs := r.session(t)
	limited := 0
	for range 80 {
		if e := call(t, cs, "describe_capabilities", nil); e.IsError && e.errCode() == string(errs.SessionBusy) {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("80 calls in a burst were never limited")
	}
}

func TestConcurrentToolCalls(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	cs := r.session(t)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tool, args := "run_query", map[string]any{"connection": "ro", "sql": "SELECT * FROM items"}
			if i%2 == 1 {
				tool, args = "describe_table", map[string]any{"connection": "ro", "table": "items"}
			}
			res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
			if err != nil || res.IsError {
				// the rate limiter may refuse some calls of this burst; anything else is a failure
				if err == nil && strings.Contains(res.Content[0].(*sdk.TextContent).Text, string(errs.SessionBusy)) {
					return
				}
				t.Errorf("%s: %v %v", tool, err, res)
			}
		}()
	}
	wg.Wait()
}
