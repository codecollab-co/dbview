package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
	"github.com/codecollab-co/dbview/internal/app"
)

// TestDataService fills a table with made-up rows. Generate writes, so it obeys the connection's access mode and
// needs `approved: true` on an "ask" connection; Preview writes nothing.
type TestDataService struct{ a *app.App }

// GenerateRequest asks for rows in one table. The same seed gives the same rows.
type GenerateRequest struct {
	ConnectionID domain.ConnectionID   `json:"connectionId"`
	Database     string                `json:"database,omitempty"`
	Schema       string                `json:"schema,omitempty"`
	Table        string                `json:"table"`
	Rows         int64                 `json:"rows"` // 1 to 1000000
	Seed         int64                 `json:"seed,omitempty"`
	NullRatio    *float64              `json:"nullRatio,omitempty"`
	Columns      []testdata.ColumnRule `json:"columns,omitempty"`
	Approved     bool                  `json:"approved,omitempty"`
}

func (r GenerateRequest) spec() testdata.Spec {
	seed := r.Seed
	if seed == 0 {
		seed = 1
	}
	return testdata.Spec{Connection: r.ConnectionID, Database: r.Database, Schema: r.Schema, Table: r.Table, Rows: r.Rows, Seed: seed,
		NullRatio: r.NullRatio, Columns: r.Columns, Approved: r.Approved, Caller: guard.CallerUI}
}

// Preview plans the run and returns the first 20 rows exactly as Generate would write them.
func (s *TestDataService) Preview(ctx context.Context, req GenerateRequest) (testdata.Preview, error) {
	return do(ctx, s.a, "TestDataService.Preview", func(ctx context.Context) (testdata.Preview, error) {
		return s.a.TestData.Preview(ctx, req.spec())
	})
}

// Generate plans the run, checks the connection may be written to and queues a task (kind testdata).
func (s *TestDataService) Generate(ctx context.Context, req GenerateRequest) (task.Task, error) {
	return do(ctx, s.a, "TestDataService.Generate", func(ctx context.Context) (task.Task, error) {
		return s.a.TestData.Start(ctx, req.spec())
	})
}
