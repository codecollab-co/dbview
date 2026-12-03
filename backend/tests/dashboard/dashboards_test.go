package dashboard_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func tile(id, chartID string, x, y, w, h int) dashboard.Tile {
	return dashboard.Tile{ID: id, Kind: dashboard.TileChart, ChartID: chartID, X: x, Y: y, W: w, H: h}
}

func TestDashboardCRUDAndRules(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		a := r.chart("a", totals, dashboard.Bar, byRegion)
		b := r.chart("b", totals, dashboard.Pie, byRegion)
		if _, err := r.svc.SaveChart(ctx, dashboard.Chart{Name: "A", ConnectionID: a.ConnectionID, SQL: "select 1 as x", Type: dashboard.Table}); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("a chart name repeats ignoring case: %v", err)
		}
		d, err := r.svc.SaveDashboard(ctx, dashboard.Dashboard{Name: "Sales", Tiles: []dashboard.Tile{
			tile("t1", a.ID, 0, 0, 6, 4), tile("t2", b.ID, 6, 0, 6, 4), {ID: "t3", Kind: dashboard.TileText, Text: "Notes", X: 0, Y: 4, W: 12, H: 2},
		}, Refresh: dashboard.Refresh{Rule: dashboard.RefreshInterval, EverySeconds: 60}})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := r.svc.FindDashboard(ctx, "sales"); err != nil || got.ID != d.ID || len(got.Tiles) != 3 {
			t.Fatalf("find by name: %+v %v", got, err)
		}
		if _, err := r.svc.SaveDashboard(ctx, dashboard.Dashboard{Name: "SALES"}); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("dashboard name repeats: %v", err)
		}
		d.Tiles = append(d.Tiles[:0:0], d.Tiles...)
		d.Name = "Sales 2026"
		if d, err = r.svc.SaveDashboard(ctx, d); err != nil || d.Name != "Sales 2026" {
			t.Fatalf("rename: %v", err)
		}

		bad := map[string]dashboard.Dashboard{
			"outside the grid": {Name: "x", Tiles: []dashboard.Tile{tile("t", a.ID, 8, 0, 6, 2)}},
			"zero height":      {Name: "x", Tiles: []dashboard.Tile{tile("t", a.ID, 0, 0, 6, 0)}},
			"repeated id":      {Name: "x", Tiles: []dashboard.Tile{tile("t", a.ID, 0, 0, 6, 2), tile("t", b.ID, 6, 0, 6, 2)}},
			"unknown chart":    {Name: "x", Tiles: []dashboard.Tile{tile("t", "00000000-0000-7000-8000-00000000ffff", 0, 0, 6, 2)}},
			"chart with text":  {Name: "x", Tiles: []dashboard.Tile{{ID: "t", Kind: dashboard.TileChart, ChartID: a.ID, Text: "no", W: 1, H: 1}}},
			"interval too low": {Name: "x", Refresh: dashboard.Refresh{Rule: dashboard.RefreshInterval, EverySeconds: 1}},
			"period on manual": {Name: "x", Refresh: dashboard.Refresh{Rule: dashboard.RefreshManual, EverySeconds: 60}},
			"no name":          {Name: " "},
		}
		for name, dd := range bad {
			if _, err := r.svc.SaveDashboard(ctx, dd); err == nil {
				t.Errorf("%s was accepted", name)
			}
		}

		// Deleting a chart takes its tiles off every dashboard.
		if err := r.svc.DeleteChart(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		got, _ := r.svc.FindDashboard(ctx, d.ID)
		if len(got.Tiles) != 2 {
			t.Fatalf("tiles after deleting a chart: %+v", got.Tiles)
		}
		if err := r.svc.DeleteDashboard(ctx, d.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := r.svc.FindChart(ctx, "a"); err != nil {
			t.Fatalf("the chart must survive its dashboard: %v", err)
		}
		wantCode(t, r.svc.DeleteDashboard(ctx, d.ID), errs.NotFound)
	})
}

func TestChartValidation(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		cases := map[string]dashboard.Chart{
			"unknown type":           {Type: "radar", SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b"}}},
			"bar without y":          {Type: dashboard.Bar, SQL: "select 1", Mapping: dashboard.Mapping{X: "a"}},
			"series with two y":      {Type: dashboard.Line, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b", "c"}, Series: "s"}},
			"pie with two values":    {Type: dashboard.Pie, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b", "c"}}},
			"heatmap without axis":   {Type: dashboard.Heatmap, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b"}}},
			"y2 not in y":            {Type: dashboard.Bar, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b", "c"}, Y2: []string{"z"}}},
			"all columns on y2":      {Type: dashboard.Bar, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b"}, Y2: []string{"b"}}},
			"stacked dual axis":      {Type: dashboard.Bar, SQL: "select 1", Mapping: dashboard.Mapping{X: "a", Y: []string{"b", "c"}, Y2: []string{"c"}}, Options: dashboard.Options{Stacked: true}},
			"no sql":                 {Type: dashboard.Table, SQL: "  "},
			"bad legend":             {Type: dashboard.Table, SQL: "select 1", Options: dashboard.Options{Legend: "left"}},
			"bad palette":            {Type: dashboard.Table, SQL: "select 1", Options: dashboard.Options{Palette: "neon"}},
			"bad decimals":           {Type: dashboard.Table, SQL: "select 1", Options: dashboard.Options{Decimals: new(int)}}, // overwritten below
			"row cap too high":       {Type: dashboard.Table, SQL: "select 1", RowLimit: dashboard.MaxRowLimit + 1},
			"time cap too high":      {Type: dashboard.Table, SQL: "select 1", TimeoutSec: dashboard.MaxTimeoutSec + 1},
			"undeclared variable":    {Type: dashboard.Table, SQL: "select {{x}}"},
			"unclosed placeholder":   {Type: dashboard.Table, SQL: "select {{x"},
			"range without part":     {Type: dashboard.Table, SQL: "select {{r}}", Params: []dashboard.ParamDef{{Name: "r", Type: dashboard.ParamDateRange}}},
			"part on a text":         {Type: dashboard.Table, SQL: "select {{r.from}}", Params: []dashboard.ParamDef{{Name: "r", Type: dashboard.ParamText}}},
			"bad default":            {Type: dashboard.Table, SQL: "select {{n}}", Params: []dashboard.ParamDef{{Name: "n", Type: dashboard.ParamNumber, Default: "many"}}},
			"variable twice":         {Type: dashboard.Table, SQL: "select 1", Params: []dashboard.ParamDef{{Name: "n", Type: dashboard.ParamText}, {Name: "n", Type: dashboard.ParamText}}},
			"bad variable type":      {Type: dashboard.Table, SQL: "select 1", Params: []dashboard.ParamDef{{Name: "n", Type: "blob"}}},
			"control char in a name": {Type: dashboard.Table, SQL: "select 1", Mapping: dashboard.Mapping{Y: []string{"a\x00"}}},
		}
		nine := 9
		c := cases["bad decimals"]
		c.Options.Decimals = &nine
		cases["bad decimals"] = c
		for name, c := range cases {
			c.Name, c.ConnectionID = "v "+name, domain.ConnectionID(r.conn)
			if _, err := r.svc.SaveChart(ctx, c); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: code %q (%v)", name, errs.CodeOf(err), err)
			}
		}
		// Placeholders inside quotes and comments are text, not variables.
		ok := dashboard.Chart{Name: "quoted", ConnectionID: domain.ConnectionID(r.conn), Type: dashboard.Table, SQL: "select '{{not a variable}}' as x -- {{nor this}}\n/* {{or this}} */"}
		if _, err := r.svc.SaveChart(ctx, ok); err != nil {
			t.Fatalf("quoted placeholders: %v", err)
		}
		// An unknown connection is NOT_FOUND, by name or id.
		ghost := ok
		ghost.Name, ghost.ConnectionID = "ghost", "no-such-connection"
		_, err := r.svc.SaveChart(ctx, ghost)
		wantCode(t, err, errs.NotFound)
	})
}

func TestTilesRoundTripAsJSON(t *testing.T) {
	d := dashboard.Dashboard{Name: "x", Tiles: []dashboard.Tile{tile("t", "c", 0, 0, 1, 1)}, Refresh: dashboard.Refresh{Rule: dashboard.RefreshOnOpen}}
	raw, err := json.Marshal(d)
	if err != nil || !strings.Contains(string(raw), `"rule":"on_open"`) {
		t.Fatalf("%s %v", raw, err)
	}
}
