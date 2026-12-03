package mcp_test

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

func queryReq(connection, sql string) query.RunRequest {
	return query.RunRequest{Connection: connection, SQL: sql, Caller: guard.Caller{Type: guard.CallerCLI}}
}

func approvalFilter() approval.Filter { return approval.Filter{Status: approval.Pending} }

func itemCount(t *testing.T, r *rig, conn string) int64 {
	t.Helper()
	res, err := r.local.Run(context.Background(), queryReq(conn, "SELECT count(*) FROM items"))
	if err != nil {
		t.Fatal(err)
	}
	return res.Statements[0].Rows[0][0].Int
}

// TestApprovalFlow is the whole path: an agent asks, gets an id, cannot proceed,
// a person approves outside MCP, the agent runs exactly that statement once.
func TestApprovalFlow(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.policy(t, "ask", guard.PolicyWriteWithApproval)
	cs := r.session(t)
	const del = "DELETE FROM items WHERE id = 1"

	first := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": del})
	if !first.IsError || first.errCode() != string(errs.NeedsApproval) {
		t.Fatalf("first call = %s, want NEEDS_APPROVAL", first.Text)
	}
	id, _ := first.Body["approvalId"].(string)
	if id == "" || first.Body["expiresAt"] == nil {
		t.Fatalf("no approval id in %s", first.Text)
	}
	if itemCount(t, r, "ask") != 3 {
		t.Fatal("the statement ran before approval")
	}

	// asking again does not make a second request
	again := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": del})
	if again.Body["approvalId"] != id {
		t.Fatalf("a repeated request must reuse the pending approval: %v vs %v", again.Body["approvalId"], id)
	}

	// using the id before a person decided is refused
	early := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": del, "approvalId": id})
	if early.errCode() != string(errs.NeedsApproval) || itemCount(t, r, "ask") != 3 {
		t.Fatalf("use before approval = %s", early.Text)
	}

	if _, err := r.app.Approvals.Approve(ctx, id, "cli"); err != nil {
		t.Fatal(err)
	}

	// the approval is for this statement only
	other := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DELETE FROM items", "approvalId": id})
	if other.errCode() != string(errs.PermissionDenied) || itemCount(t, r, "ask") != 3 {
		t.Fatalf("another statement with the approval = %s", other.Text)
	}
	// and for this connection only
	r.policy(t, "full", guard.PolicyWriteWithApproval)
	elsewhere := call(t, cs, "run_query", map[string]any{"connection": "full", "sql": del, "approvalId": id})
	if elsewhere.errCode() != string(errs.PermissionDenied) || itemCount(t, r, "full") != 3 {
		t.Fatalf("another connection with the approval = %s", elsewhere.Text)
	}

	done := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": del, "approvalId": id})
	if done.IsError || done.Body["kind"] != "write" || done.Body["rowsAffected"] != float64(1) {
		t.Fatalf("approved call = %s", done.Text)
	}
	if itemCount(t, r, "ask") != 2 {
		t.Fatal("the approved statement did not run")
	}

	// one-time use
	replay := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": del, "approvalId": id})
	if replay.errCode() != string(errs.Conflict) || itemCount(t, r, "ask") != 2 {
		t.Fatalf("replay = %s", replay.Text)
	}

	// audit trail and history
	trail, _ := r.app.Approvals.Trail(ctx, id)
	var events []string
	for _, e := range trail {
		events = append(events, e.Event)
	}
	if want := []string{"requested", "refused", "refused", "approved", "used"}; len(events) < 4 || events[0] != "requested" || events[len(events)-1] != "used" {
		t.Fatalf("trail = %v, want it to start with requested and end with used (like %v)", events, want)
	}
	hist, _ := r.local.History(ctx, "ask", 10)
	found := false
	for _, h := range hist {
		if h.SQL == del && h.Status == "ok" && h.Caller == string(guard.CallerMCP) && h.Kind == "agent" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the approved run is not in the history as an agent run: %+v", hist)
	}
}

func TestRejectedApprovalNeverRuns(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.policy(t, "ask", guard.PolicyWriteWithApproval)
	cs := r.session(t)
	first := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DROP TABLE items"})
	id := first.Body["approvalId"].(string)
	if _, err := r.app.Approvals.Reject(ctx, id, "cli"); err != nil {
		t.Fatal(err)
	}
	e := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DROP TABLE items", "approvalId": id})
	if e.errCode() != string(errs.PermissionDenied) || itemCount(t, r, "ask") != 3 {
		t.Fatalf("rejected approval = %s", e.Text)
	}
}

func TestInventedOrBorrowedApprovalIDsDoNothing(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ask", guard.PolicyWriteWithApproval)
	cs := r.session(t)
	for _, id := range []string{"x", "00000000-0000-7000-8000-000000000001", "' OR 1=1 --"} {
		e := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DELETE FROM items", "approvalId": id})
		if !e.IsError || itemCount(t, r, "ask") != 3 {
			t.Fatalf("approvalId %q = %s", id, e.Text)
		}
	}
}

func TestExpiredApprovalIsRefused(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.policy(t, "ask", guard.PolicyWriteWithApproval)
	now := nowFunc()
	// an approval service on a clock the test controls, over the same store
	svc := newApprovals(t, r, now)
	d := r.deps
	d.Approvals = svc
	cs := r.sessionWith(t, d)

	first := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DELETE FROM items"})
	id := first.Body["approvalId"].(string)
	if _, err := svc.Approve(ctx, id, "cli"); err != nil {
		t.Fatal(err)
	}
	now.advance(approval.DefaultTTL + 1)
	e := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DELETE FROM items", "approvalId": id})
	if e.errCode() != string(errs.Conflict) || itemCount(t, r, "ask") != 3 {
		t.Fatalf("expired approval = %s", e.Text)
	}
}

// The tool surface offers no way to decide an approval, whatever the arguments.
func TestNoToolCanApprove(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ask", guard.PolicyWriteWithApproval)
	cs := r.session(t)
	first := call(t, cs, "run_query", map[string]any{"connection": "ask", "sql": "DELETE FROM items"})
	id := first.Body["approvalId"].(string)
	for _, tool := range []string{"approve", "approve_action", "approvals_approve", "reject", "list_approvals"} {
		if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: map[string]any{"id": id}}); err == nil {
			t.Errorf("tool %q exists", tool)
		}
	}
	got, _ := r.app.Approvals.Get(context.Background(), id)
	if got.Status != approval.Pending {
		t.Fatalf("approval is %s, want still pending", got.Status)
	}
}
