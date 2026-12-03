package app_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
	"github.com/codecollab-co/dbview/store"
)

// homeDB opens the adapter's database from the test, the way the MCP server (another process) does.
func homeDB(t *testing.T, home string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(home, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func waitApproval(t *testing.T, st *stream, name, id string) event {
	t.Helper()
	return st.waitFor(10*time.Second, name+" "+id, func(e event) bool {
		if e.Name != name {
			return false
		}
		var v struct {
			ID       string `json:"id"`
			Approval struct {
				ID string `json:"id"`
			} `json:"approval"`
		}
		_ = json.Unmarshal(e.Data, &v)
		return v.ID == id || v.Approval.ID == id
	})
}

// A request made by another process shows up as approval.waiting; deciding it ends in approval.resolved.
func TestApprovalQueueSeesOtherProcesses(t *testing.T) {
	a := start(t, "")
	db := homeDB(t, a.home)
	svc := approval.New(db.Approvals(), domain.UUIDv7{}, time.Now)
	st := a.subscribe(app.EventApprovalWaiting, app.EventApprovalResolved)

	req := func(sql string) approval.Approval {
		ap, err := svc.Request(context.Background(), approval.NewRequest{ConnectionID: "c1", ConnectionName: "shop", SQL: sql, Kind: "write", Caller: "mcp"})
		if err != nil {
			t.Fatal(err)
		}
		return ap
	}
	one, two := req("DELETE FROM a"), req("DELETE FROM b")
	waitApproval(t, st, app.EventApprovalWaiting, one.ID)
	waitApproval(t, st, app.EventApprovalWaiting, two.ID)

	var list api.ListApprovalsResponse
	a.must("ApprovalService.List", api.ListApprovalsRequest{Status: approval.Pending}, &list)
	if len(list.Items) != 2 {
		t.Fatalf("pending: %+v", list.Items)
	}
	var d api.ApprovalDetail
	a.must("ApprovalService.Get", api.ApprovalIDRequest{ID: one.ID}, &d)
	if d.Approval.SQL != "DELETE FROM a" || len(d.Trail) == 0 || d.Trail[0].Event != "requested" {
		t.Fatalf("detail: %+v", d)
	}
	a.wantCode("ApprovalService.Get", api.ApprovalIDRequest{ID: "nope"}, errs.NotFound)

	var ok, no approval.Approval
	a.must("ApprovalService.Approve", api.ApprovalIDRequest{ID: one.ID}, &ok)
	a.must("ApprovalService.Reject", api.ApprovalIDRequest{ID: two.ID}, &no)
	if ok.Status != approval.Approved || ok.DecidedBy != "ui" || no.Status != approval.Rejected {
		t.Fatalf("decisions: %+v %+v", ok, no)
	}
	var res app.ApprovalResolvedEvent
	waitApproval(t, st, app.EventApprovalResolved, two.ID).into(t, &res)
	if res.Status != approval.Rejected || res.Pending != 0 {
		t.Fatalf("resolved: %+v", res)
	}
	a.wantCode("ApprovalService.Approve", api.ApprovalIDRequest{ID: two.ID}, errs.Conflict)
	// The other process sees the decision and can consume it exactly once.
	if err := svc.Consume(context.Background(), one.ID, "c1", "", "", "DELETE FROM a"); err != nil {
		t.Fatalf("consume: %v", err)
	}
}

// The AI agent asks to run a write: ai.pending and approval.waiting announce it, approving runs it once.
func TestAgentWriteNeedsApprovalFromTheUI(t *testing.T) {
	f := newFakeModel(t)
	a := start(t, "")
	p := saveProvider(t, a, f)
	v := saveConn(t, a, api.ConnectionInput{Name: "agentdb", TypeID: "sqlite", Database: sqliteFile(t), Mode: domain.ModeFull}, "")
	a.must("ConnectionService.SetAgentPolicy", api.SetAgentPolicyRequest{ConnectionID: v.ID, Policy: guard.PolicyWriteWithApproval}, nil)
	st := a.subscribe()

	ask := func(text string) (api.SendMessageResponse, app.AIPendingEvent) {
		var sent api.SendMessageResponse
		a.must("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Mode: ai.ModeAgent, Connection: string(v.ID), Text: text}, &sent)
		var pend app.AIPendingEvent
		st.waitFor(15*time.Second, "ai.pending", func(e event) bool {
			var x app.AIPendingEvent
			if e.Name != app.EventAIPending || json.Unmarshal(e.Data, &x) != nil || x.MessageID != sent.MessageID {
				return false
			}
			pend = x
			return true
		})
		return sent, pend
	}
	ended := func(m api.SendMessageResponse) event {
		return st.waitFor(15*time.Second, "end of "+m.MessageID, func(e event) bool {
			var x struct {
				MessageID string `json:"messageId"`
			}
			return (e.Name == app.EventAIDone || e.Name == app.EventAIFailed) && json.Unmarshal(e.Data, &x) == nil && x.MessageID == m.MessageID
		})
	}

	// Approve: the statement runs.
	sent, pend := ask("@@agent@@ add a person")
	if pend.SQL != "INSERT INTO person VALUES (7,'agent',1)" || pend.ConnectionID != v.ID || pend.ActionID == "" {
		t.Fatalf("pending: %+v", pend)
	}
	waitApproval(t, st, app.EventApprovalWaiting, pend.ActionID)
	var ap approval.Approval
	a.must("ApprovalService.Approve", api.ApprovalIDRequest{ID: pend.ActionID}, &ap)
	if ev := ended(sent); ev.Name != app.EventAIDone {
		t.Fatalf("after approve: %s %s", ev.Name, ev.Data)
	}
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	if rows := a.runOne(t, s.SessionID, "SELECT name FROM person WHERE id = 7"); len(rows) != 1 || rows[0][0] != "agent" {
		t.Fatalf("the approved statement did not run: %v", rows)
	}
	waitApproval(t, st, app.EventApprovalResolved, pend.ActionID)

	// Reject: the model is told, nothing runs (a second run would fail on the primary key).
	a.runOne(t, s.SessionID, "DELETE FROM person WHERE id = 7")
	sent, pend = ask("@@agent@@ add a person again")
	a.must("ApprovalService.Reject", api.ApprovalIDRequest{ID: pend.ActionID}, &ap)
	if ev := ended(sent); ev.Name != app.EventAIDone {
		t.Fatalf("after reject: %s %s", ev.Name, ev.Data)
	}
	if rows := a.runOne(t, s.SessionID, "SELECT name FROM person WHERE id = 7"); len(rows) != 0 {
		t.Fatalf("the rejected statement ran: %v", rows)
	}
}

// Reset also clears approvals, their audit trail, AI providers, presets and chats.
func TestResetClearsApprovalsAndAI(t *testing.T) {
	f := newFakeModel(t)
	a := start(t, "")
	p := saveProvider(t, a, f)
	st := a.subscribe()
	var sent api.SendMessageResponse
	a.must("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Text: "hello"}, &sent)
	st.waitFor(10*time.Second, "ai.done", func(e event) bool { return e.Name == app.EventAIDone })
	svc := approval.New(homeDB(t, a.home).Approvals(), domain.UUIDv7{}, time.Now)
	ap, err := svc.Request(context.Background(), approval.NewRequest{ConnectionID: "c1", ConnectionName: "shop", SQL: "DROP TABLE x", Caller: "mcp"})
	if err != nil {
		t.Fatal(err)
	}

	if code, err := httpPost(a.base + "/e2e/reset"); err != nil || code != 200 {
		t.Fatalf("reset: %v %d", err, code)
	}
	var apps api.ListApprovalsResponse
	var provs api.ListProvidersResponse
	var chats api.ListChatsResponse
	a.must("ApprovalService.List", api.ListApprovalsRequest{}, &apps)
	a.must("AIService.ListProviders", api.Empty{}, &provs)
	a.must("AIService.ListChats", api.ListChatsRequest{}, &chats)
	if len(apps.Items) != 0 || len(provs.Items) != 0 || len(chats.Items) != 0 {
		t.Fatalf("reset left %v %v %v", apps.Items, provs.Items, chats.Items)
	}
	if tr, _ := svc.Trail(context.Background(), ap.ID); len(tr) != 0 {
		t.Fatalf("audit trail left: %+v", tr)
	}
}

func TestAgentPolicy(t *testing.T) {
	a := start(t, "")
	v := saveConn(t, a, api.ConnectionInput{Name: "pol", TypeID: "sqlite", Database: sqliteFile(t), Mode: domain.ModeFull}, "")
	var p api.AgentPolicyResponse
	a.must("ConnectionService.GetAgentPolicy", api.AgentPolicyRequest{ConnectionID: v.ID}, &p)
	if p.Policy != guard.PolicyNone {
		t.Fatalf("default policy %q", p.Policy)
	}
	a.must("ConnectionService.SetAgentPolicy", api.SetAgentPolicyRequest{ConnectionID: v.ID, Policy: guard.PolicyWriteWithApproval}, &p)
	a.must("ConnectionService.GetAgentPolicy", api.AgentPolicyRequest{ConnectionID: v.ID}, &p)
	if p.Policy != guard.PolicyWriteWithApproval {
		t.Fatalf("policy %q", p.Policy)
	}
	// Allowing writes approves nothing.
	var apps api.ListApprovalsResponse
	a.must("ApprovalService.List", api.ListApprovalsRequest{}, &apps)
	if len(apps.Items) != 0 {
		t.Fatalf("approvals: %+v", apps.Items)
	}
	a.wantCode("ConnectionService.SetAgentPolicy", api.SetAgentPolicyRequest{ConnectionID: v.ID, Policy: "yolo"}, errs.InvalidArgument)
	a.wantCode("ConnectionService.SetAgentPolicy", api.SetAgentPolicyRequest{ConnectionID: "01935f00-0000-7000-8000-000000000000", Policy: guard.PolicyRead}, errs.NotFound)
	a.wantCode("ConnectionService.GetAgentPolicy", api.AgentPolicyRequest{ConnectionID: "01935f00-0000-7000-8000-000000000000"}, errs.NotFound)

	// Reset removes the connection and with it the policy; a new connection starts at none.
	if code, err := httpPost(a.base + "/e2e/reset"); err != nil || code != 200 {
		t.Fatalf("reset: %v %d", err, code)
	}
	a.wantCode("ConnectionService.GetAgentPolicy", api.AgentPolicyRequest{ConnectionID: v.ID}, errs.NotFound)
	v2 := saveConn(t, a, api.ConnectionInput{Name: "pol", TypeID: "sqlite", Database: sqliteFile(t), Mode: domain.ModeFull}, "")
	a.must("ConnectionService.GetAgentPolicy", api.AgentPolicyRequest{ConnectionID: v2.ID}, &p)
	if p.Policy != guard.PolicyNone {
		t.Fatalf("policy after reset %q", p.Policy)
	}
}
