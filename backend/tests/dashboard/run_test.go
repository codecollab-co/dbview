package dashboard_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

var byRegion = dashboard.Mapping{X: "region", Y: []string{"total"}}

const totals = "SELECT region, sum(amount) AS total FROM sales GROUP BY region ORDER BY region"

func wantCode(t *testing.T, err error, code errs.Code) {
	t.Helper()
	if got := errs.CodeOf(err); got != code {
		t.Fatalf("error code %q, want %q (err: %v)", got, code, err)
	}
}

func TestRunReturnsTypedRowsAndCaches(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		c := r.chart("totals", totals, dashboard.Bar, byRegion)
		res, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID})
		if err != nil {
			t.Fatal(err)
		}
		if res.Cached || res.RowCount != 3 || res.Truncated || len(res.Columns) != 2 || res.Columns[0].Name != "region" {
			t.Fatalf("first run: %+v", res)
		}
		if _, ok := res.Rows[0][1].(float64); !ok { // numbers arrive as numbers, whatever the column type is
			t.Fatalf("total is %T, want a number: %v", res.Rows[0][1], res.Rows[0])
		}
		if res.Rows[0][0] != "east" || res.Rows[0][1] != 17.0 {
			t.Fatalf("rows: %v", res.Rows)
		}
		if res.AsOf.IsZero() || len(res.Warnings) != 0 {
			t.Fatalf("asOf %v warnings %v", res.AsOf, res.Warnings)
		}

		// A second run reads the kept result, with the same as-of time.
		again, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID})
		if err != nil || !again.Cached || !again.AsOf.Equal(res.AsOf) {
			t.Fatalf("cached run: %+v %v", again, err)
		}
		// Refresh reads the database again.
		time.Sleep(5 * time.Millisecond)
		fresh, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Refresh: true})
		if err != nil || fresh.Cached || !fresh.AsOf.After(res.AsOf) {
			t.Fatalf("refresh: %+v %v", fresh, err)
		}
		// Editing the chart forgets the kept result.
		c.SQL = totals + " LIMIT 2"
		if _, err := r.svc.SaveChart(ctx, c); err != nil {
			t.Fatal(err)
		}
		edited, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID})
		if err != nil || edited.Cached || edited.RowCount != 2 {
			t.Fatalf("after edit: %+v %v", edited, err)
		}
	})
}

func TestRowCap(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		c := r.chart("all", "SELECT id, amount FROM sales ORDER BY id", dashboard.Line, dashboard.Mapping{X: "id", Y: []string{"amount"}}, func(c *dashboard.Chart) { c.RowLimit = 4 })
		res, err := r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID})
		if err != nil {
			t.Fatal(err)
		}
		if res.RowCount != 4 || len(res.Rows) != 4 || !res.Truncated || res.RowLimit != 4 || len(res.Warnings) != 1 {
			t.Fatalf("cap of 4: count %d rows %d truncated %v warnings %v", res.RowCount, len(res.Rows), res.Truncated, res.Warnings)
		}
		// A request may lower the cap further, never raise it past the maximum.
		res, err = r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID, RowLimit: 2, Refresh: true})
		if err != nil || res.RowCount != 2 {
			t.Fatalf("cap of 2: %+v %v", res, err)
		}
		_, err = r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID, RowLimit: dashboard.MaxRowLimit + 1})
		wantCode(t, err, errs.InvalidArgument)
		// Exactly at the cap is not truncated.
		res, err = r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID, RowLimit: 10, Refresh: true})
		if err != nil || res.RowCount != 10 || res.Truncated {
			t.Fatalf("cap of 10: %+v %v", res, err)
		}
	})
}

func TestTimeCapAndCancel(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		slow := r.chart("slow", r.b.sleep, dashboard.Number, dashboard.Mapping{Y: []string{"x"}}, func(c *dashboard.Chart) { c.TimeoutSec = 1 })
		start := time.Now()
		_, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: slow.ID})
		wantCode(t, err, errs.Timeout)
		if d := time.Since(start); d > 6*time.Second {
			t.Fatalf("the 1 second cap took %v", d)
		}

		// Cancel from another call, by run id.
		slow.TimeoutSec = 60
		if _, err := r.svc.SaveChart(ctx, slow); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: slow.ID, RunID: "run-1"})
			done <- err
		}()
		time.Sleep(400 * time.Millisecond)
		r.svc.Cancel("run-1")
		select {
		case err := <-done:
			// The cancel is a context cancel; the time cap would say TIMEOUT, so this is CANCELLED.
			wantCode(t, err, errs.Cancelled)
		case <-time.After(8 * time.Second):
			t.Fatal("cancel did not stop the run")
		}
		r.svc.Cancel("no-such-run") // an unknown id is fine
	})
}

func TestChartIsAlwaysARead(t *testing.T) {
	each(t, func(t *testing.T, r *rig) { // the connection's mode is full: only the chart's own rule stops these
		ctx := context.Background()
		before := r.b.count(t, "sales")
		for name, sql := range map[string]string{
			"delete":     "DELETE FROM sales",
			"insert":     "INSERT INTO sales VALUES (99,'2026-04-01','north',1)",
			"update":     "UPDATE sales SET amount = 0",
			"drop":       "DROP TABLE sales",
			"truncate":   "TRUNCATE TABLE sales",
			"second one": "SELECT 1 AS x; DELETE FROM sales",
			"comment":    "/* looks like a read */ DELETE FROM sales",
			"create":     "CREATE TABLE evil (x int)",
		} {
			c := r.chart("w "+name, sql, dashboard.Table, dashboard.Mapping{})
			for _, preview := range []bool{false, true} {
				var err error
				if preview {
					_, err = r.svc.Preview(ctx, c, nil, 0, "")
				} else {
					_, err = r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID})
				}
				if code := errs.CodeOf(err); code != errs.ReadonlyBlocked && code != errs.InvalidArgument && code != errs.SyntaxError {
					t.Errorf("%s (preview %v): code %q, err %v", name, preview, code, err)
				}
			}
		}
		if r.b.dialect == domain.DialectPostgres {
			c := r.chart("cte write", "WITH gone AS (DELETE FROM sales RETURNING id) SELECT count(*) AS n FROM gone", dashboard.Number, dashboard.Mapping{Y: []string{"n"}})
			_, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID})
			wantCode(t, err, errs.ReadonlyBlocked)
		}
		if after := r.b.count(t, "sales"); after != before {
			t.Fatalf("a chart changed the data: %d rows before, %d after", before, after)
		}
	})
}

func TestVariablesAreBound(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		c := r.chart("filtered", "SELECT region, sum(amount) AS total FROM sales WHERE region = {{region}} AND amount >= {{min}} AND day BETWEEN {{range.from}} AND {{range.to}} GROUP BY region",
			dashboard.Bar, byRegion, func(c *dashboard.Chart) {
				c.Params = []dashboard.ParamDef{
					{Name: "region", Type: dashboard.ParamText, Default: "north"},
					{Name: "min", Type: dashboard.ParamNumber, Default: 0.0},
					{Name: "range", Type: dashboard.ParamDateRange, Default: map[string]any{"from": "2026-01-01", "to": "2026-12-31"}},
				}
			})
		run := func(p map[string]any) dashboard.Result {
			t.Helper()
			res, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Params: p, Refresh: true})
			if err != nil {
				t.Fatalf("params %v: %v", p, err)
			}
			return res
		}
		if res := run(nil); res.RowCount != 1 || res.Rows[0][1] != 63.5 { // defaults: north all year
			t.Fatalf("defaults: %v", res.Rows)
		}
		res := run(map[string]any{"region": "south", "min": 5.0, "range": map[string]any{"from": "2026-01-01", "to": "2026-02-28"}})
		if res.RowCount != 1 || res.Rows[0][1] != 45.25 {
			t.Fatalf("south, 5+, Jan-Feb: %v", res.Rows)
		}
		// The text is a value, never SQL.
		for _, evil := range []string{"x' OR '1'='1", "north'; DELETE FROM sales; --", `north" OR 1=1 --`, "north\\' OR 1=1 --"} {
			if res := run(map[string]any{"region": evil}); res.RowCount != 0 {
				t.Fatalf("%q matched %d rows", evil, res.RowCount)
			}
		}
		if n := r.b.count(t, "sales"); n != 10 {
			t.Fatalf("sales has %d rows", n)
		}
		// Different values keep different results.
		a := run(map[string]any{"region": "east"})
		b, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Params: map[string]any{"region": "east"}})
		if err != nil || !b.Cached || !b.AsOf.Equal(a.AsOf) {
			t.Fatalf("cached east: %+v %v", b, err)
		}
		if other, _ := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Params: map[string]any{"region": "south"}}); other.Cached {
			t.Fatal("south reused the east result")
		}
		// Bad values.
		for _, bad := range []map[string]any{
			{"min": "lots"}, {"region": 5.0}, {"range": map[string]any{"from": "2026-13-01", "to": "2026-12-31"}},
			{"range": map[string]any{"from": "2026-03-01", "to": "2026-01-01"}}, {"range": "2026"},
		} {
			_, err := r.svc.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Params: bad})
			wantCode(t, err, errs.InvalidArgument)
		}
	})
}

func TestMissingColumnsAreWarnings(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		c := r.chart("wrong", totals, dashboard.Bar, dashboard.Mapping{X: "region", Y: []string{"nope"}})
		res, err := r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID})
		if err != nil || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], `"nope"`) {
			t.Fatalf("%+v %v", res, err)
		}
	})
}

func TestConnectionGone(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		c := r.chart("orphan", totals, dashboard.Bar, byRegion)
		cn, err := r.app.Connections.Resolve(context.Background(), r.conn)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.app.Connections.Delete(context.Background(), cn.ID); err != nil {
			t.Fatal(err)
		}
		_, err = r.svc.Run(context.Background(), dashboard.RunRequest{ChartID: c.ID, Refresh: true})
		wantCode(t, err, errs.NotFound)
	})
}

// The builder previews before it knows the columns, so an unmapped chart previews; a half-mapped one is still an error.
func TestPreviewBeforeTheColumnsAreMapped(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		c := dashboard.Chart{Name: "unmapped", ConnectionID: domain.ConnectionID(r.conn), SQL: "SELECT region, sum(amount) AS total FROM sales GROUP BY region ORDER BY region", Type: dashboard.Bar}
		res, err := r.svc.Preview(ctx, c, nil, 0, "")
		if err != nil || res.RowCount == 0 || len(res.Columns) != 2 {
			t.Fatalf("unmapped preview: %+v, %v", res, err)
		}
		c.Mapping = dashboard.Mapping{X: "region"} // an X without a Y is a mistake worth saying
		_, err = r.svc.Preview(ctx, c, nil, 0, "")
		wantCode(t, err, errs.InvalidArgument)
	})
}
