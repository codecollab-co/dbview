package api

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/internal/app"
)

// QueryService runs SQL and serves the results page by page.
type QueryService struct {
	a      *app.App
	mu     sync.Mutex
	counts map[string]context.CancelFunc // running CountRows calls by the caller's countId
}

// ExecuteRequest starts a script on a session. Mode is "streamed" (default) or "paged".
type ExecuteRequest struct {
	SessionID       domain.SessionID `json:"sessionId"`
	SQL             string           `json:"sql"`
	Mode            string           `json:"mode,omitempty"`
	PageSize        int              `json:"pageSize,omitempty"`
	Approved        bool             `json:"approved,omitempty"`
	ContinueOnError bool             `json:"continueOnError,omitempty"`
}

// ExecuteResponse has one execution per statement; events follow.
type ExecuteResponse struct {
	Executions []app.ExecutionInfo `json:"executions"`
}

// Execute checks the script with the Guard and starts it in the background.
func (s *QueryService) Execute(ctx context.Context, req ExecuteRequest) (ExecuteResponse, error) {
	return do(ctx, s.a, "QueryService.Execute", func(ctx context.Context) (ExecuteResponse, error) {
		if req.Mode != "" && req.Mode != "streamed" && req.Mode != "paged" {
			return ExecuteResponse{}, errs.New(errs.InvalidArgument, "The mode must be streamed or paged.").WithDetail("field: mode")
		}
		if len(req.SQL) > 5<<20 {
			return ExecuteResponse{}, errs.New(errs.InvalidArgument, "The SQL text is larger than 5 MB.").WithDetail("field: sql")
		}
		set, err := s.a.GetSettings(ctx)
		if err != nil {
			return ExecuteResponse{}, err
		}
		infos, err := s.a.Executions.Execute(ctx, app.ExecuteRequest{SessionID: req.SessionID, SQL: req.SQL, Paged: req.Mode == "paged",
			PageSize: req.PageSize, Approved: req.Approved, ContinueOnError: req.ContinueOnError}, set.DefaultPageSize)
		return ExecuteResponse{Executions: infos}, err
	})
}

// ExecutionRequest names one execution.
type ExecutionRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
}

// GetExecution returns the current state of an execution.
func (s *QueryService) GetExecution(ctx context.Context, req ExecutionRequest) (app.ExecutionInfo, error) {
	return do(ctx, s.a, "QueryService.GetExecution", func(context.Context) (app.ExecutionInfo, error) {
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return app.ExecutionInfo{}, err
		}
		return ex.Info(), nil
	})
}

// FetchPageRequest asks for rows [From, From+Count) of a streamed result.
type FetchPageRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	From        int                `json:"from"`
	Count       int                `json:"count"`
}

// FetchPage returns rows of a streamed result and makes the server read that far.
func (s *QueryService) FetchPage(ctx context.Context, req FetchPageRequest) (app.Page, error) {
	return do(ctx, s.a, "QueryService.FetchPage", func(ctx context.Context) (app.Page, error) {
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return app.Page{}, err
		}
		return ex.Fetch(ctx, req.From, req.Count)
	})
}

// GetPageRequest asks for one page of a paged result (from 1).
type GetPageRequest struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Page        int                `json:"page"`
}

// GetPage runs one page of a paged result.
func (s *QueryService) GetPage(ctx context.Context, req GetPageRequest) (app.Page, error) {
	return do(ctx, s.a, "QueryService.GetPage", func(ctx context.Context) (app.Page, error) {
		ex, err := s.a.Executions.Get(req.ExecutionID)
		if err != nil {
			return app.Page{}, err
		}
		return ex.GetPage(ctx, req.Page)
	})
}

// Cancel stops an execution on the server; the session stays usable.
func (s *QueryService) Cancel(ctx context.Context, req ExecutionRequest) (Empty, error) {
	return do(ctx, s.a, "QueryService.Cancel", func(context.Context) (Empty, error) {
		return Empty{}, s.a.Executions.Cancel(req.ExecutionID)
	})
}

// CloseExecution frees an execution's cursor and buffer.
func (s *QueryService) CloseExecution(ctx context.Context, req ExecutionRequest) (Empty, error) {
	return do(ctx, s.a, "QueryService.CloseExecution", func(context.Context) (Empty, error) {
		s.a.Executions.Close(req.ExecutionID)
		return Empty{}, nil
	})
}

// ListHistoryRequest filters the history. Everything but Limit is optional and the filters combine (all must match).
type ListHistoryRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Limit        int                 `json:"limit,omitempty"`
	// Search matches the SQL, the connection name or the error message, ignoring case.
	Search string `json:"search,omitempty"`
	Status string `json:"status,omitempty"` // ok, failed, cancelled or blocked
	Kind   string `json:"kind,omitempty"`   // query, admin, task or agent
	Caller string `json:"caller,omitempty"` // ui, cli, mcp, agent or task
	// Since (inclusive) and Until (exclusive) are ISO 8601 times.
	Since *time.Time `json:"since,omitempty"`
	Until *time.Time `json:"until,omitempty"`
	// Cursor is the nextCursor of the previous page.
	Cursor string `json:"cursor,omitempty"`
}

// ListHistoryResponse lists entries, newest first. NextCursor is set when more entries match.
type ListHistoryResponse struct {
	Items      []query.HistoryEntry `json:"items"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

var (
	historyStatuses = []string{"ok", "failed", "cancelled", "blocked"}
	historyKinds    = []string{"query", "admin", "task", "agent"}
)

// ListHistory returns history entries, newest first, filtered and paged.
func (s *QueryService) ListHistory(ctx context.Context, req ListHistoryRequest) (ListHistoryResponse, error) {
	return do(ctx, s.a, "QueryService.ListHistory", func(ctx context.Context) (ListHistoryResponse, error) {
		bad := func(field, msg string) error {
			return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
		}
		switch {
		case req.Limit < 0 || req.Limit > 1000:
			return ListHistoryResponse{}, bad("limit", "The limit must be between 1 and 1000.")
		case req.Status != "" && !slices.Contains(historyStatuses, req.Status):
			return ListHistoryResponse{}, bad("status", "The status must be ok, failed, cancelled or blocked.")
		case req.Kind != "" && !slices.Contains(historyKinds, req.Kind):
			return ListHistoryResponse{}, bad("kind", "The kind must be query, admin, task or agent.")
		case len(req.Search) > 500:
			return ListHistoryResponse{}, bad("search", "The search text is too long.")
		}
		f := query.HistoryFilter{ConnectionID: req.ConnectionID, Limit: req.Limit, Search: req.Search, Status: req.Status, Kind: req.Kind, Caller: req.Caller}
		if f.Limit == 0 {
			f.Limit = 50
		}
		if req.Since != nil {
			f.Since = *req.Since
		}
		if req.Until != nil {
			f.Until = *req.Until
		}
		if req.Cursor != "" {
			at, id, err := decodeHistoryCursor(req.Cursor)
			if err != nil {
				return ListHistoryResponse{}, bad("cursor", "The cursor is not valid.")
			}
			f.BeforeAt, f.BeforeID = at, id
		}
		want := f.Limit
		f.Limit++ // one more tells whether there is a next page
		items, err := s.a.History.List(ctx, f)
		if err != nil {
			return ListHistoryResponse{}, err
		}
		out := ListHistoryResponse{}
		if len(items) > want {
			items = items[:want]
			last := items[len(items)-1]
			out.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.At.UTC().Format(time.RFC3339Nano) + "|" + last.ID))
		}
		out.Items = nonNil(items)
		return out, nil
	})
}

func decodeHistoryCursor(c string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", err
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return time.Time{}, "", errs.New(errs.InvalidArgument, "bad cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	return t, id, err
}
