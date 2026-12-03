package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/internal/app"
)

// DataEditService edits table data: rows are staged, previewed as exact SQL, then committed in one transaction.
// Everything goes through the Guard as the UI caller; the connection's mode decides (read-only never commits,
// ask needs confirm).
type DataEditService struct{ a *app.App }

// OpenEditRequest starts an edit. Give ExecutionID (a result that came from one table), or ConnectionID or
// SessionID with Table (and Schema), or with SQL (the SELECT the rows came from).
type OpenEditRequest struct {
	ExecutionID  domain.ExecutionID  `json:"executionId,omitempty"`
	SessionID    domain.SessionID    `json:"sessionId,omitempty"`
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Catalog      string              `json:"catalog,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	Table        string              `json:"table,omitempty"`
	SQL          string              `json:"sql,omitempty"`
}

// Open reads the table's columns and keys and starts an edit with nothing staged. The answer says which columns
// find a row (primary key, else a unique key over NOT NULL columns) or why update and delete are unavailable.
func (s *DataEditService) Open(ctx context.Context, req OpenEditRequest) (dataedit.Info, error) {
	return do(ctx, s.a, "DataEditService.Open", func(ctx context.Context) (dataedit.Info, error) {
		oq := dataedit.OpenRequest{Database: req.Catalog, Schema: req.Schema, Table: req.Table, SQL: req.SQL}
		switch {
		case req.ExecutionID != "":
			ex, err := s.a.Executions.Get(req.ExecutionID)
			if err != nil {
				return dataedit.Info{}, err
			}
			info := ex.Info()
			sess, err := s.a.Sessions.Get(info.SessionID)
			if err != nil {
				return dataedit.Info{}, err
			}
			si := sess.Info()
			oq.Connection, oq.Database, oq.Schema = string(si.ConnectionID), si.Catalog, si.Schema
			oq.Table, oq.SQL, oq.ResultColumns = "", info.SQL, info.Columns
			for _, c := range info.Columns { // an expression column is not a column of the table, and Open says so
				oq.Columns = append(oq.Columns, c.Name)
			}
		case req.SessionID != "":
			sess, err := s.a.Sessions.Get(req.SessionID)
			if err != nil {
				return dataedit.Info{}, err
			}
			si := sess.Info()
			oq.Connection = string(si.ConnectionID)
			if oq.Database == "" {
				oq.Database = si.Catalog
			}
			if oq.Schema == "" {
				oq.Schema = si.Schema
			}
		case req.ConnectionID != "":
			oq.Connection = string(req.ConnectionID)
		default:
			return dataedit.Info{}, errs.New(errs.InvalidArgument, "An execution, a session or a connection is required.").WithDetail("field: executionId")
		}
		return s.a.DataEdit.Open(ctx, oq)
	})
}

// EditIDRequest names one open edit.
type EditIDRequest struct {
	EditID string `json:"editId"`
}

// SetKeyRequest chooses the columns that find a row. AcceptRisk is needed when they are not a primary or unique key.
type SetKeyRequest struct {
	EditID     string   `json:"editId"`
	Columns    []string `json:"columns"`
	AcceptRisk bool     `json:"acceptRisk,omitempty"`
}

// SetKey picks the key columns (for a table without a key, or to override the default). Staged updates and
// deletes are dropped; staged inserts stay.
func (s *DataEditService) SetKey(ctx context.Context, req SetKeyRequest) (dataedit.Info, error) {
	return do(ctx, s.a, "DataEditService.SetKey", func(context.Context) (dataedit.Info, error) {
		return s.a.DataEdit.SetKey(req.EditID, req.Columns, req.AcceptRisk)
	})
}

// StageRequest adds changes. They are all checked first; if one is invalid none is staged.
type StageRequest struct {
	EditID  string            `json:"editId"`
	Changes []dataedit.Change `json:"changes"`
}

// Stage adds update, insert and delete changes to the edit. Nothing touches the database.
func (s *DataEditService) Stage(ctx context.Context, req StageRequest) (dataedit.Info, error) {
	return do(ctx, s.a, "DataEditService.Stage", func(context.Context) (dataedit.Info, error) {
		return s.a.DataEdit.Stage(req.EditID, req.Changes...)
	})
}

// UnstageRequest removes one staged change (0-based).
type UnstageRequest struct {
	EditID string `json:"editId"`
	Index  int    `json:"index"`
}

// Unstage removes one staged change; Revert in the grid.
func (s *DataEditService) Unstage(ctx context.Context, req UnstageRequest) (dataedit.Info, error) {
	return do(ctx, s.a, "DataEditService.Unstage", func(context.Context) (dataedit.Info, error) {
		return s.a.DataEdit.Unstage(req.EditID, req.Index)
	})
}

// Preview returns the exact SQL of every staged change with the values it binds, how many rows each update and
// delete matches right now, and what the Guard says about the whole edit.
func (s *DataEditService) Preview(ctx context.Context, req EditIDRequest) (dataedit.Preview, error) {
	return do(ctx, s.a, "DataEditService.Preview", func(ctx context.Context) (dataedit.Preview, error) {
		return s.a.DataEdit.Preview(ctx, req.EditID, guard.Caller{Type: guard.CallerUI})
	})
}

// CommitRequest writes the staged changes. Confirm is the explicit yes an `ask` connection needs.
type CommitRequest struct {
	EditID  string `json:"editId"`
	Confirm bool   `json:"confirm,omitempty"`
}

// CommitResponse is the outcome. When a statement failed the call still succeeds: Result.Committed is false,
// every row says what happened (rolled-back, failed, skipped) and Error says why. A refusal before anything ran
// (READONLY_BLOCKED, NEEDS_APPROVAL, a closed edit) is a failed call instead.
type CommitResponse struct {
	Result dataedit.CommitResult `json:"result"`
	Error  *app.ErrorBody        `json:"error,omitempty"`
}

// Commit writes everything in one transaction, or nothing. Progress is sent as dataedit.progress.
func (s *DataEditService) Commit(ctx context.Context, req CommitRequest) (CommitResponse, error) {
	return do(ctx, s.a, "DataEditService.Commit", func(ctx context.Context) (CommitResponse, error) {
		res, err := s.a.DataEdit.Commit(ctx, dataedit.CommitRequest{EditID: req.EditID, Caller: guard.Caller{Type: guard.CallerUI}, Confirm: req.Confirm,
			Progress: func(done, total int) {
				s.a.Bus.Publish(app.DataEditProgressEvent{EditID: req.EditID, Done: done, Total: total})
			}})
		if err != nil && len(res.Rows) > 0 { // it ran and was undone: the rows explain
			body := app.ToErrorBody(err, "")
			return CommitResponse{Result: res, Error: &body}, nil
		}
		return CommitResponse{Result: res}, err
	})
}

// Discard drops an edit and everything staged in it.
func (s *DataEditService) Discard(ctx context.Context, req EditIDRequest) (Empty, error) {
	return do(ctx, s.a, "DataEditService.Discard", func(context.Context) (Empty, error) {
		s.a.DataEdit.Discard(req.EditID)
		return Empty{}, nil
	})
}

// CopyAsRequest copies rows of a result in a format: insert, update, delete, in, csv, tsv, json, markdown or
// values. Rows are absolute row numbers of the result (contiguous or not, at most 5,000). Columns, when set,
// keep only those columns, in that order. Table names the table for SQL formats when the result does not.
type CopyAsRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Format      dataedit.Format    `json:"format"`
	Rows        []int              `json:"rows"`
	Columns     []string           `json:"columns,omitempty"`
	KeyColumns  []string           `json:"keyColumns,omitempty"`
	Table       string             `json:"table,omitempty"`
	Schema      string             `json:"schema,omitempty"`
	NoHeader    bool               `json:"noHeader,omitempty"`
}

// CopyAsResponse holds the text to put on the clipboard.
type CopyAsResponse struct {
	Text string `json:"text"`
}

const maxCopyRows = 5000

// CopyAs writes the selected rows as text with the database's own quoting, NULL kept apart from the empty string.
func (s *DataEditService) CopyAs(ctx context.Context, req CopyAsRequest) (CopyAsResponse, error) {
	return do(ctx, s.a, "DataEditService.CopyAs", func(ctx context.Context) (CopyAsResponse, error) {
		if len(req.Rows) == 0 || len(req.Rows) > maxCopyRows {
			return CopyAsResponse{}, errs.Newf(errs.InvalidArgument, "Select between 1 and %d rows.", maxCopyRows).WithDetail("field: rows")
		}
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return CopyAsResponse{}, err
		}
		info := ex.Info()
		sess, err := s.a.Sessions.Get(info.SessionID)
		if err != nil {
			return CopyAsResponse{}, err
		}
		c, err := s.a.Connections.Get(ctx, sess.Info().ConnectionID)
		if err != nil {
			return CopyAsResponse{}, err
		}
		d, err := s.a.Connections.Dialect(c)
		if err != nil {
			return CopyAsResponse{}, err
		}
		lo, hi := req.Rows[0], req.Rows[0]
		for _, r := range req.Rows {
			lo, hi = min(lo, r), max(hi, r)
		}
		if lo < 0 || hi-lo >= 20*maxCopyRows {
			return CopyAsResponse{}, errs.New(errs.InvalidArgument, "The selected rows are too far apart to copy at once.").WithDetail("field: rows")
		}
		page, err := ex.Fetch(ctx, lo, hi-lo+1)
		if err != nil {
			return CopyAsResponse{}, err
		}
		sqlFormat := req.Format == dataedit.FormatInsert || req.Format == dataedit.FormatUpdate || req.Format == dataedit.FormatDelete || req.Format == dataedit.FormatIn
		pick := make([]int, 0, len(info.Columns))
		names := make([]string, 0, len(info.Columns))
		want := req.Columns
		if len(want) == 0 {
			for _, col := range info.Columns {
				want = append(want, col.Name)
			}
		}
		for _, w := range want {
			found := -1
			for i, col := range info.Columns {
				if col.Name == w {
					found = i
					break
				}
			}
			if found < 0 {
				return CopyAsResponse{}, errs.Newf(errs.InvalidArgument, "The result has no column %q.", w).WithDetail("field: columns")
			}
			pick = append(pick, found)
			if src := info.Columns[found].SourceName; src != "" && sqlFormat { // the table's name for a column renamed with AS
				w = src
			}
			names = append(names, w)
		}
		out := make([]domain.Row, 0, len(req.Rows))
		for _, r := range req.Rows {
			i := r - page.FirstRow
			if i < 0 || i >= len(page.Rows) {
				return CopyAsResponse{}, errs.Newf(errs.InvalidArgument, "Row %d is not available (the result holds rows %d to %d).", r, page.FirstRow, page.FirstRow+len(page.Rows)-1).WithDetail("field: rows")
			}
			row := make(domain.Row, len(pick))
			for j, p := range pick {
				row[j] = page.Rows[i][p]
			}
			out = append(out, row)
		}
		table := domain.ObjectRef{Name: req.Table, Schema: req.Schema, Kind: domain.KindTable}
		for _, col := range info.Columns {
			if col.Table != "" && req.Table == "" {
				table = domain.ObjectRef{Schema: col.Schema, Name: col.Table, Kind: domain.KindTable}
			}
		}
		text, err := dataedit.CopyAs(dataedit.CopyRequest{Format: req.Format, Dialect: d, Table: table, Columns: names, Rows: out, KeyColumns: req.KeyColumns, NoHeader: req.NoHeader})
		return CopyAsResponse{Text: text}, err
	})
}
