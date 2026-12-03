package app_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// chartModel is an OpenAI-compatible server that answers a make_chart request with a fenced JSON block.
func chartModel(t *testing.T, answer string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	var last string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = string(raw)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		d, _ := json.Marshal("```json\n" + answer + "\n```")
		_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{"content":` + string(d) + `}}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, func() string { mu.Lock(); defer mu.Unlock(); return last }
}

// Charts, dashboards, runs, export and import, and the AI suggestion, through the real adapter on SQLite and PostgreSQL.
func TestDashboardServiceThroughTheAdapter(t *testing.T) {
	a := start(t, "")
	v, s := sqliteConn(t, a, "full") // mode full: only the chart's own read rule must stop writes
	a.runOne(t, s.SessionID, "CREATE TABLE sale (id INTEGER PRIMARY KEY, day TEXT, region TEXT, amount REAL)")
	a.runOne(t, s.SessionID, "INSERT INTO sale VALUES (1,'2026-01-01','north',10),(2,'2026-01-02','south',20.5),(3,'2026-02-01','north',5)")

	chart := dashboard.Chart{Name: "By region", ConnectionID: v.ID, SQL: "SELECT region, sum(amount) AS total FROM sale WHERE day >= {{from}} GROUP BY region ORDER BY region",
		Type: dashboard.Bar, Mapping: dashboard.Mapping{X: "region", Y: []string{"total"}},
		Params: []dashboard.ParamDef{{Name: "from", Label: "From", Type: dashboard.ParamDate, Default: "2026-01-01"}}}
	var saved dashboard.Chart
	a.must("DashboardService.SaveChart", api.SaveChartRequest{Chart: chart}, &saved)
	if saved.ID == "" || saved.ConnectionName == "" {
		t.Fatalf("saved chart: %+v", saved)
	}
	a.wantCode("DashboardService.SaveChart", api.SaveChartRequest{Chart: chart}, errs.Conflict)
	bad := chart
	bad.Name, bad.Type = "bad", "radar"
	a.wantCode("DashboardService.SaveChart", api.SaveChartRequest{Chart: bad}, errs.InvalidArgument)

	var list api.ChartListResponse
	a.must("DashboardService.ListCharts", api.Empty{}, &list)
	var got dashboard.Chart
	a.must("DashboardService.GetChart", api.DashboardRefRequest{ID: "by region"}, &got)
	if len(list.Items) != 1 || got.ID != saved.ID {
		t.Fatalf("list %+v get %+v", list, got)
	}
	a.wantCode("DashboardService.GetChart", api.DashboardRefRequest{ID: "nope"}, errs.NotFound)

	var res dashboard.Result
	a.must("DashboardService.RunChart", api.RunChartRequest{ChartID: saved.ID}, &res)
	if res.Cached || res.RowCount != 2 || res.Rows[0][0] != "north" || res.Rows[0][1] != 15.0 || res.AsOf.IsZero() {
		t.Fatalf("run: %+v", res)
	}
	var again dashboard.Result
	a.must("DashboardService.RunChart", api.RunChartRequest{ChartID: saved.ID, Params: map[string]any{"from": "2026-01-01"}}, &again)
	if !again.Cached || !again.AsOf.Equal(res.AsOf) {
		t.Fatalf("second run should come from the kept result: %+v", again)
	}
	a.must("DashboardService.RunChart", api.RunChartRequest{ChartID: saved.ID, Params: map[string]any{"from": "2026-02-01"}, Refresh: true}, &again)
	if again.Cached || again.RowCount != 1 || again.Rows[0][1] != 5.0 {
		t.Fatalf("with a date: %+v", again)
	}
	a.wantCode("DashboardService.RunChart", api.RunChartRequest{ChartID: saved.ID, Params: map[string]any{"from": "yesterday"}}, errs.InvalidArgument)

	// A write is refused by the Guard on a full-access connection, in a saved chart and in a preview.
	del := dashboard.Chart{Name: "oops", ConnectionID: v.ID, SQL: "DELETE FROM sale", Type: dashboard.Table}
	a.wantCode("DashboardService.PreviewChart", api.PreviewChartRequest{Chart: del}, errs.ReadonlyBlocked)
	var evil dashboard.Chart
	a.must("DashboardService.SaveChart", api.SaveChartRequest{Chart: del}, &evil)
	a.wantCode("DashboardService.RunChart", api.RunChartRequest{ChartID: evil.ID}, errs.ReadonlyBlocked)
	if rows := a.runOne(t, s.SessionID, "SELECT count(*) FROM sale"); rows[0][0] != float64(3) {
		t.Fatalf("rows left: %v", rows)
	}
	var prev dashboard.Result
	a.must("DashboardService.PreviewChart", api.PreviewChartRequest{Chart: dashboard.Chart{ConnectionID: v.ID, SQL: "SELECT 1 AS one", Type: dashboard.Number, Mapping: dashboard.Mapping{Y: []string{"one"}}}}, &prev)
	if prev.RowCount != 1 || prev.Cached {
		t.Fatalf("preview: %+v", prev)
	}

	// Cancel by run id.
	slow := dashboard.Chart{Name: "slow", ConnectionID: v.ID, Type: dashboard.Number, Mapping: dashboard.Mapping{Y: []string{"n"}}, TimeoutSec: 60,
		SQL: "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) AS n FROM c"}
	done := make(chan *struct{ code errs.Code }, 1)
	go func() {
		e := a.call("DashboardService.PreviewChart", api.PreviewChartRequest{Chart: slow, RunID: "r1"}, nil)
		done <- &struct{ code errs.Code }{e.Code}
	}()
	time.Sleep(400 * time.Millisecond)
	a.must("DashboardService.CancelRun", api.CancelRunRequest{RunID: "r1"}, nil)
	select {
	case r := <-done:
		if r.code != errs.Cancelled {
			t.Fatalf("cancelled run ended with %s", r.code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("CancelRun did not stop the run")
	}

	// Dashboards.
	var d dashboard.Dashboard
	a.must("DashboardService.SaveDashboard", api.SaveDashboardRequest{Dashboard: dashboard.Dashboard{Name: "Sales", Refresh: dashboard.Refresh{Rule: dashboard.RefreshInterval, EverySeconds: 30},
		Tiles: []dashboard.Tile{{ID: "t1", Kind: dashboard.TileChart, ChartID: saved.ID, X: 0, Y: 0, W: 8, H: 4}, {ID: "t2", Kind: dashboard.TileText, Text: "Notes", X: 8, Y: 0, W: 4, H: 4}}}}, &d)
	a.wantCode("DashboardService.SaveDashboard", api.SaveDashboardRequest{Dashboard: dashboard.Dashboard{Name: "Sales"}}, errs.Conflict)
	a.wantCode("DashboardService.SaveDashboard", api.SaveDashboardRequest{Dashboard: dashboard.Dashboard{Name: "Late", Refresh: dashboard.Refresh{Rule: "later"}}}, errs.InvalidArgument)
	var boards api.DashboardListResponse
	a.must("DashboardService.ListDashboards", api.Empty{}, &boards)
	var one dashboard.Dashboard
	a.must("DashboardService.GetDashboard", api.DashboardRefRequest{ID: "Sales"}, &one)
	if len(boards.Items) != 1 || one.ID != d.ID || len(one.Tiles) != 2 {
		t.Fatalf("dashboards: %+v / %+v", boards, one)
	}

	// Export, then import it twice: a dry run, and for real.
	var file dashboard.Export
	a.must("DashboardService.ExportDashboard", api.DashboardRefRequest{ID: d.ID}, &file)
	text, _ := json.Marshal(file)
	if strings.Contains(string(text), string(v.ID)) || len(file.Charts) != 1 || file.Charts[0].Connection != v.Name {
		t.Fatalf("export: %s", text)
	}
	var imp dashboard.ImportResult
	a.must("DashboardService.ImportDashboard", api.ImportDashboardRequest{JSON: string(text), DryRun: true}, &imp)
	if imp.DashboardName != "Sales (2)" || imp.ChartCount != 1 || len(imp.NeedsConnections) != 0 {
		t.Fatalf("dry run: %+v", imp)
	}
	a.must("DashboardService.ImportDashboard", api.ImportDashboardRequest{JSON: string(text)}, &imp)
	if imp.Dashboard.ID == "" || imp.Dashboard.Name != "Sales (2)" || len(imp.Charts) != 1 {
		t.Fatalf("import: %+v", imp)
	}
	a.wantCode("DashboardService.ImportDashboard", api.ImportDashboardRequest{JSON: `{"format":"x"}`}, errs.InvalidArgument)

	// The AI suggestion: checked, never run. The rows do not reach the model (the connection's policy keeps them back).
	srv, lastBody := chartModel(t, `{"title":"Sales by region","type":"bar","x":"REGION","y":["total"],"sql":"SELECT region, sum(amount) AS total FROM sale GROUP BY region"}`)
	key := fakeKey
	var p ai.ProviderConfig
	a.must("AIService.SaveProvider", api.SaveProviderRequest{Provider: ai.ProviderConfig{Name: "chart", Kind: ai.KindOpenAICompatible, BaseURL: srv.URL + "/v1", DefaultModel: "m"}, APIKey: &key}, &p)
	req := api.SuggestChartRequest{ProviderID: p.ID, Connection: v.Name, SQL: "SELECT region, sum(amount) AS total FROM sale GROUP BY region",
		Columns: []dashboard.Column{{Name: "region", Kind: "text"}, {Name: "total", Kind: "float"}}, Rows: [][]any{{"secret-row-value", 1.0}}, Hint: "totals"}
	var sug dashboard.Suggestion
	a.must("DashboardService.SuggestChart", req, &sug)
	if sug.Type != dashboard.Bar || sug.Mapping.X != "region" || sug.Mapping.Y[0] != "total" || sug.Name != "Sales by region" {
		t.Fatalf("suggestion: %+v", sug)
	}
	if body := lastBody(); !strings.Contains(body, "region") || strings.Contains(body, "secret-row-value") {
		t.Fatalf("the model request must name the columns and keep the sample rows back: %s", body)
	}
	req.Columns = nil
	a.wantCode("DashboardService.SuggestChart", req, errs.InvalidArgument)

	// Deleting.
	a.must("DashboardService.DeleteChart", api.DashboardRefRequest{ID: saved.ID}, nil)
	a.must("DashboardService.GetDashboard", api.DashboardRefRequest{ID: d.ID}, &one)
	if len(one.Tiles) != 1 || one.Tiles[0].Kind != dashboard.TileText {
		t.Fatalf("the chart tile should be gone: %+v", one.Tiles)
	}
	a.must("DashboardService.DeleteDashboard", api.DashboardRefRequest{ID: d.ID}, nil)
	a.wantCode("DashboardService.DeleteDashboard", api.DashboardRefRequest{ID: d.ID}, errs.NotFound)
}

// The same read-only rule and the typed numbers on PostgreSQL (the adapter's other database).
func TestDashboardServiceOnPostgres(t *testing.T) {
	in, pw := pgConn(t, "dash-pg")
	a := start(t, "")
	v := saveConn(t, a, in, pw)
	var res dashboard.Result
	a.must("DashboardService.PreviewChart", api.PreviewChartRequest{Chart: dashboard.Chart{ConnectionID: v.ID, Type: dashboard.Table,
		SQL: "SELECT generate_series(1, 10) AS n, 1.5::numeric AS d, 'x'::text AS t, now() AS at"}, RowLimit: 4}, &res)
	if res.RowCount != 4 || !res.Truncated || res.Rows[0][0] != float64(1) || res.Rows[0][1] != 1.5 || res.Rows[0][2] != "x" {
		t.Fatalf("typed rows: %+v", res)
	}
	a.wantCode("DashboardService.PreviewChart", api.PreviewChartRequest{Chart: dashboard.Chart{ConnectionID: v.ID, Type: dashboard.Table, SQL: "CREATE TABLE dash_nope (x int)"}}, errs.ReadonlyBlocked)
}
