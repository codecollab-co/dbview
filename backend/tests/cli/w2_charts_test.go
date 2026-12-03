package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/dashboard"
)

// chartRig is the transfer rig (a real app with a SQLite file and a `person` table) with the charts service wired in.
func chartRig(t *testing.T) *xferRig {
	t.Helper()
	r := newXferRig(t)
	r.svc.Dashboards = r.app.Dashboards
	ctx := context.Background()
	c, err := r.app.Dashboards.SaveChart(ctx, dashboard.Chart{Name: "Scores", ConnectionID: "main", Type: dashboard.Bar,
		SQL: "SELECT name, score FROM person WHERE id >= {{from}} ORDER BY id", Mapping: dashboard.Mapping{X: "name", Y: []string{"score"}},
		Params: []dashboard.ParamDef{{Name: "from", Type: dashboard.ParamNumber, Default: 1.0}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Dashboards.SaveChart(ctx, dashboard.Chart{Name: "Danger", ConnectionID: "main", Type: dashboard.Table, SQL: "DELETE FROM person"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Dashboards.SaveChart(ctx, dashboard.Chart{Name: "Window", ConnectionID: "main", Type: dashboard.Table,
		SQL:    "SELECT count(*) AS n FROM person WHERE '2026-01-15' BETWEEN {{r.from}} AND {{r.to}}",
		Params: []dashboard.ParamDef{{Name: "r", Type: dashboard.ParamDateRange, Default: map[string]any{"from": "2026-01-01", "to": "2026-01-31"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Dashboards.SaveDashboard(ctx, dashboard.Dashboard{Name: "Overview", Refresh: dashboard.Refresh{Rule: dashboard.RefreshOnOpen},
		Tiles: []dashboard.Tile{{ID: "t1", Kind: dashboard.TileChart, ChartID: c.ID, X: 0, Y: 0, W: 12, H: 4}, {ID: "t2", Kind: dashboard.TileText, Text: "Hello", X: 0, Y: 4, W: 12, H: 1}}}); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestChartsListAndRunGolden(t *testing.T) {
	r := chartRig(t)
	golden(t, "charts_list_human", r.step(t, 0, "charts", "list"))
	golden(t, "charts_list_json", r.step(t, 0, "charts", "list", "--json"))
	golden(t, "charts_run_human", r.step(t, 0, "charts", "run", "scores"))
	golden(t, "charts_run_json", r.step(t, 0, "charts", "run", "Scores", "--param", "from=2", "--limit", "1", "--json"))
	golden(t, "charts_run_range_json", r.step(t, 0, "charts", "run", "window", "--param", "r=2026-01-01..2026-01-31", "--json"))
	golden(t, "charts_run_cached_json", r.step(t, 0, "charts", "run", "scores", "--cached", "--json"))
	// The chart that deletes is refused by the Guard, and nothing is deleted.
	golden(t, "charts_run_write_refused", r.step(t, 4, "charts", "run", "danger", "--json"))
	if n := r.must(t, "sql", "query", "main", "--sql", "select count(*) as n from person", "--json"); !strings.Contains(n, `"rows":[[3]]`) {
		t.Fatalf("the chart changed the data: %s", n)
	}
	golden(t, "charts_run_unknown", r.step(t, 5, "charts", "run", "nope", "--json"))
	golden(t, "charts_run_bad_param", r.step(t, 2, "charts", "run", "scores", "--param", "to=3", "--json"))
	golden(t, "charts_run_bad_value", r.step(t, 2, "charts", "run", "scores", "--param", "from=lots", "--json"))
	golden(t, "charts_run_bad_range", r.step(t, 2, "charts", "run", "window", "--param", "r=2026-01-01", "--json"))
}

func TestChartsExportGolden(t *testing.T) {
	r := chartRig(t)
	golden(t, "charts_export_human", r.step(t, 0, "charts", "export", "overview"))
	golden(t, "charts_export_json", r.step(t, 0, "charts", "export", "Overview", "--json"))
	file := filepath.Join(r.dir, "overview.json")
	golden(t, "charts_export_file", r.step(t, 0, "charts", "export", "overview", "--file", file))
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), `"format": "dbview-dashboard"`) || strings.Contains(string(b), r.dir) { //nolint:gosec // test path
		t.Fatalf("file: %v %s", err, b)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	golden(t, "charts_export_exists", r.step(t, 2, "charts", "export", "overview", "--file", file, "--json"))
	r.step(t, 0, "charts", "export", "overview", "--file", file, "--force", "--json")
	golden(t, "charts_export_unknown", r.step(t, 5, "charts", "export", "nope", "--json"))
}
