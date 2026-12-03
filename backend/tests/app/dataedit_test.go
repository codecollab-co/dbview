package app_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// previewT is a Preview as it arrives: cells have no Go decoder, so the arguments stay raw.
type previewT struct {
	EditID  string `json:"editId"`
	Verdict string `json:"verdict"`
	Ready   bool   `json:"ready"`
	Rows    []struct {
		SQL     string            `json:"sql"`
		Display string            `json:"display"`
		Args    []json.RawMessage `json:"args"`
		Matches *int              `json:"matches"`
		Status  string            `json:"status"`
	} `json:"rows"`
}

func preview(t *testing.T, a *adapter, id string) previewT {
	t.Helper()
	var pv previewT
	a.must("DataEditService.Preview", api.EditIDRequest{EditID: id}, &pv)
	return pv
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestDataEditStagePreviewCommit(t *testing.T) {
	a := start(t, "")
	v, s := sqliteConn(t, a, "full")
	st := a.subscribe()

	var info dataedit.Info
	a.must("DataEditService.Open", api.OpenEditRequest{SessionID: s.SessionID, ConnectionID: v.ID, Table: "person"}, &info)
	if len(info.KeyColumns) != 1 || info.KeyColumns[0] != "id" || info.ReadOnlyReason != "" {
		t.Fatalf("open: %+v", info)
	}
	a.wantCode("DataEditService.Open", api.OpenEditRequest{}, errs.InvalidArgument)
	a.wantCode("DataEditService.Open", api.OpenEditRequest{ConnectionID: v.ID, Table: "nope"}, errs.NotFound)

	a.wantCode("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpUpdate, Key: map[string]json.RawMessage{"id": raw("1")}, Set: map[string]json.RawMessage{"nope": raw(`"x"`)}}}}, errs.InvalidArgument)
	a.must("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpUpdate, Key: map[string]json.RawMessage{"id": raw("1")}, Old: map[string]json.RawMessage{"name": raw(`"ada"`)}, Set: map[string]json.RawMessage{"name": raw(`"it's \\ ada"`), "big": nil}},
		{Op: dataedit.OpInsert, Set: map[string]json.RawMessage{"id": raw("4"), "name": raw(`"dee"`), "big": raw("9007199254740993")}},
		{Op: dataedit.OpDelete, Key: map[string]json.RawMessage{"id": raw("2")}},
	}}, &info)
	if len(info.Changes) != 3 {
		t.Fatalf("staged: %+v", info)
	}
	a.must("DataEditService.Unstage", api.UnstageRequest{EditID: info.ID, Index: 2}, &info)
	a.must("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpDelete, Key: map[string]json.RawMessage{"id": raw("2")}}}}, &info)

	pv := preview(t, a, info.ID)
	if !pv.Ready || len(pv.Rows) != 3 || pv.Rows[0].Matches == nil || *pv.Rows[0].Matches != 1 || !strings.Contains(pv.Rows[0].SQL, "UPDATE") || strings.Contains(pv.Rows[0].SQL, "ada") {
		t.Fatalf("preview: %+v", pv)
	}
	if rows := a.runOne(t, s.SessionID, "SELECT name FROM person WHERE id = 1"); rows[0][0] != "ada" {
		t.Fatal("preview must not write")
	}

	var res api.CommitResponse
	a.must("DataEditService.Commit", api.CommitRequest{EditID: info.ID}, &res)
	if !res.Result.Committed || len(res.Result.Rows) != 3 || res.Error != nil {
		t.Fatalf("commit: %+v", res)
	}
	st.waitFor(5*time.Second, "dataedit.progress", func(e event) bool { return e.Name == app.EventDataEditProgress })
	rows := a.runOne(t, s.SessionID, "SELECT id, name, big FROM person ORDER BY id")
	if len(rows) != 3 || rows[0][1] != `it's \ ada` || rows[0][2] != nil || rows[2][2] != "9007199254740993" {
		t.Fatalf("after commit: %v", rows)
	}

	// a second edit holding an old value that is no longer true is refused, and nothing is written
	a.must("DataEditService.Open", api.OpenEditRequest{ConnectionID: v.ID, Table: "person"}, &info)
	a.must("DataEditService.SetKey", api.SetKeyRequest{EditID: info.ID, Columns: []string{"id"}}, &info)
	a.wantCode("DataEditService.SetKey", api.SetKeyRequest{EditID: info.ID, Columns: []string{"name"}}, errs.NoPrimaryKey)
	a.must("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpUpdate, Key: map[string]json.RawMessage{"id": raw("1")}, Old: map[string]json.RawMessage{"name": raw(`"ada"`)}, Set: map[string]json.RawMessage{"name": raw(`"x"`)}}}}, &info)
	a.must("DataEditService.Commit", api.CommitRequest{EditID: info.ID}, &res)
	if res.Result.Committed || res.Error == nil || res.Error.Code != errs.Conflict {
		t.Fatalf("a stale edit must fail with CONFLICT: %+v", res)
	}
	a.must("DataEditService.Discard", api.EditIDRequest{EditID: info.ID}, nil)
	a.wantCode("DataEditService.Preview", api.EditIDRequest{EditID: info.ID}, errs.NotFound)
}

func TestDataEditFromAResultAndCopyAs(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT id, name AS who, big FROM person ORDER BY id"})
	a.waitDone(ex[0].ExecutionID)

	var info dataedit.Info
	a.must("DataEditService.Open", api.OpenEditRequest{ExecutionID: ex[0].ExecutionID}, &info)
	if info.Table.Ref.Name != "person" || len(info.KeyColumns) != 1 {
		t.Fatalf("open from a result: %+v", info)
	}
	a.must("DataEditService.Discard", api.EditIDRequest{EditID: info.ID}, nil)

	var cp api.CopyAsResponse
	a.must("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: dataedit.FormatInsert, Rows: []int{0, 2}}, &cp)
	if !strings.Contains(cp.Text, `INSERT INTO "main"."person" ("id", "name", "big") VALUES`) || !strings.Contains(cp.Text, "9007199254740993") || !strings.Contains(cp.Text, "'ada'") {
		t.Fatalf("insert: %s", cp.Text)
	}
	a.must("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: dataedit.FormatCSV, Rows: []int{1}, Columns: []string{"who", "big"}}, &cp)
	if cp.Text != "who,big\nbob," {
		t.Fatalf("csv: %q", cp.Text)
	}
	a.must("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: dataedit.FormatIn, Rows: []int{0, 1, 2}, Columns: []string{"id"}}, &cp)
	if !strings.Contains(cp.Text, "(1, 2, 3)") && !strings.Contains(cp.Text, "1, 2, 3") {
		t.Fatalf("in: %s", cp.Text)
	}
	a.wantCode("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: dataedit.FormatCSV, Rows: []int{99}}, errs.InvalidArgument)
	a.wantCode("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: "bogus", Rows: []int{0}}, errs.InvalidArgument)
	a.wantCode("DataEditService.CopyAs", api.CopyAsRequest{ExecutionID: ex[0].ExecutionID, Format: dataedit.FormatCSV}, errs.InvalidArgument)

	// an expression result has no source table
	ex = a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT id + 1 AS n FROM person"})
	a.waitDone(ex[0].ExecutionID)
	a.wantCode("DataEditService.Open", api.OpenEditRequest{ExecutionID: ex[0].ExecutionID}, errs.NotSupported)
}

func TestDataEditModes(t *testing.T) {
	a := start(t, "")
	ro, _ := sqliteConn(t, a, "read-only")
	var info dataedit.Info
	a.must("DataEditService.Open", api.OpenEditRequest{ConnectionID: ro.ID, Table: "person"}, &info)
	a.must("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpDelete, Key: map[string]json.RawMessage{"id": raw("1")}}}}, &info)
	pv := preview(t, a, info.ID)
	if pv.Ready || pv.Verdict != "block" {
		t.Fatalf("a read-only connection never edits: %+v", pv)
	}
	e := a.wantCode("DataEditService.Commit", api.CommitRequest{EditID: info.ID, Confirm: true}, errs.ReadonlyBlocked)
	_ = e

	ask, s := sqliteConn(t, a, "ask")
	a.must("DataEditService.Open", api.OpenEditRequest{ConnectionID: ask.ID, Table: "person"}, &info)
	a.must("DataEditService.Stage", api.StageRequest{EditID: info.ID, Changes: []dataedit.Change{
		{Op: dataedit.OpDelete, Key: map[string]json.RawMessage{"id": raw("1")}}}}, &info)
	a.wantCode("DataEditService.Commit", api.CommitRequest{EditID: info.ID}, errs.NeedsApproval)
	var res api.CommitResponse
	a.must("DataEditService.Commit", api.CommitRequest{EditID: info.ID, Confirm: true}, &res)
	if !res.Result.Committed {
		t.Fatalf("%+v", res)
	}
	if rows := a.runOne(t, s.SessionID, "SELECT COUNT(*) FROM person"); rows[0][0] != float64(2) && rows[0][0] != "2" {
		t.Fatalf("%v", rows)
	}
}

func TestTxnManualMode(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	st := a.subscribe()
	var ts txn.Status
	a.must("TxnService.Status", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	if ts.Open || ts.Manual {
		t.Fatalf("%+v", ts)
	}
	a.wantCode("TxnService.Commit", api.TxnSessionRequest{SessionID: s.SessionID}, errs.Conflict)
	a.must("TxnService.Begin", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	if !ts.Open {
		t.Fatalf("%+v", ts)
	}
	a.runOne(t, s.SessionID, "DELETE FROM person WHERE id = 1")
	a.must("TxnService.Status", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	if ts.Statements != 1 {
		t.Fatalf("the console's statements are counted: %+v", ts)
	}
	a.must("TxnService.Savepoint", api.TxnNameRequest{SessionID: s.SessionID, Name: "sp"}, &ts)
	a.runOne(t, s.SessionID, "DELETE FROM person WHERE id = 2")
	a.must("TxnService.RollbackTo", api.TxnNameRequest{SessionID: s.SessionID, Name: "sp"}, &ts)
	a.must("TxnService.Release", api.TxnNameRequest{SessionID: s.SessionID, Name: "sp"}, &ts)
	a.wantCode("TxnService.Savepoint", api.TxnNameRequest{SessionID: s.SessionID, Name: "bad name"}, errs.InvalidArgument)
	a.must("TxnService.Rollback", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	if ts.Open {
		t.Fatalf("%+v", ts)
	}
	if rows := a.runOne(t, s.SessionID, "SELECT COUNT(*) FROM person"); rows[0][0] != float64(3) && rows[0][0] != "3" {
		t.Fatalf("rollback restores the rows: %v", rows)
	}

	// manual mode: commit needs a deliberate call, and leaving it with work open is refused
	a.must("TxnService.SetManual", api.SetManualRequest{SessionID: s.SessionID, Manual: true}, &ts)
	if !ts.Manual || !ts.Open {
		t.Fatalf("%+v", ts)
	}
	a.runOne(t, s.SessionID, "DELETE FROM person WHERE id = 3")
	a.wantCode("TxnService.SetManual", api.SetManualRequest{SessionID: s.SessionID, Manual: false}, errs.Conflict)
	a.must("TxnService.Commit", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	if !ts.Open { // a new transaction starts after a commit in manual mode
		t.Fatalf("%+v", ts)
	}
	a.must("TxnService.SetManual", api.SetManualRequest{SessionID: s.SessionID, Manual: false}, &ts) // the new transaction is empty
	if ts.Open || ts.Manual {
		t.Fatalf("%+v", ts)
	}

	// closing the session with work open rolls it back and says so
	a.must("TxnService.Begin", api.TxnSessionRequest{SessionID: s.SessionID}, &ts)
	a.runOne(t, s.SessionID, "DELETE FROM person WHERE id = 1")
	a.must("ConnectionService.CloseSession", api.SessionRequest{SessionID: s.SessionID}, nil)
	ev := st.waitFor(5*time.Second, "txn.rolledback", func(e event) bool { return e.Name == app.EventTxnRolledBack })
	var rb app.TxnRolledBackEvent
	ev.into(t, &rb)
	if rb.Reason != "closed" || rb.Statements != 1 || !strings.Contains(rb.Message, "rolled back") {
		t.Fatalf("%+v", rb)
	}
	st.waitFor(time.Second, "txn.state", func(e event) bool { return e.Name == app.EventTxnState })
}
