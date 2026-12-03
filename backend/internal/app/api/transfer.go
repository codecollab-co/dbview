package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/internal/app"
)

// TransferService starts exports, imports and SQL file runs. Each returns a task at once; follow it with the task.*
// events or TaskService. Imports and SQL files write, so they obey the connection's access mode and need
// `approved: true` on an "ask" connection.
type TransferService struct{ a *app.App }

// ExportRequest exports a table, a view or one SELECT to a file.
type ExportRequest struct {
	ConnectionID domain.ConnectionID    `json:"connectionId"`
	Database     string                 `json:"database,omitempty"`
	Schema       string                 `json:"schema,omitempty"`
	Table        string                 `json:"table,omitempty"` // a table or view; or SQL, not both
	SQL          string                 `json:"sql,omitempty"`
	Format       transfer.Format        `json:"format"` // csv, tsv, json, jsonl, sql, markdown, xlsx
	Path         string                 `json:"path"`
	Options      transfer.ExportOptions `json:"options"`
}

// StartExport queues an export.
func (s *TransferService) StartExport(ctx context.Context, req ExportRequest) (task.Task, error) {
	return do(ctx, s.a, "TransferService.StartExport", func(ctx context.Context) (task.Task, error) {
		return s.a.Transfer.StartExport(ctx, transfer.ExportSpec{Connection: req.ConnectionID, Database: req.Database, Schema: req.Schema,
			Table: req.Table, SQL: req.SQL, Format: req.Format, Path: req.Path, Options: req.Options, Caller: guard.CallerUI})
	})
}

// ImportRequest loads a file into a table.
type ImportRequest struct {
	ConnectionID domain.ConnectionID  `json:"connectionId"`
	Database     string               `json:"database,omitempty"`
	Schema       string               `json:"schema,omitempty"`
	Table        string               `json:"table"`
	Create       bool                 `json:"create,omitempty"`
	NewColumns   []transfer.NewColumn `json:"newColumns,omitempty"`
	Path         string               `json:"path"`
	Format       transfer.Format      `json:"format,omitempty"` // default: from the file name
	Read         transfer.ReadOptions `json:"read"`
	Mapping      []transfer.ColumnMap `json:"mapping,omitempty"`
	Policy       string               `json:"policy,omitempty"` // error (default), skip, update, replace
	Keys         []string             `json:"keys,omitempty"`
	OnError      string               `json:"onError,omitempty"` // stop (default) or skip
	Bulk         bool                 `json:"bulk,omitempty"`
	BatchSize    int                  `json:"batchSize,omitempty"`
	DryRun       bool                 `json:"dryRun,omitempty"`
	RejectsPath  string               `json:"rejectsPath,omitempty"`
	Approved     bool                 `json:"approved,omitempty"`
}

// StartImport queues an import.
func (s *TransferService) StartImport(ctx context.Context, req ImportRequest) (task.Task, error) {
	return do(ctx, s.a, "TransferService.StartImport", func(ctx context.Context) (task.Task, error) {
		return s.a.Transfer.StartImport(ctx, transfer.ImportSpec{Connection: req.ConnectionID, Database: req.Database, Schema: req.Schema,
			Table: req.Table, Create: req.Create, NewColumns: req.NewColumns, Path: req.Path, Format: req.Format, Read: req.Read,
			Mapping: req.Mapping, Policy: req.Policy, Keys: req.Keys, OnError: req.OnError, Bulk: req.Bulk, BatchSize: req.BatchSize,
			DryRun: req.DryRun, RejectsPath: req.RejectsPath, Approved: req.Approved, Caller: guard.CallerUI})
	})
}

// PreviewImportRequest looks at a file; with a connection and table it also proposes the column mapping.
type PreviewImportRequest struct {
	Path         string               `json:"path"`
	Format       transfer.Format      `json:"format,omitempty"`
	Read         transfer.ReadOptions `json:"read"`
	Rows         int                  `json:"rows,omitempty"` // sample rows, default 20, most 200
	ConnectionID domain.ConnectionID  `json:"connectionId,omitempty"`
	Database     string               `json:"database,omitempty"`
	Schema       string               `json:"schema,omitempty"`
	Table        string               `json:"table,omitempty"`
	Mapping      []transfer.ColumnMap `json:"mapping,omitempty"`
}

// PreviewImport describes an import file without writing anything.
func (s *TransferService) PreviewImport(ctx context.Context, req PreviewImportRequest) (transfer.Preview, error) {
	return do(ctx, s.a, "TransferService.PreviewImport", func(ctx context.Context) (transfer.Preview, error) {
		return s.a.Transfer.PreviewImport(ctx, transfer.PreviewRequest{Path: req.Path, Format: req.Format, Read: req.Read, Rows: req.Rows,
			Connection: string(req.ConnectionID), Database: req.Database, Schema: req.Schema, Table: req.Table, Mapping: req.Mapping})
	})
}

// RunFileRequest runs a file of SQL statements.
type RunFileRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	Path         string              `json:"path"`
	OnError      string              `json:"onError,omitempty"` // stop (default) or continue
	Transaction  bool                `json:"transaction,omitempty"`
	Approved     bool                `json:"approved,omitempty"`
}

// StartRunFile queues a SQL file. The Guard checks every statement when it is reached.
func (s *TransferService) StartRunFile(ctx context.Context, req RunFileRequest) (task.Task, error) {
	return do(ctx, s.a, "TransferService.StartRunFile", func(ctx context.Context) (task.Task, error) {
		return s.a.Transfer.StartRunFile(ctx, transfer.RunFileSpec{Connection: req.ConnectionID, Database: req.Database, Schema: req.Schema,
			Path: req.Path, OnError: req.OnError, Transaction: req.Transaction, Approved: req.Approved, Caller: guard.CallerUI})
	})
}
