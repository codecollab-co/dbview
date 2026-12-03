package app_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/er"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func liteFile(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(script); err != nil {
		t.Fatal(err)
	}
	return path
}

// ERService through the adapter: the model, and saved diagrams (create, list, reopen, conflicts, delete, cascade).
func TestERServiceThroughTheAdapter(t *testing.T) {
	a := start(t, "")
	path := liteFile(t, `CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL REFERENCES customers (id));`)
	c := saveConn(t, a, api.ConnectionInput{Name: "er-lite", TypeID: "sqlite", Database: path, Mode: domain.ModeReadOnly}, "")

	var m er.Model
	a.must("ERService.GetModel", api.GetModelRequest{ConnectionID: c.ID}, &m)
	if len(m.Tables) != 2 || len(m.Relations) != 1 || m.Relations[0].Child != "orders" || m.Relations[0].Parent != "customers" || m.Relations[0].ParentOptional {
		t.Fatalf("model: %+v", m)
	}
	a.must("ERService.GetModel", api.GetModelRequest{ConnectionID: c.ID, Tables: []string{"orders", "ghost"}}, &m)
	if len(m.Tables) != 1 || len(m.Relations) != 0 || len(m.Outside) != 1 || len(m.Missing) != 1 {
		t.Fatalf("subset: %+v", m)
	}
	a.wantCode("ERService.GetModel", api.GetModelRequest{ConnectionID: "nope"}, errs.NotFound)

	state := json.RawMessage(`{"tables":["orders"],"positions":{"orders":{"x":10,"y":20}}}`)
	var d er.Diagram
	a.must("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ConnectionID: c.ID, Name: "Sales", State: state}}, &d)
	if d.ID == "" || d.ConnectionID != c.ID || string(d.State) != string(state) {
		t.Fatalf("saved: %+v", d)
	}
	a.wantCode("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ConnectionID: c.ID, Name: "sales", State: state}}, errs.Conflict)
	a.wantCode("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ConnectionID: c.ID, Name: " ", State: state}}, errs.InvalidArgument)
	a.wantCode("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ConnectionID: c.ID, Name: "bad", State: json.RawMessage(`[1]`)}}, errs.InvalidArgument)

	var got er.Diagram
	a.must("ERService.GetDiagram", api.DiagramIDRequest{ID: d.ID}, &got)
	if got.Name != "Sales" || !got.UpdatedAt.Equal(d.UpdatedAt) {
		t.Fatalf("reopened: %+v", got)
	}
	next := json.RawMessage(`{"tables":["orders","customers"]}`)
	var saved2 er.Diagram
	a.must("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ID: d.ID, ConnectionID: c.ID, Name: "Sales", State: next}, UpdatedAt: &d.UpdatedAt}, &saved2)
	if string(saved2.State) != string(next) || !saved2.UpdatedAt.After(d.UpdatedAt) {
		t.Fatalf("replaced: %+v", saved2)
	}
	// the old timestamp is stale now
	a.wantCode("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ID: d.ID, ConnectionID: c.ID, Name: "Sales", State: next}, UpdatedAt: &d.UpdatedAt}, errs.Conflict)

	var list api.ListDiagramsResponse
	a.must("ERService.ListDiagrams", api.ListDiagramsRequest{ConnectionID: c.ID}, &list)
	if len(list.Items) != 1 {
		t.Fatalf("list: %+v", list.Items)
	}
	a.must("ERService.ListDiagrams", api.ListDiagramsRequest{}, &list)
	if len(list.Items) != 1 {
		t.Fatalf("list all: %+v", list.Items)
	}
	a.must("ERService.DeleteDiagram", api.DiagramIDRequest{ID: d.ID}, nil)
	a.wantCode("ERService.GetDiagram", api.DiagramIDRequest{ID: d.ID}, errs.NotFound)
	a.wantCode("ERService.DeleteDiagram", api.DiagramIDRequest{ID: d.ID}, errs.NotFound)

	// a diagram goes with its connection
	a.must("ERService.SaveDiagram", api.SaveDiagramRequest{Diagram: api.DiagramInput{ConnectionID: c.ID, Name: "Again", State: state}}, &d)
	a.must("ConnectionService.DeleteConnection", api.IDRequest{ID: c.ID}, nil)
	a.must("ERService.ListDiagrams", api.ListDiagramsRequest{}, &list)
	if len(list.Items) != 0 {
		t.Fatalf("diagram outlived its connection: %+v", list.Items)
	}
}

type wireDiffPlan struct {
	Plan struct {
		Empty       bool   `json:"empty"`
		Fingerprint string `json:"fingerprint"`
		Destructive bool   `json:"destructive"`
		Steps       []struct {
			SQL   string `json:"sql"`
			Risks []struct {
				Code string `json:"code"`
			} `json:"risks"`
		} `json:"steps"`
		Approval struct {
			Verdict string `json:"verdict"`
		} `json:"approval"`
	} `json:"plan"`
	Direction string   `json:"direction"`
	Items     []string `json:"items"`
	Skipped   []any    `json:"skipped"`
}

// DiffService through the adapter on two SQLite files: compare, plan both ways, refusals, apply, and compare again.
func TestDiffServiceThroughTheAdapter(t *testing.T) {
	a := start(t, "")
	src := liteFile(t, `CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL, nick TEXT);
		CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users (id), body TEXT);
		CREATE VIEW v_posts AS SELECT id, body FROM posts;`)
	dst := liteFile(t, `CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);
		CREATE TABLE old_stuff (id INTEGER PRIMARY KEY);`)
	conn := func(name, path string, mode domain.AccessMode) api.DiffSide {
		return api.DiffSide{ConnectionID: saveConn(t, a, api.ConnectionInput{Name: name, TypeID: "sqlite", Database: path, Mode: mode}, "").ID}
	}
	s, full, ro, ask := conn("src", src, domain.ModeFull), conn("dst", dst, domain.ModeFull), conn("dst-ro", dst, domain.ModeReadOnly), conn("dst-ask", dst, domain.ModeAsk)

	var res diff.Result
	a.must("DiffService.Compare", api.CompareRequest{Source: s, Target: full}, &res)
	if res.Identical || res.Counts.Added != 2 || res.Counts.Removed != 1 || res.Counts.Changed != 1 || res.Source.Dialect != domain.DialectSQLite {
		t.Fatalf("compare: %+v", res.Counts)
	}
	for _, it := range res.Items {
		if it.Key == "table:users" && (it.Status != "changed" || len(it.Changes) != 1 || it.Changes[0].Part != "column" || it.Changes[0].Name != "nick" || it.SourceTable == nil || it.TargetTable == nil) {
			t.Fatalf("users: %+v", it)
		}
	}

	var p wireDiffPlan
	req := api.DiffPlanRequest{Source: s, Target: full, Direction: diff.ToTarget}
	a.must("DiffService.Plan", req, &p)
	if p.Plan.Empty || p.Plan.Fingerprint == "" || p.Direction != "to_target" || len(p.Items) != 4 || !p.Plan.Destructive {
		t.Fatalf("plan: %+v", p)
	}
	var back wireDiffPlan
	a.must("DiffService.Plan", api.DiffPlanRequest{Source: s, Target: full, Direction: diff.ToSource, Keys: []string{"table:old_stuff"}}, &back)
	if len(back.Plan.Steps) != 1 || back.Direction != "to_source" {
		t.Fatalf("reverse plan: %+v", back)
	}
	a.wantCode("DiffService.Plan", api.DiffPlanRequest{Source: s, Target: full, Keys: []string{"table:ghost"}}, errs.NotFound)
	a.wantCode("DiffService.Plan", api.DiffPlanRequest{Source: s, Target: full, Direction: "sideways"}, errs.InvalidArgument)

	apply := func(target api.DiffSide, fp string, approved bool) wireApplied {
		var out wireApplied
		a.must("DiffService.Apply", api.DiffApplyRequest{DiffPlanRequest: api.DiffPlanRequest{Source: s, Target: target, Direction: diff.ToTarget}, Fingerprint: fp, Approved: approved}, &out)
		return out
	}
	// the plan names the connection, so each target is planned first
	var pro, pask wireDiffPlan
	a.must("DiffService.Plan", api.DiffPlanRequest{Source: s, Target: ro}, &pro)
	a.must("DiffService.Plan", api.DiffPlanRequest{Source: s, Target: ask}, &pask)
	if pro.Plan.Approval.Verdict != "block" || pask.Plan.Approval.Verdict != "needs-approval" {
		t.Fatalf("verdicts: %q %q", pro.Plan.Approval.Verdict, pask.Plan.Approval.Verdict)
	}
	roReq := api.DiffApplyRequest{DiffPlanRequest: api.DiffPlanRequest{Source: s, Target: ro, Direction: diff.ToTarget}, Fingerprint: pro.Plan.Fingerprint, Approved: true}
	a.wantCode("DiffService.Apply", roReq, errs.ReadonlyBlocked)
	askReq := api.DiffApplyRequest{DiffPlanRequest: api.DiffPlanRequest{Source: s, Target: ask, Direction: diff.ToTarget}, Fingerprint: pask.Plan.Fingerprint}
	a.wantCode("DiffService.Apply", askReq, errs.NeedsApproval)
	staleReq := roReq
	staleReq.Target, staleReq.Fingerprint = full, "0000000000000000"
	a.wantCode("DiffService.Apply", staleReq, errs.Conflict)
	staleReq.Fingerprint = ""
	a.wantCode("DiffService.Apply", staleReq, errs.InvalidArgument)

	out := apply(full, p.Plan.Fingerprint, true)
	if out.Error != nil || out.Result.Failed != 0 || out.Result.Completed == 0 {
		t.Fatalf("apply: %+v", out)
	}
	a.must("DiffService.Compare", api.CompareRequest{Source: s, Target: full}, &res)
	if !res.Identical || len(res.Items) != 0 {
		t.Fatalf("not identical after apply: %+v", res.Items)
	}
	a.must("DiffService.Plan", req, &p)
	if !p.Plan.Empty {
		t.Fatalf("plan after apply: %+v", p.Plan.Steps)
	}
}
