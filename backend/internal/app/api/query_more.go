package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/internal/app"
)

var uiCaller = guard.Caller{Type: guard.CallerUI}

// CountRowsRequest counts the rows of a result's statement. It runs on its own session, so paging is never held up.
type CountRowsRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	// Mode is auto (default: exact up to CapRows, then an estimate), exact or estimate.
	Mode    string `json:"mode,omitempty"`
	CapRows int64  `json:"capRows,omitempty"`
	// CountID lets CancelCount stop this call; the caller picks any text up to 100 characters.
	CountID   string `json:"countId,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

// CountRowsResponse is the total and how far to trust it: Precision is exact, estimate or atLeast.
type CountRowsResponse struct {
	Count      int64  `json:"count"`
	Precision  string `json:"precision"`
	DurationMs int64  `json:"durationMs"`
	PageSize   int    `json:"pageSize"`
	LastPage   int    `json:"lastPage"` // the page to jump to; 1 when the result is empty
}

// CountRows returns the total number of rows of a result.
func (s *QueryService) CountRows(ctx context.Context, req CountRowsRequest) (CountRowsResponse, error) {
	return do(ctx, s.a, "QueryService.CountRows", func(ctx context.Context) (CountRowsResponse, error) {
		if len(req.CountID) > 100 || req.TimeoutMs < 0 {
			return CountRowsResponse{}, errs.New(errs.InvalidArgument, "The count id is too long or the timeout is negative.").WithDetail("field: countId")
		}
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return CountRowsResponse{}, err
		}
		c, catalog, schema, sql := ex.Origin()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if req.CountID != "" {
			s.mu.Lock()
			if s.counts == nil {
				s.counts = map[string]context.CancelFunc{}
			}
			s.counts[req.CountID] = cancel
			s.mu.Unlock()
			defer func() { s.mu.Lock(); delete(s.counts, req.CountID); s.mu.Unlock() }()
		}
		res, err := s.a.Query.CountRows(ctx, query.CountRowsRequest{
			Connection: string(c.ID), Database: catalog, Schema: schema, SQL: sql, Caller: uiCaller,
			Mode: req.Mode, CapRows: req.CapRows, Timeout: time.Duration(req.TimeoutMs) * time.Millisecond,
		})
		if err != nil {
			return CountRowsResponse{}, err
		}
		size := ex.PageSize()
		return CountRowsResponse{Count: res.Count, Precision: res.Precision, DurationMs: res.DurationMs, PageSize: size,
			LastPage: max(1, int((res.Count+int64(size)-1)/int64(size)))}, nil
	})
}

// CancelCountRequest names a CountRows call by its countId.
type CancelCountRequest struct {
	CountID string `json:"countId"`
}

// CancelCount stops a running CountRows on the server. An unknown or finished count is not an error.
func (s *QueryService) CancelCount(ctx context.Context, req CancelCountRequest) (Empty, error) {
	return do(ctx, s.a, "QueryService.CancelCount", func(context.Context) (Empty, error) {
		s.mu.Lock()
		cancel := s.counts[req.CountID]
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return Empty{}, nil
	})
}

// maxCellMemory is the largest cell GetCellValue returns inline; a larger one goes to a file.
const maxCellMemory = 16 << 20

// GetCellValueRequest asks for the whole value of one cell. Row is the absolute row number (as in FetchPage).
type GetCellValueRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Row         int                `json:"row"`
	Col         int                `json:"col"`
	// Sink is memory (default: the value comes back in the answer, up to 16 MiB) or file (written to Path).
	Sink string `json:"sink,omitempty"`
	// Path is the file to create for the file sink: absolute, in a folder that exists, and not yet there.
	Path string `json:"path,omitempty"`
}

// GetCellValueResponse is the full value. For a bytes cell Text is the \x hex form. With the file sink Text is empty
// and Path is the file written.
type GetCellValueResponse struct {
	Kind   string `json:"kind"`
	Text   string `json:"text,omitempty"`
	Size   int64  `json:"size"`
	Path   string `json:"path,omitempty"`
	Source string `json:"source"`          // buffer: the result held all of it; primary-key: read again from the table
	Stale  bool   `json:"stale,omitempty"` // the row changed since the result was read
}

// GetCellValue returns the full value of one cell, reading it again by primary key when the result holds only a
// shortened copy. A cell that cannot be found again is NOT_SUPPORTED with the reason.
func (s *QueryService) GetCellValue(ctx context.Context, req GetCellValueRequest) (GetCellValueResponse, error) {
	return do(ctx, s.a, "QueryService.GetCellValue", func(ctx context.Context) (GetCellValueResponse, error) {
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return GetCellValueResponse{}, err
		}
		switch req.Sink {
		case "", "memory":
			var buf limitedBuffer
			buf.max = maxCellMemory
			r, err := s.a.ReadCell(ctx, ex, req.Row, req.Col, &buf)
			if err != nil {
				return GetCellValueResponse{}, err
			}
			out := GetCellValueResponse{Kind: r.Kind.String(), Size: r.Size, Source: r.Source, Stale: r.Changed}
			if r.Kind == domain.CellBytes {
				out.Text = `\x` + hex.EncodeToString(buf.b.Bytes())
			} else {
				out.Text = buf.b.String()
			}
			if r.Size > 1<<20 {
				buf.b.Reset()
				go debug.FreeOSMemory() // a multi-megabyte value should not stay in the heap after the answer is sent
			}
			return out, nil
		case "file":
			return s.cellToFile(ctx, ex, req)
		}
		return GetCellValueResponse{}, errs.New(errs.InvalidArgument, "The sink must be memory or file.").WithDetail("field: sink")
	})
}

func (s *QueryService) cellToFile(ctx context.Context, ex *app.Execution, req GetCellValueRequest) (out GetCellValueResponse, err error) {
	path := filepath.Clean(req.Path)
	if req.Path == "" || !filepath.IsAbs(path) {
		return out, errs.New(errs.InvalidArgument, "Give the absolute path of the file to create.").WithDetail("field: path")
	}
	if st, err := os.Stat(filepath.Dir(path)); err != nil || !st.IsDir() {
		return out, errs.New(errs.InvalidArgument, "The folder for the file does not exist.").WithDetail("field: path")
	}
	// O_EXCL: never overwrite a file and never follow a link placed at the path. 0600: the value may be private.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the path was chosen by the user in the save dialog
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return out, errs.New(errs.Conflict, "A file is already there.").WithDetail("field: path").WithHint("Pick a new file name.")
		}
		return out, errs.Wrap(errs.InvalidArgument, "The file cannot be created there.", err).WithDetail("field: path")
	}
	r, err := s.a.ReadCell(ctx, ex, req.Row, req.Col, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return out, err
	}
	return GetCellValueResponse{Kind: r.Kind.String(), Size: r.Size, Path: path, Source: r.Source, Stale: r.Changed}, nil
}

// limitedBuffer is a buffer that refuses to grow past max.
type limitedBuffer struct {
	b   bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) > l.max {
		return 0, errs.New(errs.NotSupported, "The value is too large to return inline.").WithHint("Save it to a file instead (sink: file).")
	}
	return l.b.Write(p)
}

// FormatSQLRequest formats SQL for one database type. Give the session of the console, or the type id.
type FormatSQLRequest struct {
	SQL       string           `json:"sql"`
	SessionID domain.SessionID `json:"sessionId,omitempty"`
	TypeID    string           `json:"typeId,omitempty"`
}

// FormatSQLResponse is the laid-out SQL.
type FormatSQLResponse struct {
	SQL string `json:"sql"`
}

func (s *QueryService) dialectOf(ctx context.Context, sessionID domain.SessionID, typeID string) (domain.Dialect, error) {
	if sessionID != "" {
		sess, err := s.a.Sessions.Get(sessionID)
		if err != nil {
			return "", err
		}
		c, err := s.a.Connections.Get(ctx, sess.Info().ConnectionID)
		if err != nil {
			return "", err
		}
		return s.a.Connections.Dialect(c)
	}
	if typeID == "" {
		return "", errs.New(errs.InvalidArgument, "Give a session or a database type.").WithDetail("field: sessionId")
	}
	return s.a.Connections.Dialect(domain.Connection{TypeID: typeID})
}

// FormatSQL lays SQL out for reading, with the rules of the console's database. It never changes a string, a
// quoted name or a comment, and fails rather than return SQL that might mean something else.
func (s *QueryService) FormatSQL(ctx context.Context, req FormatSQLRequest) (FormatSQLResponse, error) {
	return do(ctx, s.a, "QueryService.FormatSQL", func(ctx context.Context) (FormatSQLResponse, error) {
		if len(req.SQL) > 5<<20 {
			return FormatSQLResponse{}, errs.New(errs.InvalidArgument, "The SQL text is larger than 5 MB.").WithDetail("field: sql")
		}
		d, err := s.dialectOf(ctx, req.SessionID, req.TypeID)
		if err != nil {
			return FormatSQLResponse{}, err
		}
		out, err := query.FormatSQL(req.SQL, d)
		return FormatSQLResponse{SQL: out}, err
	})
}

// ExplainRequest asks for the plan of one statement on the console's session.
type ExplainRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	SQL       string           `json:"sql"`
	// Analyze runs the statement to measure it; a write then needs Approved, like the write itself.
	Analyze  bool `json:"analyze,omitempty"`
	Approved bool `json:"approved,omitempty"`
}

// Explain returns the plan as text and, for PostgreSQL, MySQL and MariaDB, as a tree. Other databases give text
// only (treeNote says why). The statement is not run unless Analyze is set.
func (s *QueryService) Explain(ctx context.Context, req ExplainRequest) (query.PlanResult, error) {
	return do(ctx, s.a, "QueryService.Explain", func(ctx context.Context) (query.PlanResult, error) {
		if len(req.SQL) > 5<<20 {
			return query.PlanResult{}, errs.New(errs.InvalidArgument, "The SQL text is larger than 5 MB.").WithDetail("field: sql")
		}
		sess, err := s.a.Sessions.Get(req.SessionID)
		if err != nil {
			return query.PlanResult{}, err
		}
		si := sess.Info()
		return s.a.Query.ExplainPlan(ctx, query.ExplainRequest{Connection: string(si.ConnectionID), Database: si.Catalog, Schema: si.Schema,
			SQL: req.SQL, Analyze: req.Analyze, Caller: uiCaller, Approved: req.Approved})
	})
}

// ListSavedQueriesRequest lists saved queries. Scope is all (default), connection, global or available (the
// connection's own plus the global ones).
type ListSavedQueriesRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Scope        string              `json:"scope,omitempty"`
}

// ListSavedQueriesResponse lists saved queries by folder and name.
type ListSavedQueriesResponse struct {
	Items []query.SavedQuery `json:"items"`
}

// ListSavedQueries returns the saved queries.
func (s *QueryService) ListSavedQueries(ctx context.Context, req ListSavedQueriesRequest) (ListSavedQueriesResponse, error) {
	return do(ctx, s.a, "QueryService.ListSavedQueries", func(ctx context.Context) (ListSavedQueriesResponse, error) {
		list, err := s.a.SavedQueries.ListScoped(ctx, string(req.ConnectionID), req.Scope)
		return ListSavedQueriesResponse{Items: nonNil(list)}, err
	})
}

// SaveQueryRequest creates a saved query, or replaces the one with ID. An empty ConnectionID saves it for every connection.
type SaveQueryRequest struct {
	ID           string              `json:"id,omitempty"`
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Folder       string              `json:"folder,omitempty"`
	Name         string              `json:"name"`
	SQL          string              `json:"sql"`
	// Overwrite replaces the query with the same name, folder and connection instead of failing with CONFLICT.
	Overwrite bool `json:"overwrite,omitempty"`
}

// SaveQuery stores a saved query. It is kept in the app database, so it survives a restart.
func (s *QueryService) SaveQuery(ctx context.Context, req SaveQueryRequest) (query.SavedQuery, error) {
	return do(ctx, s.a, "QueryService.SaveQuery", func(ctx context.Context) (query.SavedQuery, error) {
		return s.a.SavedQueries.Save(ctx, query.SaveInput{ID: req.ID, Connection: string(req.ConnectionID), Folder: req.Folder,
			Name: req.Name, SQL: req.SQL, Overwrite: req.Overwrite})
	})
}

// RenameSavedQueryRequest changes the name of a saved query.
type RenameSavedQueryRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RenameSavedQuery renames a saved query; a name already used in its folder is CONFLICT.
func (s *QueryService) RenameSavedQuery(ctx context.Context, req RenameSavedQueryRequest) (query.SavedQuery, error) {
	return do(ctx, s.a, "QueryService.RenameSavedQuery", func(ctx context.Context) (query.SavedQuery, error) {
		return s.a.SavedQueries.Rename(ctx, req.ID, req.Name)
	})
}

// MoveSavedQueryRequest moves a saved query to a folder (empty: the top level).
type MoveSavedQueryRequest struct {
	ID     string `json:"id"`
	Folder string `json:"folder"`
}

// MoveSavedQuery puts a saved query in another folder.
func (s *QueryService) MoveSavedQuery(ctx context.Context, req MoveSavedQueryRequest) (query.SavedQuery, error) {
	return do(ctx, s.a, "QueryService.MoveSavedQuery", func(ctx context.Context) (query.SavedQuery, error) {
		return s.a.SavedQueries.Move(ctx, req.ID, req.Folder)
	})
}

// SavedQueryRequest names one saved query.
type SavedQueryRequest struct {
	ID string `json:"id"`
}

// DeleteQuery removes a saved query.
func (s *QueryService) DeleteQuery(ctx context.Context, req SavedQueryRequest) (Empty, error) {
	return do(ctx, s.a, "QueryService.DeleteQuery", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.SavedQueries.Delete(ctx, req.ID)
	})
}
