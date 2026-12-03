package dashboard_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/errs"
)

func (r *rig) sample() dashboard.Dashboard {
	r.t.Helper()
	a := r.chart("Totals", totals, dashboard.Bar, byRegion)
	b := r.chart("Rate", "SELECT {{n}} AS n", dashboard.Number, dashboard.Mapping{Y: []string{"n"}}, func(c *dashboard.Chart) {
		c.Params = []dashboard.ParamDef{{Name: "n", Type: dashboard.ParamNumber, Default: 7.0}}
	})
	d, err := r.svc.SaveDashboard(context.Background(), dashboard.Dashboard{Name: "Overview", Description: "d", Tiles: []dashboard.Tile{
		tile("t1", a.ID, 0, 0, 8, 4), tile("t2", b.ID, 8, 0, 4, 4), tile("t3", a.ID, 0, 4, 12, 4),
		{ID: "t4", Kind: dashboard.TileText, Text: "Hello", X: 0, Y: 8, W: 12, H: 1},
	}, Refresh: dashboard.Refresh{Rule: dashboard.RefreshOnOpen}})
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

func TestExportImportRoundTrip(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		d := r.sample()
		f, err := r.svc.Export(ctx, "overview")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(f)
		text := string(raw)
		if len(f.Charts) != 2 || len(f.Dashboard.Tiles) != 4 || f.Charts[0].Connection != r.conn {
			t.Fatalf("export: %s", text)
		}
		for _, secret := range []string{r.b.base.Host, string(r.b.secret), "connectionId", d.ID} {
			if secret != "" && strings.Contains(text, secret) {
				t.Fatalf("the file contains %q", secret)
			}
		}

		// Dry run saves nothing and says what it would do.
		dry, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{DryRun: true})
		if err != nil || dry.ChartCount != 2 || dry.TileCount != 4 || len(dry.NeedsConnections) != 0 || dry.DashboardName != "Overview (2)" {
			t.Fatalf("dry run: %+v %v", dry, err)
		}
		if cs, _ := r.svc.ListCharts(ctx); len(cs) != 2 {
			t.Fatalf("dry run saved charts: %d", len(cs))
		}

		res, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Dashboard.Name != "Overview (2)" || len(res.Charts) != 2 || res.Charts[0].Name != "Totals (2)" || len(res.Dashboard.Tiles) != 4 {
			t.Fatalf("import: %+v", res)
		}
		// The copy is a real dashboard whose charts run.
		got, err := r.svc.FindDashboard(ctx, res.Dashboard.ID)
		if err != nil || len(got.Tiles) != 4 || got.Tiles[0].ChartID == got.Tiles[1].ChartID || got.Tiles[0].ChartID != got.Tiles[2].ChartID {
			t.Fatalf("copy: %+v %v", got, err)
		}
		run, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: got.Tiles[0].ChartID})
		if err != nil || run.RowCount != 3 {
			t.Fatalf("run the copy: %+v %v", run, err)
		}
		// The export of the copy matches the export of the original, apart from the repeated names.
		f2, _ := r.svc.Export(ctx, "Overview (2)")
		f2.Dashboard.Name, f2.Charts[0].Name, f2.Charts[1].Name = f.Dashboard.Name, f.Charts[0].Name, f.Charts[1].Name
		a, _ := json.Marshal(f)
		b, _ := json.Marshal(f2)
		if string(a) != string(b) {
			t.Fatalf("round trip differs:\n%s\n%s", a, b)
		}
	})
}

func TestImportConnectionsAndHostileFiles(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		r.sample()
		f, _ := r.svc.Export(ctx, "overview")
		f.Charts[0].Connection, f.Charts[1].Connection = "prod-elsewhere", "prod-elsewhere"
		raw, _ := json.Marshal(f)

		dry, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{DryRun: true})
		if err != nil || len(dry.NeedsConnections) != 1 || dry.NeedsConnections[0] != "prod-elsewhere" {
			t.Fatalf("dry run: %+v %v", dry, err)
		}
		if _, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{}); errs.CodeOf(err) != errs.InvalidArgument || !strings.Contains(err.Error(), "prod-elsewhere") {
			t.Fatalf("missing connection: %v", err)
		}
		before, _ := r.svc.ListCharts(ctx)
		res, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{Connections: map[string]string{"prod-elsewhere": r.conn}, Name: "Mapped"})
		if err != nil || res.Dashboard.Name != "Mapped" || res.Charts[0].ConnectionName != r.conn {
			t.Fatalf("mapped: %+v %v", res, err)
		}
		if after, _ := r.svc.ListCharts(ctx); len(after) != len(before)+2 {
			t.Fatalf("charts: %d -> %d", len(before), len(after))
		}

		// Hostile or broken files save nothing.
		good := func() dashboard.Export { f, _ := r.svc.Export(ctx, "overview"); return f }
		mutate := map[string]func(*dashboard.Export){
			"wrong format":     func(e *dashboard.Export) { e.Format = "other" },
			"newer version":    func(e *dashboard.Export) { e.Version = 2 },
			"tile to nowhere":  func(e *dashboard.Export) { e.Dashboard.Tiles[0].ChartKey = "zzz" },
			"tile off grid":    func(e *dashboard.Export) { e.Dashboard.Tiles[0].X = 99 },
			"repeated key":     func(e *dashboard.Export) { e.Charts[1].Key = e.Charts[0].Key },
			"bad mapping":      func(e *dashboard.Export) { e.Charts[0].Mapping = dashboard.Mapping{} },
			"huge row limit":   func(e *dashboard.Export) { e.Charts[0].RowLimit = 1 << 30 },
			"bad refresh rule": func(e *dashboard.Export) { e.Dashboard.Refresh.Rule = "always" },
		}
		beforeD, _ := r.svc.ListDashboards(ctx)
		for name, f := range mutate {
			e := good()
			f(&e)
			raw, _ := json.Marshal(e)
			if _, err := r.svc.Import(ctx, raw, dashboard.ImportOptions{}); err == nil {
				t.Errorf("%s was accepted", name)
			}
		}
		for name, text := range map[string]string{
			"not json":      "hello",
			"unknown field": `{"format":"dbview-dashboard","version":1,"dashboard":{"name":"x","refresh":{"rule":"manual"},"tiles":[]},"charts":[],"extra":1}`,
			"two documents": `{"format":"dbview-dashboard","version":1,"dashboard":{"name":"x","refresh":{"rule":"manual"},"tiles":[]},"charts":[]} {}`,
			"too large":     strings.Repeat(" ", 5<<20),
		} {
			if _, err := r.svc.Import(ctx, []byte(text), dashboard.ImportOptions{}); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		if afterD, _ := r.svc.ListDashboards(ctx); len(afterD) != len(beforeD) {
			t.Fatalf("a rejected file left dashboards behind: %d -> %d", len(beforeD), len(afterD))
		}

		// A file may carry a write. It imports (it is only text) and the Guard stops it when it runs.
		e := good()
		e.Charts[0].SQL = "DELETE FROM sales"
		e.Charts[0].Mapping = dashboard.Mapping{}
		e.Charts[0].Type = dashboard.Table
		e.Charts[0].Params = []dashboard.ParamDef{}
		raw, _ = json.Marshal(e)
		res, err = r.svc.Import(ctx, raw, dashboard.ImportOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.svc.Run(ctx, dashboard.RunRequest{ChartID: res.Charts[0].ID})
		wantCode(t, err, errs.ReadonlyBlocked)
		if n := r.b.count(t, "sales"); n != 10 {
			t.Fatalf("an imported chart changed the data: %d rows", n)
		}
	})
}
