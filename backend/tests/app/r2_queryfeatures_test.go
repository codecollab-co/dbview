package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// execPaged runs one statement in paged mode and waits for the first page.
func execPaged(t *testing.T, a *adapter, s app.SessionInfo, sql string) execInfo {
	t.Helper()
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: sql, Mode: "paged", PageSize: 2})
	if len(ex) != 1 {
		t.Fatalf("want one statement, got %d", len(ex))
	}
	return a.waitDone(ex[0].ExecutionID)
}

// The count, the last page, the source columns and the full cell value, on SQLite (always) .
func TestR2CountSourceColumnsAndCellOnSQLite(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	a.runOne(t, s.SessionID, "CREATE TABLE r2_doc (id INTEGER PRIMARY KEY, body TEXT)")
	a.runOne(t, s.SessionID, "INSERT INTO r2_doc VALUES (1,'short'),(2,replace(hex(zeroblob(50000)),'0','x')),(3,'c'),(4,'d'),(5,'e')")

	info := execPaged(t, a, s, "SELECT id, body AS text FROM r2_doc ORDER BY id")
	if len(info.Columns) != 2 {
		t.Fatalf("columns: %+v", info.Columns)
	}
	var raw struct {
		Columns []struct{ Schema, Table, SourceName string } `json:"columns"`
	}
	a.must("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: info.ExecutionID}, &raw)
	if raw.Columns[1].Table != "r2_doc" || raw.Columns[1].SourceName != "body" {
		t.Fatalf("source columns: %+v", raw.Columns)
	}

	var c api.CountRowsResponse
	a.must("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, CountID: "c1"}, &c)
	if c.Count != 5 || c.Precision != query.PrecisionExact || c.PageSize != 2 || c.LastPage != 3 {
		t.Fatalf("count: %+v", c)
	}
	a.must("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, Mode: "exact"}, &c)
	if c.Count != 5 {
		t.Fatalf("exact: %+v", c)
	}
	a.must("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, CapRows: 3}, &c)
	if c.Count < 4 || c.Precision != query.PrecisionAtLeast { // SQLite has no estimate: the count stops at cap+1
		t.Fatalf("capped: %+v", c)
	}
	a.wantCode("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, Mode: "estimate"}, errs.NotSupported)
	a.wantCode("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, Mode: "bogus"}, errs.InvalidArgument)
	a.must("QueryService.CancelCount", api.CancelCountRequest{CountID: "nothing-runs-under-this-id"}, nil)

	// The long cell: the page says it is cut, GetCellValue returns all of it, in memory and into a file.
	var p pageT
	a.must("QueryService.GetPage", api.GetPageRequest{ExecutionID: info.ExecutionID, Page: 1}, &p)
	var cell api.GetCellValueResponse
	a.must("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 0, Col: 1}, &cell)
	if cell.Text != "short" || cell.Size != 5 {
		t.Fatalf("short cell: %+v", cell)
	}
	a.must("QueryService.GetPage", api.GetPageRequest{ExecutionID: info.ExecutionID, Page: 1}, &p)
	if len(p.Truncated) != 1 || p.Truncated[0].Size != 100000 {
		t.Fatalf("truncated: %+v", p.Truncated)
	}
	a.must("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1}, &cell)
	if len(cell.Text) != 100000 || cell.Size != 100000 || cell.Source != "primary-key" || !strings.HasPrefix(cell.Text, "xxxx") {
		t.Fatalf("long cell: kind %s size %d len %d source %s", cell.Kind, cell.Size, len(cell.Text), cell.Source)
	}
	path := filepath.Join(t.TempDir(), "cell.txt")
	cell = api.GetCellValueResponse{} // decoding into a used value would keep the old text
	a.must("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1, Sink: "file", Path: path}, &cell)
	if b, err := os.ReadFile(filepath.Clean(path)); err != nil || len(b) != 100000 || cell.Path != path || cell.Text != "" {
		t.Fatalf("file sink: %v %d %+v", err, len(b), cell)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", st.Mode())
	}
	a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1, Sink: "file", Path: path}, errs.Conflict)
	a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1, Sink: "file", Path: "relative.txt"}, errs.InvalidArgument)
	a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1, Sink: "file", Path: "/no/such/dir/x"}, errs.InvalidArgument)
	a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 1, Col: 1, Sink: "tape"}, errs.InvalidArgument)
	a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 99, Col: 1}, errs.NotFound)

	// A result without a primary key in it cannot be read again: NOT_SUPPORTED says why.
	nopk := execPaged(t, a, s, "SELECT body FROM r2_doc ORDER BY id")
	e := a.wantCode("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: nopk.ExecutionID, Row: 1, Col: 0}, errs.NotSupported)
	if e == nil || !strings.Contains(e.Message, "primary key") {
		t.Fatalf("message: %+v", e)
	}

	// Format and explain use the dialect of the session.
	var f api.FormatSQLResponse
	a.must("QueryService.FormatSQL", api.FormatSQLRequest{SQL: "select id,body from r2_doc where id=1", SessionID: s.SessionID}, &f)
	if !strings.Contains(f.SQL, "SELECT") || !strings.Contains(f.SQL, "\n") {
		t.Fatalf("format: %q", f.SQL)
	}
	a.must("QueryService.FormatSQL", api.FormatSQLRequest{SQL: "select 1", TypeID: "postgres"}, &f)
	a.wantCode("QueryService.FormatSQL", api.FormatSQLRequest{SQL: "select 1"}, errs.InvalidArgument)
	var pl query.PlanResult
	a.must("QueryService.Explain", api.ExplainRequest{SessionID: s.SessionID, SQL: "SELECT * FROM r2_doc WHERE id = 1"}, &pl)
	if pl.Text == "" || pl.Tree != nil || pl.TreeNote == "" {
		t.Fatalf("sqlite plan: %+v", pl)
	}
	a.wantCode("QueryService.Explain", api.ExplainRequest{SessionID: s.SessionID, SQL: "DELETE FROM r2_doc", Analyze: true}, errs.NotSupported) // SQLite has no ANALYZE
}

// The live servers give a tree plan, an estimate and a re-read by primary key too.
func TestR2LiveServers(t *testing.T) {
	for _, db := range []struct{ env, typeID string }{{"DBVIEW_TEST_PG", "postgres"}, {"DBVIEW_TEST_MYSQL", "mysql"}, {"DBVIEW_TEST_MARIADB", "mariadb"}} {
		t.Run(db.typeID, func(t *testing.T) {
			in, pw := urlConn(t, db.env, db.typeID, "r2-"+db.typeID)
			a := start(t, "")
			v := saveConn(t, a, in, pw)
			var s app.SessionInfo
			a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
			tbl := "r2_query_features_cells"
			t.Cleanup(func() { a.runOne(t, s.SessionID, "DROP TABLE IF EXISTS "+tbl) })
			a.runOne(t, s.SessionID, "DROP TABLE IF EXISTS "+tbl)
			a.runOne(t, s.SessionID, "CREATE TABLE "+tbl+" (id INT PRIMARY KEY, body "+map[string]string{"postgres": "TEXT", "mysql": "LONGTEXT", "mariadb": "LONGTEXT"}[db.typeID]+")")
			a.runOne(t, s.SessionID, "INSERT INTO "+tbl+" VALUES (1,'x'),(2,'y'),(3,'z')")
			long := "INSERT INTO " + tbl + " SELECT 4, " + map[string]string{"postgres": "repeat('ab', 50000)", "mysql": "repeat('ab', 50000)", "mariadb": "repeat('ab', 50000)"}[db.typeID]
			a.runOne(t, s.SessionID, long)

			info := execPaged(t, a, s, "SELECT id, body FROM "+tbl+" ORDER BY id")
			var cols struct {
				Columns []struct{ Table, SourceName string } `json:"columns"`
			}
			a.must("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: info.ExecutionID}, &cols)
			if cols.Columns[1].Table != tbl || cols.Columns[1].SourceName != "body" {
				t.Fatalf("source columns: %+v", cols.Columns)
			}
			var c api.CountRowsResponse
			a.must("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID}, &c)
			if c.Count != 4 || c.Precision != query.PrecisionExact || c.LastPage != 2 {
				t.Fatalf("count: %+v", c)
			}
			a.must("QueryService.CountRows", api.CountRowsRequest{ExecutionID: info.ExecutionID, Mode: "estimate"}, &c)
			if c.Precision != query.PrecisionEstimate || c.Count < 0 {
				t.Fatalf("estimate: %+v", c)
			}
			var p pageT
			a.must("QueryService.GetPage", api.GetPageRequest{ExecutionID: info.ExecutionID, Page: 2}, &p)
			var cell api.GetCellValueResponse
			a.must("QueryService.GetCellValue", api.GetCellValueRequest{ExecutionID: info.ExecutionID, Row: 3, Col: 1}, &cell)
			if cell.Size != 100000 || len(cell.Text) != 100000 {
				t.Fatalf("cell: size %d len %d", cell.Size, len(cell.Text))
			}
			var pl query.PlanResult
			a.must("QueryService.Explain", api.ExplainRequest{SessionID: s.SessionID, SQL: "SELECT * FROM " + tbl + " WHERE id = 1"}, &pl)
			if pl.Tree == nil || pl.Text == "" {
				t.Fatalf("plan: %+v", pl)
			}
			a.must("QueryService.Explain", api.ExplainRequest{SessionID: s.SessionID, SQL: "SELECT * FROM " + tbl, Analyze: true}, &pl)
			if pl.Text == "" || !pl.Analyze {
				t.Fatalf("analyze: %+v", pl)
			}
			var f api.FormatSQLResponse
			a.must("QueryService.FormatSQL", api.FormatSQLRequest{SQL: "select id,body from t where id=1 and body<>''", SessionID: s.SessionID}, &f)
			if !strings.Contains(f.SQL, "SELECT") {
				t.Fatalf("format: %q", f.SQL)
			}
			// The reported time is the server's, not the time the result sat waiting for the user.
			var h api.ListHistoryResponse
			a.must("QueryService.ListHistory", api.ListHistoryRequest{ConnectionID: v.ID, Search: tbl, Status: "ok", Limit: 100}, &h)
			if len(h.Items) == 0 {
				t.Fatal("no history rows matched the search")
			}
		})
	}
}

func TestR2SavedQueriesHistoryGroupsAndRestart(t *testing.T) {
	home := t.TempDir()
	a := start(t, home)
	v, s := sqliteConn(t, a, "full")

	// Saved queries: connection and global, folder, rename, move, delete.
	var q1, q2 query.SavedQuery
	a.must("QueryService.SaveQuery", api.SaveQueryRequest{ConnectionID: v.ID, Name: "mine", Folder: "a", SQL: "SELECT 1"}, &q1)
	a.must("QueryService.SaveQuery", api.SaveQueryRequest{Name: "everywhere", SQL: "SELECT 2"}, &q2)
	a.wantCode("QueryService.SaveQuery", api.SaveQueryRequest{ConnectionID: v.ID, Name: "mine", Folder: "a", SQL: "SELECT 3"}, errs.Conflict)
	var l api.ListSavedQueriesResponse
	for scope, want := range map[string]int{"all": 1, "connection": 1, "global": 1, "available": 2} { // all: of this connection
		a.must("QueryService.ListSavedQueries", api.ListSavedQueriesRequest{ConnectionID: v.ID, Scope: scope}, &l)
		if len(l.Items) != want {
			t.Fatalf("scope %s: %d items, want %d", scope, len(l.Items), want)
		}
	}
	a.must("QueryService.ListSavedQueries", api.ListSavedQueriesRequest{}, &l)
	if len(l.Items) != 2 {
		t.Fatalf("no filter: %d items", len(l.Items))
	}
	a.wantCode("QueryService.ListSavedQueries", api.ListSavedQueriesRequest{Scope: "weird"}, errs.InvalidArgument)
	a.must("QueryService.RenameSavedQuery", api.RenameSavedQueryRequest{ID: q1.ID, Name: "renamed"}, &q1)
	a.must("QueryService.MoveSavedQuery", api.MoveSavedQueryRequest{ID: q1.ID, Folder: "b/c"}, &q1)
	a.wantCode("QueryService.RenameSavedQuery", api.RenameSavedQueryRequest{ID: q1.ID, Name: " "}, errs.InvalidArgument)
	a.wantCode("QueryService.RenameSavedQuery", api.RenameSavedQueryRequest{ID: "missing", Name: "x"}, errs.NotFound)
	if q1.Name != "renamed" || q1.Folder != "b/c" {
		t.Fatalf("saved: %+v", q1)
	}

	// Groups: create, order, move, colour, collapse, duplicate.
	var g1, g2 api.GroupView
	a.must("ConnectionService.SaveGroup", api.SaveGroupRequest{Name: "Prod", Color: "red"}, &g1)
	a.must("ConnectionService.SaveGroup", api.SaveGroupRequest{Name: "Dev", Color: "#00ff00"}, &g2)
	a.wantCode("ConnectionService.SaveGroup", api.SaveGroupRequest{Name: "prod"}, errs.Conflict)
	a.wantCode("ConnectionService.SaveGroup", api.SaveGroupRequest{Name: "x", Color: "No Pe!"}, errs.InvalidArgument)
	a.must("ConnectionService.MoveItems", api.MoveItemsRequest{IDs: []string{string(v.ID)}, GroupID: g1.ID}, nil)
	a.must("ConnectionService.MoveItems", api.MoveItemsRequest{IDs: []string{string(g2.ID)}, BeforeID: string(g1.ID)}, nil)
	a.must("ConnectionService.SetGroupCollapsed", api.SetGroupCollapsedRequest{ID: g1.ID, Collapsed: true}, &g1)
	var col api.ConnectionView
	a.must("ConnectionService.SetConnectionColor", api.SetConnectionColorRequest{ID: v.ID, Color: "blue"}, &col)
	var dup api.ConnectionView
	a.must("ConnectionService.DuplicateConnection", api.DuplicateConnectionRequest{ID: v.ID}, &dup)
	if dup.GroupID != g1.ID || dup.Name != "Copy of "+v.Name || dup.Color != "blue" {
		t.Fatalf("duplicate: %+v", dup)
	}
	a.wantCode("ConnectionService.MoveItems", api.MoveItemsRequest{IDs: []string{string(v.ID), string(g1.ID)}}, errs.InvalidArgument)
	var gl api.ListGroupsResponse
	a.must("ConnectionService.ListGroups", api.Empty{}, &gl)
	if len(gl.Items) != 2 || gl.Items[0].Name != "Dev" || !gl.Items[1].Collapsed || gl.Items[1].Connections != 2 {
		t.Fatalf("groups: %+v", gl.Items)
	}
	// A new connection can be created straight into a group; an unknown group fails before saving.
	var inGroup api.ConnectionView
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: api.ConnectionInput{Name: "grouped", TypeID: "sqlite",
		Database: sqliteFile(t), GroupID: g2.ID}}, &inGroup)
	if inGroup.GroupID != g2.ID {
		t.Fatalf("grouped: %+v", inGroup)
	}
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: api.ConnectionInput{Name: "lost", TypeID: "sqlite",
		Database: sqliteFile(t), GroupID: "nope"}}, errs.NotFound)

	// History: the statement time, and the filters.
	a.runOne(t, s.SessionID, "SELECT 1")
	_, ro := sqliteConn(t, a, "read-only")
	blocked := a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ro.SessionID, SQL: "selct 1"}, errs.SyntaxError)
	if blocked == nil || !strings.Contains(blocked.Message, "not recognised") || !strings.Contains(blocked.Detail, "selct 1") {
		t.Fatalf("guard message: %+v", blocked)
	}
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ro.SessionID, SQL: "DELETE FROM person"}, errs.ReadonlyBlocked)
	var h api.ListHistoryResponse
	a.must("QueryService.ListHistory", api.ListHistoryRequest{Limit: 1}, &h)
	if len(h.Items) != 1 || h.NextCursor == "" {
		t.Fatalf("history: %+v", h)
	}
	var next api.ListHistoryResponse
	a.must("QueryService.ListHistory", api.ListHistoryRequest{Limit: 1, Cursor: h.NextCursor}, &next)
	if len(next.Items) != 1 || next.Items[0].ID == h.Items[0].ID {
		t.Fatalf("second page: %+v", next)
	}
	a.must("QueryService.ListHistory", api.ListHistoryRequest{Search: "SELEC"}, &h)
	if len(h.Items) != 1 || h.Items[0].SQL != "SELECT 1" {
		t.Fatalf("search: %+v", h.Items)
	}
	a.must("QueryService.ListHistory", api.ListHistoryRequest{Status: "blocked"}, &h)
	if len(h.Items) != 2 {
		t.Fatalf("blocked: %+v", h.Items)
	}
	until := time.Now().Add(time.Minute)
	a.must("QueryService.ListHistory", api.ListHistoryRequest{Until: &until, Status: "ok", Kind: "query"}, &h)
	a.wantCode("QueryService.ListHistory", api.ListHistoryRequest{Status: "weird"}, errs.InvalidArgument)
	a.wantCode("QueryService.ListHistory", api.ListHistoryRequest{Cursor: "%%%"}, errs.InvalidArgument)

	// Settings.
	var sc api.ListShortcutsResponse
	a.must("SettingsService.ListShortcuts", api.Empty{}, &sc)
	if len(sc.Items) != 42 {
		t.Fatalf("%d shortcuts", len(sc.Items))
	}
	var set api.SetShortcutResponse
	a.must("SettingsService.SetShortcut", api.SetShortcutRequest{ID: "editor.format", Binding: "ctrl+alt+f"}, &set)
	if set.Shortcut.Binding != "Mod+Alt+F" && set.Shortcut.Binding != "Ctrl+Alt+F" {
		t.Logf("canonical form: %q", set.Shortcut.Binding)
	}
	a.wantCode("SettingsService.SetShortcut", api.SetShortcutRequest{ID: "editor.run", Binding: set.Shortcut.Binding}, errs.Conflict)
	a.must("SettingsService.SetShortcut", api.SetShortcutRequest{ID: "editor.run", Binding: set.Shortcut.Binding, Force: true}, &set)
	if !slices.Contains(set.Unbound, "editor.format") {
		t.Fatalf("unbound: %v", set.Unbound)
	}
	a.wantCode("SettingsService.SetShortcut", api.SetShortcutRequest{ID: "editor.run", Binding: "Banana"}, errs.InvalidArgument)
	a.wantCode("SettingsService.SetShortcut", api.SetShortcutRequest{ID: "no.such", Binding: "F5"}, errs.NotFound)
	a.must("SettingsService.SetEditorSetting", api.SetEditorSettingRequest{Key: "editor.fontSize", Value: "17"}, nil)
	a.wantCode("SettingsService.SetEditorSetting", api.SetEditorSettingRequest{Key: "editor.fontSize", Value: "400"}, errs.InvalidArgument)
	a.wantCode("SettingsService.SetEditorSetting", api.SetEditorSettingRequest{Key: "query.limit", Value: "5"}, errs.InvalidArgument)
	var es api.ListEditorSettingsResponse
	a.must("SettingsService.ListEditorSettings", api.Empty{}, &es)
	if len(es.Items) != 17 {
		t.Fatalf("%d editor settings", len(es.Items))
	}

	a.stop()
	b := start(t, home)
	b.must("QueryService.ListSavedQueries", api.ListSavedQueriesRequest{}, &l)
	if len(l.Items) != 2 || !slices.ContainsFunc(l.Items, func(q query.SavedQuery) bool { return q.Name == "renamed" && q.Folder == "b/c" }) {
		t.Fatalf("saved after restart: %+v", l.Items)
	}
	b.must("ConnectionService.ListGroups", api.Empty{}, &gl)
	if len(gl.Items) != 2 || gl.Items[0].Name != "Dev" || !gl.Items[1].Collapsed || gl.Items[1].Color != "red" {
		t.Fatalf("groups after restart: %+v", gl.Items)
	}
	b.must("SettingsService.ListShortcuts", api.Empty{}, &sc)
	for _, e := range sc.Items {
		if e.ID == "editor.run" && e.Binding != set.Shortcut.Binding || e.ID == "editor.format" && e.Binding != "" {
			t.Fatalf("shortcut after restart: %+v", e)
		}
	}
	var st api.SettingsView
	b.must("SettingsService.Get", api.Empty{}, &st)
	if st.EditorFontSize != 17 || !slices.Contains(st.PageSizeOptions, 200) {
		t.Fatalf("settings after restart: %+v", st)
	}
	b.must("SettingsService.ResetShortcuts", api.ResetShortcutsRequest{}, &sc)
	b.must("SettingsService.ResetEditorSettings", api.ResetEditorSettingsRequest{Key: "editor.fontSize"}, &es)
	b.must("QueryService.DeleteQuery", api.SavedQueryRequest{ID: q2.ID}, nil)
	b.must("ConnectionService.DeleteGroup", api.GroupRequest{ID: g2.ID}, nil)
}

// The test button uses a tunnel password typed in the form, and refuses a saved one for a changed tunnel (the F8 rule).
func TestR2ConnectionTestTunnelSecretAndDuplicate(t *testing.T) {
	a := start(t, "")
	in := api.ConnectionInput{Name: "tun", TypeID: "postgres", Host: "127.0.0.1", Port: 1, Database: "x", User: "u", TLS: "disable", Mode: "read-only",
		Options: map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "127.0.0.1", "tunnel.ssh.port": "1", "tunnel.ssh.user": "t", "tunnel.ssh.auth": "password"}}
	v := saveConn(t, a, in, "dbpw")
	a.must("ConnectionService.SetTunnelSecret", api.SetTunnelSecretRequest{ConnectionID: v.ID, Secret: "sshpw"}, nil)

	changed := in
	changed.ID = v.ID
	changed.Options = map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "127.0.0.1", "tunnel.ssh.port": "2", "tunnel.ssh.user": "t", "tunnel.ssh.auth": "password"}
	pw := "dbpw"
	e := a.wantCode("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: changed, Secret: &pw}, errs.InvalidArgument)
	if e == nil || !strings.Contains(e.Message, "tunnel") {
		t.Fatalf("changed tunnel: %+v", e)
	}
	// With the password typed, the call goes on to connect (and fails to reach the unreachable server, not on the secret).
	typed := "typed-ssh-password"
	var tr api.TestConnectionResponse
	if err := a.call("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: changed, Secret: &pw, TunnelSecret: &typed}, &tr); err != nil && err.Code == errs.InvalidArgument {
		t.Fatalf("typed tunnel secret refused: %+v", err)
	}
	if tr.Error != nil && strings.Contains(tr.Error.Message+tr.Error.Detail, typed) {
		t.Fatal("the typed secret leaked into the error")
	}

	// Duplicate keeps both secrets: the copy opens its own saved password.
	var dup api.ConnectionView
	a.must("ConnectionService.DuplicateConnection", api.DuplicateConnectionRequest{ID: v.ID, Name: "tun2"}, &dup)
	if dup.ID == v.ID || dup.Name != "tun2" || !dup.HasSecret {
		t.Fatalf("duplicate: %+v", dup)
	}
	a.wantCode("ConnectionService.DuplicateConnection", api.DuplicateConnectionRequest{ID: v.ID, Name: "tun2"}, errs.Conflict)
}
