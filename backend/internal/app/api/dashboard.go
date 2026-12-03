package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/internal/app"
)

// DashboardService keeps charts and dashboards and runs charts. A chart is a saved SELECT bound to a connection with a
// chart type and a column mapping; a dashboard is a grid of chart and text tiles. Every run goes through the Guard as
// a read on a read-only session, with a row cap, a time cap and cancel.
type DashboardService struct{ a *app.App }

// ChartListResponse lists charts ordered by name.
type ChartListResponse struct {
	Items []dashboard.Chart `json:"items"`
}

// ListCharts returns every saved chart.
func (s *DashboardService) ListCharts(ctx context.Context, _ Empty) (ChartListResponse, error) {
	return do(ctx, s.a, "DashboardService.ListCharts", func(ctx context.Context) (ChartListResponse, error) {
		list, err := s.a.Dashboards.ListCharts(ctx)
		return ChartListResponse{Items: nonNil(list)}, err
	})
}

// DashboardRefRequest names a chart or dashboard by id or by name.
type DashboardRefRequest struct {
	ID string `json:"id"`
}

// GetChart returns one chart (NOT_FOUND for an unknown id or name).
func (s *DashboardService) GetChart(ctx context.Context, req DashboardRefRequest) (dashboard.Chart, error) {
	return do(ctx, s.a, "DashboardService.GetChart", func(ctx context.Context) (dashboard.Chart, error) {
		return s.a.Dashboards.FindChart(ctx, req.ID)
	})
}

// SaveChartRequest creates a chart (empty chart.id) or replaces one. chart.connectionId may be a connection id or name.
type SaveChartRequest struct {
	Chart dashboard.Chart `json:"chart"`
}

// SaveChart validates and stores a chart and forgets its kept results. A name already used is CONFLICT.
func (s *DashboardService) SaveChart(ctx context.Context, req SaveChartRequest) (dashboard.Chart, error) {
	return do(ctx, s.a, "DashboardService.SaveChart", func(ctx context.Context) (dashboard.Chart, error) {
		return s.a.Dashboards.SaveChart(ctx, req.Chart)
	})
}

// DeleteChart removes a chart, its kept results and its tiles on every dashboard.
func (s *DashboardService) DeleteChart(ctx context.Context, req DashboardRefRequest) (Empty, error) {
	return do(ctx, s.a, "DashboardService.DeleteChart", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Dashboards.DeleteChart(ctx, req.ID)
	})
}

// DashboardListResponse lists dashboards ordered by name.
type DashboardListResponse struct {
	Items []dashboard.Dashboard `json:"items"`
}

// ListDashboards returns every saved dashboard.
func (s *DashboardService) ListDashboards(ctx context.Context, _ Empty) (DashboardListResponse, error) {
	return do(ctx, s.a, "DashboardService.ListDashboards", func(ctx context.Context) (DashboardListResponse, error) {
		list, err := s.a.Dashboards.ListDashboards(ctx)
		return DashboardListResponse{Items: nonNil(list)}, err
	})
}

// GetDashboard returns one dashboard (NOT_FOUND for an unknown id or name).
func (s *DashboardService) GetDashboard(ctx context.Context, req DashboardRefRequest) (dashboard.Dashboard, error) {
	return do(ctx, s.a, "DashboardService.GetDashboard", func(ctx context.Context) (dashboard.Dashboard, error) {
		return s.a.Dashboards.FindDashboard(ctx, req.ID)
	})
}

// SaveDashboardRequest creates a dashboard (empty dashboard.id) or replaces one.
type SaveDashboardRequest struct {
	Dashboard dashboard.Dashboard `json:"dashboard"`
}

// SaveDashboard validates and stores a dashboard. Every chart tile must name an existing chart. A name already used is CONFLICT.
func (s *DashboardService) SaveDashboard(ctx context.Context, req SaveDashboardRequest) (dashboard.Dashboard, error) {
	return do(ctx, s.a, "DashboardService.SaveDashboard", func(ctx context.Context) (dashboard.Dashboard, error) {
		return s.a.Dashboards.SaveDashboard(ctx, req.Dashboard)
	})
}

// DeleteDashboard removes a dashboard; its charts stay.
func (s *DashboardService) DeleteDashboard(ctx context.Context, req DashboardRefRequest) (Empty, error) {
	return do(ctx, s.a, "DashboardService.DeleteDashboard", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Dashboards.DeleteDashboard(ctx, req.ID)
	})
}

// RunChartRequest runs a saved chart. Params holds values by variable name (a string, a number, a bool, or
// {"from","to"} for a date range); a missing value uses the variable's default. Without refresh, a kept result for
// the same values is returned (cached true, asOf says when it was read); with refresh the database is read again.
type RunChartRequest struct {
	ChartID  string         `json:"chartId"`
	Params   map[string]any `json:"params,omitempty"`
	Refresh  bool           `json:"refresh,omitempty"`
	RowLimit int            `json:"rowLimit,omitempty"` // 0: the chart's own cap (default 5000, at most 50000)
	RunID    string         `json:"runId,omitempty"`    // lets CancelRun stop this call
}

// RunChart returns the rows of a chart. Errors: READONLY_BLOCKED when the SQL is not a single read statement,
// TIMEOUT after the chart's time cap (default 30 s), CANCELLED after CancelRun, INVALID_ARGUMENT for a bad value.
func (s *DashboardService) RunChart(ctx context.Context, req RunChartRequest) (dashboard.Result, error) {
	return do(ctx, s.a, "DashboardService.RunChart", func(ctx context.Context) (dashboard.Result, error) {
		return s.a.Dashboards.Run(ctx, dashboard.RunRequest{ChartID: req.ChartID, Params: req.Params, Refresh: req.Refresh, RowLimit: req.RowLimit, RunID: req.RunID})
	})
}

// PreviewChartRequest runs a chart that is not saved (the builder's Run button). Nothing is kept.
type PreviewChartRequest struct {
	Chart    dashboard.Chart `json:"chart"`
	Params   map[string]any  `json:"params,omitempty"`
	RowLimit int             `json:"rowLimit,omitempty"`
	RunID    string          `json:"runId,omitempty"`
}

// PreviewChart runs the chart as written, with the same Guard, caps and cancel as RunChart.
func (s *DashboardService) PreviewChart(ctx context.Context, req PreviewChartRequest) (dashboard.Result, error) {
	return do(ctx, s.a, "DashboardService.PreviewChart", func(ctx context.Context) (dashboard.Result, error) {
		return s.a.Dashboards.Preview(ctx, req.Chart, req.Params, req.RowLimit, req.RunID)
	})
}

// CancelRunRequest names the run to stop.
type CancelRunRequest struct {
	RunID string `json:"runId"`
}

// CancelRun stops a RunChart or PreviewChart call that was started with that runId. An unknown id is fine.
func (s *DashboardService) CancelRun(ctx context.Context, req CancelRunRequest) (Empty, error) {
	return do(ctx, s.a, "DashboardService.CancelRun", func(_ context.Context) (Empty, error) {
		s.a.Dashboards.Cancel(req.RunID)
		return Empty{}, nil
	})
}

// ExportDashboard returns the file of a dashboard (by id or name) with the charts its tiles use. The file names
// connections by name and holds no credentials.
func (s *DashboardService) ExportDashboard(ctx context.Context, req DashboardRefRequest) (dashboard.Export, error) {
	return do(ctx, s.a, "DashboardService.ExportDashboard", func(ctx context.Context) (dashboard.Export, error) {
		return s.a.Dashboards.Export(ctx, req.ID)
	})
}

// ImportDashboardRequest imports an exported file (its JSON text). Connections maps a connection name in the file to
// a local connection (name or id); an unmapped name is looked up as it is. DryRun checks the file and reports
// needsConnections without saving.
type ImportDashboardRequest struct {
	JSON        string            `json:"json"`
	Connections map[string]string `json:"connections,omitempty"`
	Name        string            `json:"name,omitempty"`
	DryRun      bool              `json:"dryRun,omitempty"`
}

// ImportDashboard creates the dashboard and its charts. A repeated chart or dashboard name gets " (2)".
func (s *DashboardService) ImportDashboard(ctx context.Context, req ImportDashboardRequest) (dashboard.ImportResult, error) {
	return do(ctx, s.a, "DashboardService.ImportDashboard", func(ctx context.Context) (dashboard.ImportResult, error) {
		return s.a.Dashboards.Import(ctx, []byte(req.JSON), dashboard.ImportOptions{Connections: req.Connections, Name: req.Name, DryRun: req.DryRun})
	})
}

// SuggestChartRequest asks the AI for a chart for a result: its columns and a few rows. The rows reach the model only
// when the connection's AI policy allows result samples.
type SuggestChartRequest struct {
	ProviderID string             `json:"providerId"`
	Model      string             `json:"model,omitempty"`
	Connection string             `json:"connection"`
	SQL        string             `json:"sql,omitempty"`
	Columns    []dashboard.Column `json:"columns"`
	Rows       [][]any            `json:"rows,omitempty"`
	Hint       string             `json:"hint,omitempty"`
}

// SuggestChart returns a checked proposal (type, mapping, maybe a replacement query). It runs nothing: the proposal
// runs only when the user accepts it, through PreviewChart and the Guard.
func (s *DashboardService) SuggestChart(ctx context.Context, req SuggestChartRequest) (dashboard.Suggestion, error) {
	return do(ctx, s.a, "DashboardService.SuggestChart", func(ctx context.Context) (dashboard.Suggestion, error) {
		return s.a.Dashboards.Suggest(ctx, dashboard.SuggestRequest{ProviderID: req.ProviderID, Model: req.Model, Connection: req.Connection,
			SQL: req.SQL, Columns: req.Columns, Rows: req.Rows, Hint: req.Hint})
	})
}
