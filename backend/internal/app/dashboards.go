package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/store"
)

// newDashboards builds the chart service. Its AI helper is the ai package's make_chart intent.
func newDashboards(connections *conn.Service, db *store.DB, a *ai.Service, ids domain.IDGenerator) *dashboard.Service {
	return dashboard.New(connections, db.Dashboards(), ids, time.Now).WithAsker(chartAsker{ai: a})
}

// chartAsker asks the model for a chart. Column names and kinds always go; the sample rows go through ai.ResultSample,
// which the connection's AI policy lets through only when it allows result samples.
type chartAsker struct{ ai *ai.Service }

func (c chartAsker) AskChart(ctx context.Context, req dashboard.SuggestRequest) (dashboard.RawSuggestion, error) {
	var b strings.Builder
	b.WriteString("Suggest the best chart for a query result with these columns:\n")
	sample := &ai.ResultSample{}
	for _, col := range req.Columns {
		fmt.Fprintf(&b, "- %s (%s)\n", col.Name, col.Kind)
		sample.Columns = append(sample.Columns, col.Name)
	}
	if req.Hint != "" {
		b.WriteString("\nThe user wants: " + req.Hint + "\n")
	}
	for _, row := range req.Rows[:min(len(req.Rows), 20)] {
		cells := make([]string, len(row))
		for i, v := range row {
			cells[i] = fmt.Sprint(v)
		}
		sample.Rows = append(sample.Rows, cells)
	}
	res, err := c.ai.Ask(ctx, ai.SendRequest{
		ProviderID: req.ProviderID, Model: req.Model, Connection: req.Connection, Intent: ai.IntentChart,
		Text: b.String(), EditorSQL: req.SQL, Result: sample, Mode: ai.ModeChat,
	}, nil)
	if err != nil {
		return dashboard.RawSuggestion{}, err
	}
	if res.Chart == nil {
		return dashboard.RawSuggestion{}, errs.New(errs.AIProviderError, "The model did not answer with a chart.").WithHint("Ask again, or build the chart by hand.")
	}
	return dashboard.RawSuggestion{Title: res.Chart.Title, Type: res.Chart.Type, X: res.Chart.X, Y: res.Chart.Y, SQL: res.Chart.SQL}, nil
}
