package dashboard_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/errs"
)

// fakeAsker returns what a model might say. It counts calls so a test can see nothing else happened.
type fakeAsker struct {
	answer dashboard.RawSuggestion
	err    error
	calls  atomic.Int32
	got    dashboard.SuggestRequest
}

func (f *fakeAsker) AskChart(_ context.Context, req dashboard.SuggestRequest) (dashboard.RawSuggestion, error) {
	f.calls.Add(1)
	f.got = req
	return f.answer, f.err
}

func TestSuggestIsCheckedAndNeverRun(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		ctx := context.Background()
		fake := &fakeAsker{}
		svc := r.svc.WithAsker(fake)
		cols := []dashboard.Column{{Name: "region", Kind: "text"}, {Name: "total", Kind: "decimal"}}
		req := dashboard.SuggestRequest{ProviderID: "p", Connection: r.conn, SQL: totals, Columns: cols, Rows: [][]any{{"east", 17.0}}, Hint: "by region"}
		ask := func(a dashboard.RawSuggestion) (dashboard.Suggestion, error) {
			fake.answer = a
			return svc.Suggest(ctx, req)
		}

		// A good answer for the user's own query: names are matched ignoring case and become the real ones.
		s, err := ask(dashboard.RawSuggestion{Title: "Totals", Type: "BAR", X: "REGION", Y: []string{"Total"}, SQL: totals})
		if err != nil || s.Type != dashboard.Bar || s.Mapping.X != "region" || s.Mapping.Y[0] != "total" || s.SQL != "" || s.Name != "Totals" {
			t.Fatalf("good answer: %+v %v", s, err)
		}
		// A pie keeps one value; a table keeps no mapping.
		if s, err = ask(dashboard.RawSuggestion{Type: "pie", X: "region", Y: []string{"total", "total"}, SQL: totals}); err != nil || len(s.Mapping.Y) != 1 {
			t.Fatalf("pie: %+v %v", s, err)
		}
		if s, err = ask(dashboard.RawSuggestion{Type: "table", SQL: totals}); err != nil || s.Mapping.X != "" {
			t.Fatalf("table: %+v %v", s, err)
		}
		// Columns the result does not have are refused when the query is the user's own.
		_, err = ask(dashboard.RawSuggestion{Type: "bar", X: "region", Y: []string{"revenue"}, SQL: totals})
		wantCode(t, err, errs.AIProviderError)
		// An unknown type, and a mapping that does not fit the type, are refused.
		_, err = ask(dashboard.RawSuggestion{Type: "radar", X: "region", Y: []string{"total"}, SQL: totals})
		wantCode(t, err, errs.AIProviderError)
		_, err = ask(dashboard.RawSuggestion{Type: "heatmap", X: "region", Y: []string{"total"}, SQL: totals})
		wantCode(t, err, errs.AIProviderError)

		// A different query is a proposal: kept when it is one read, with a note that says to read it.
		s, err = ask(dashboard.RawSuggestion{Type: "line", X: "month", Y: []string{"revenue"}, SQL: "SELECT day AS month, amount AS revenue FROM sales"})
		if err != nil || s.SQL == "" || s.Mapping.X != "month" || len(s.Notes) != 1 {
			t.Fatalf("proposal: %+v %v", s, err)
		}
		// A write (or several statements) in the proposal is dropped, and the columns must then fit the user's result.
		before := r.b.count(t, "sales")
		for _, evil := range []string{"DELETE FROM sales", "SELECT 1; DROP TABLE sales", "UPDATE sales SET amount = 0 RETURNING region, amount"} {
			s, err = ask(dashboard.RawSuggestion{Type: "bar", X: "region", Y: []string{"total"}, SQL: evil})
			if err != nil || s.SQL != "" || len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "dropped") {
				t.Fatalf("%q: %+v %v", evil, s, err)
			}
			_, err = ask(dashboard.RawSuggestion{Type: "bar", X: "x", Y: []string{"y"}, SQL: evil})
			wantCode(t, err, errs.AIProviderError)
		}
		if after := r.b.count(t, "sales"); after != before {
			t.Fatalf("a suggestion changed the data: %d -> %d", before, after)
		}
		// What went to the asker.
		if fake.got.Hint != "by region" || len(fake.got.Columns) != 2 || fake.got.Connection != r.conn {
			t.Fatalf("request: %+v", fake.got)
		}
		// No columns, no AI, an AI error.
		req2 := req
		req2.Columns = nil
		_, err = svc.Suggest(ctx, req2)
		wantCode(t, err, errs.InvalidArgument)
		fake.err = errs.New(errs.AIRateLimited, "slow down")
		_, err = ask(dashboard.RawSuggestion{})
		wantCode(t, err, errs.AIRateLimited)
	})
}

func TestSuggestWithoutAI(t *testing.T) {
	each(t, func(t *testing.T, r *rig) {
		_, err := r.svc.WithAsker(nil).Suggest(context.Background(), dashboard.SuggestRequest{Connection: r.conn, Columns: []dashboard.Column{{Name: "a"}}})
		wantCode(t, err, errs.NotSupported)
	})
}
