package query_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/internal/testkit"
)

func TestCountWrapsOneSelect(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	w.drv.Results["SELECT COUNT(*) FROM (SELECT n\n) AS _dbview_count"] = testkit.Result{
		Columns: []domain.Column{{Position: 1, Name: "count", Kind: domain.CellInt}}, Rows: []domain.Row{{domain.Int(42)}},
	}
	got, err := w.svc.Count(context.Background(), query.CountRequest{Connection: "db", SQL: "SELECT n;", Caller: guard.Caller{Type: guard.CallerCLI}})
	if err != nil || got.Count != 42 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCountRules(t *testing.T) {
	w := newWorld(t, domain.ModeAsk)
	ctx := context.Background()
	cli := guard.Caller{Type: guard.CallerCLI}
	for name, sql := range map[string]string{"two statements": "SELECT n; SELECT n", "a write": "INSERT INTO t", "nothing": "  "} {
		if _, err := w.svc.Count(ctx, query.CountRequest{Connection: "db", SQL: sql, Caller: cli}); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := w.svc.Count(ctx, query.CountRequest{Connection: "ghost", SQL: "SELECT n", Caller: cli}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown connection: %v", err)
	}
	if got := w.drv.Executed(); len(got) != 0 {
		t.Errorf("nothing should have run, got %v", got)
	}
}

func TestExplainPrefixesByDialectAndGuardsAnalyze(t *testing.T) {
	w := newWorld(t, domain.ModeAsk)
	ctx := context.Background()
	cli := guard.Caller{Type: guard.CallerCLI}
	plan := testkit.Result{Columns: []domain.Column{{Position: 1, Name: "QUERY PLAN", Kind: domain.CellText}}, Rows: []domain.Row{{domain.Text("Seq Scan on t")}}}
	w.drv.Results["EXPLAIN SELECT n"] = plan
	w.drv.Results["EXPLAIN (ANALYZE) SELECT n"] = plan
	w.drv.Results["EXPLAIN (ANALYZE) INSERT INTO t"] = testkit.Result{WritesData: true}

	got, err := w.svc.Explain(ctx, query.ExplainRequest{Connection: "db", SQL: "SELECT n", Caller: cli})
	if err != nil || got.Analyze || got.Statement.Rows[0][0].String() != "Seq Scan on t" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := w.svc.Explain(ctx, query.ExplainRequest{Connection: "db", SQL: "SELECT n", Analyze: true, Caller: cli}); err != nil {
		t.Fatal(err)
	}
	// EXPLAIN ANALYZE of a write runs the write, so it needs the approval the write needs.
	_, err = w.svc.Explain(ctx, query.ExplainRequest{Connection: "db", SQL: "INSERT INTO t", Analyze: true, Caller: cli})
	if errs.CodeOf(err) != errs.NeedsApproval {
		t.Fatalf("analyze of a write without approval: %v", err)
	}
	if _, err = w.svc.Explain(ctx, query.ExplainRequest{Connection: "db", SQL: "INSERT INTO t", Analyze: true, Caller: cli, Approved: true}); err != nil {
		t.Fatal(err)
	}
}
