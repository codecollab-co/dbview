package app_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func TestWorkspaceRoundTripAndRestart(t *testing.T) {
	home := t.TempDir()
	a := start(t, home)
	var w api.WorkspaceState
	a.must("WorkspaceService.GetWorkspaceState", api.Empty{}, &w)
	if string(w.State) != "null" || w.Revision != 0 {
		t.Fatalf("empty workspace: %+v", w)
	}
	doc := json.RawMessage(`{"schemaVersion":1,"tabs":[{"id":"t1","kind":"console","text":"select 1;\n-- ünï ✓","cursor":9}],"active":"t1","layout":{"sidebar":280},"results":{"t1":{"top":12}}}`)
	var saved api.SaveWorkspaceResponse
	a.must("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: doc}, &saved)
	if saved.Revision != 1 {
		t.Fatalf("revision %d", saved.Revision)
	}
	base := int64(1)
	var saved2 api.SaveWorkspaceResponse
	a.must("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: doc, BaseRevision: &base}, &saved2)
	a.wantCode("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: doc, BaseRevision: &base}, errs.Conflict)
	a.wantCode("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: json.RawMessage(`[1]`)}, errs.InvalidArgument)
	a.wantCode("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: json.RawMessage(`"x"`)}, errs.InvalidArgument)
	a.must("SettingsService.Update", api.UpdateSettingsRequest{Patch: app.SettingsPatch{Theme: ptr("dark"), DefaultPageSize: ptr(50)}}, nil)
	conn := saveConn(t, a, api.ConnectionInput{Name: "kept", TypeID: "sqlite", Database: sqliteFile(t)}, "")

	a.stop() // a real quit; the second process opens the same folder
	b := start(t, home)
	var again api.WorkspaceState
	b.must("WorkspaceService.GetWorkspaceState", api.Empty{}, &again)
	if again.Revision != 2 || !jsonEqual(t, again.State, doc) || again.UpdatedAt == nil || time.Since(*again.UpdatedAt) > time.Minute {
		t.Fatalf("after restart: rev %d state %s", again.Revision, again.State)
	}
	var set app.Settings
	b.must("SettingsService.Get", api.Empty{}, &set)
	if set.Theme != "dark" || set.DefaultPageSize != 50 {
		t.Fatalf("settings after restart: %+v", set)
	}
	var got api.ConnectionView
	b.must("ConnectionService.GetConnection", api.IDRequest{ID: conn.ID}, &got)
	if got.Name != "kept" {
		t.Fatalf("connection after restart: %+v", got)
	}
	// Sessions do not survive a restart, and say so.
	var list api.ListConnectionsResponse
	b.must("ConnectionService.ListConnections", api.Empty{}, &list)
	if list.Items[0].State != "closed" {
		t.Fatalf("state %s", list.Items[0].State)
	}
}

func ptr[T any](v T) *T { return &v }

func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xb) == string(yb)
}

func TestSettings(t *testing.T) {
	a := start(t, "")
	var s app.Settings
	a.must("SettingsService.Get", api.Empty{}, &s)
	if s != app.DefaultSettings() {
		t.Fatalf("defaults: %+v", s)
	}
	a.must("SettingsService.Update", api.UpdateSettingsRequest{Patch: app.SettingsPatch{EditorFontSize: ptr(16)}}, &s)
	if s.EditorFontSize != 16 || s.Theme != "system" {
		t.Fatalf("patch: %+v", s)
	}
	for _, bad := range []app.SettingsPatch{{Theme: ptr("neon")}, {EditorFontSize: ptr(3)}, {DefaultPageSize: ptr(0)}, {DefaultPageSize: ptr(6000)}} {
		e := a.wantCode("SettingsService.Update", api.UpdateSettingsRequest{Patch: bad}, errs.InvalidArgument)
		if len(e.Detail) < 7 || e.Detail[:7] != "field: " {
			t.Fatalf("detail %q", e.Detail)
		}
	}
	a.must("SettingsService.Get", api.Empty{}, &s)
	if s.EditorFontSize != 16 {
		t.Fatal("a rejected patch changed something")
	}

	// defaultPageSize is what Execute uses when the request has none.
	a.must("SettingsService.Update", api.UpdateSettingsRequest{Patch: app.SettingsPatch{DefaultPageSize: ptr(2)}}, nil)
	_, sess := sqliteConn(t, a, "full")
	ex := a.execute(api.ExecuteRequest{SessionID: sess.SessionID, SQL: "SELECT id FROM person"})
	if ex[0].PageSize != 2 {
		t.Fatalf("page size %d", ex[0].PageSize)
	}
	a.waitDone(ex[0].ExecutionID)
}

func TestResetEndpoint(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	a.must("WorkspaceService.SaveWorkspaceState", api.SaveWorkspaceRequest{State: json.RawMessage(`{"a":1}`)}, nil)
	a.must("SettingsService.Update", api.UpdateSettingsRequest{Patch: app.SettingsPatch{Theme: ptr("light")}}, nil)
	a.runOne(t, s.SessionID, "SELECT 1")
	res, err := httpPost(a.base + "/e2e/reset")
	if err != nil || res != 200 {
		t.Fatalf("reset: %v %d", err, res)
	}
	var list api.ListConnectionsResponse
	a.must("ConnectionService.ListConnections", api.Empty{}, &list)
	var w api.WorkspaceState
	a.must("WorkspaceService.GetWorkspaceState", api.Empty{}, &w)
	var set app.Settings
	a.must("SettingsService.Get", api.Empty{}, &set)
	var h api.ListHistoryResponse
	a.must("QueryService.ListHistory", api.ListHistoryRequest{}, &h)
	if len(list.Items) != 0 || w.Revision != 0 || set != app.DefaultSettings() || len(h.Items) != 0 {
		t.Fatalf("reset left data: %v %+v %+v %v", list.Items, w, set, h.Items)
	}
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT 1"}, errs.SessionClosed)
}
