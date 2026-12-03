package app_test

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// wirePlan and wireApplied are the parts of the JSON the test reads (the Guard's kinds and verdicts only marshal).
type wirePlan struct {
	Empty       bool   `json:"empty"`
	Fingerprint string `json:"fingerprint"`
	Steps       []struct {
		SQL  string `json:"sql"`
		Kind string `json:"kind"`
	} `json:"steps"`
	Approval struct {
		Verdict string `json:"verdict"`
	} `json:"approval"`
}

type wireApplied struct {
	Result struct {
		Completed  int  `json:"completed"`
		Failed     int  `json:"failed"`
		RolledBack bool `json:"rolledBack"`
	} `json:"result"`
	Error *app.ErrorBody `json:"error"`
}

// The DDLService through the real adapter, on a SQLite file: types, plan, apply, read back, views and the refusals.
func TestDDLServiceThroughTheAdapter(t *testing.T) {
	a := start(t, "")
	path := sqliteFile(t)
	conn := func(name string, mode domain.AccessMode) api.ConnectionView {
		return saveConn(t, a, api.ConnectionInput{Name: name, TypeID: "sqlite", Database: path, Mode: mode}, "")
	}
	full, ask, ro := conn("ddl-full", "full"), conn("ddl-ask", "ask"), conn("ddl-ro", "read-only")

	var types api.ListTypesResponse
	a.must("DDLService.ListTypes", api.DDLConnection{ConnectionID: full.ID}, &types)
	if len(types.Items) != 17 || types.Items[0].ID != "smallint" {
		t.Fatalf("types: %+v", types.Items)
	}

	tb := ddl.Table{Name: "widgets", Columns: []ddl.Column{
		{Name: "id", Type: "integer", Identity: true}, {Name: "label", Type: "varchar", Length: 30, NotNull: true}},
		PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}, Indexes: []ddl.Index{{Name: "ix_label", Columns: []string{"label"}}}}
	plan := func(c api.ConnectionView, spec ddl.Spec) wirePlan {
		var p wirePlan
		a.must("DDLService.Plan", api.DDLPlanRequest{ConnectionID: c.ID, Spec: spec}, &p)
		return p
	}
	create := ddl.Spec{Action: ddl.CreateTable, Table: &tb}
	p := plan(full, create)
	if p.Empty || p.Fingerprint == "" || len(p.Steps) < 2 || p.Approval.Verdict != "allow" || !strings.Contains(p.Steps[1].SQL, "CREATE TABLE") {
		t.Fatalf("plan: %+v", p)
	}

	// refusals: read-only, ask without the flag, a plan that was not reviewed, no fingerprint
	pro := plan(ro, create)
	a.wantCode("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: ro.ID, Spec: create}, Fingerprint: pro.Fingerprint, Approved: true}, errs.ReadonlyBlocked)
	pask := plan(ask, create)
	a.wantCode("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: ask.ID, Spec: create}, Fingerprint: pask.Fingerprint}, errs.NeedsApproval)
	a.wantCode("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: full.ID, Spec: create}, Fingerprint: "0000"}, errs.Conflict)
	a.wantCode("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: full.ID, Spec: create}}, errs.InvalidArgument)

	var applied wireApplied
	a.must("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: ask.ID, Spec: create}, Fingerprint: pask.Fingerprint, Approved: true}, &applied)
	if applied.Error != nil || applied.Result.Failed != 0 || applied.Result.Completed != 2 {
		t.Fatalf("apply: %+v", applied)
	}

	var got ddl.Table
	a.must("DDLService.GetTable", api.DDLTableRequest{DDLConnection: api.DDLConnection{ConnectionID: full.ID}, Name: "widgets"}, &got)
	if len(got.Columns) != 2 || !got.Columns[0].Identity || len(got.Indexes) != 1 {
		t.Fatalf("table: %+v", got)
	}
	// what the designer reads is a valid desired state: planning it gives nothing to do
	if again := plan(full, ddl.Spec{Action: ddl.AlterTable, Table: &got}); !again.Empty {
		t.Errorf("not empty: %+v", again.Steps)
	}

	// a view: create, list, definition
	vs := ddl.Spec{Action: ddl.CreateView, Name: "w_view", Definition: "SELECT id, label FROM widgets"}
	pv := plan(full, vs)
	a.must("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: full.ID, Spec: vs}, Fingerprint: pv.Fingerprint}, &applied)
	var list api.DDLListResponse
	a.must("DDLService.ListObjects", api.DDLListRequest{DDLConnection: api.DDLConnection{ConnectionID: full.ID}, Kind: "view"}, &list)
	if len(list.Items) != 1 || list.Items[0].Name != "w_view" {
		t.Fatalf("views: %+v", list.Items)
	}
	var def ddl.Definition
	a.must("DDLService.GetDefinition", api.DDLDefinitionRequest{DDLConnection: api.DDLConnection{ConnectionID: full.ID}, Kind: "view", Name: "w_view"}, &def)
	if !strings.Contains(def.Select, "widgets") {
		t.Fatalf("definition: %+v", def)
	}

	// a step that fails comes back as a result with the failed step, not as a failed call
	bad := tb
	bad.Columns = append(append([]ddl.Column(nil), tb.Columns...), ddl.Column{Name: "must", Type: "integer", NotNull: true})
	p = plan(full, ddl.Spec{Action: ddl.AlterTable, Table: &bad})
	if p.Empty {
		t.Fatal("expected a plan")
	}
	// rows exist, so the NOT NULL column without a default cannot be added
	var sess app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: full.ID}, &sess)
	a.runOne(t, sess.SessionID, "INSERT INTO widgets (label) VALUES ('a')")
	alt := ddl.Spec{Action: ddl.AlterTable, Table: &bad}
	a.must("DDLService.Apply", api.DDLApplyRequest{DDLPlanRequest: api.DDLPlanRequest{ConnectionID: full.ID, Spec: alt}, Fingerprint: p.Fingerprint}, &applied)
	if applied.Error == nil || applied.Result.Failed == 0 || !applied.Result.RolledBack {
		t.Fatalf("a failing step should come back with the failure and the rollback: %+v", applied)
	}
}
