package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

// ColumnValuesRequest asks for the distinct values of one column. Give exactly one of Table, SQL and ExecutionID.
type ColumnValuesRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	Table        string              `json:"table,omitempty"`
	SQL          string              `json:"sql,omitempty"`
	ExecutionID  domain.ExecutionID  `json:"executionId,omitempty"`
	Column       string              `json:"column"`
	Search       string              `json:"search,omitempty"`
	Limit        int                 `json:"limit,omitempty"`
	// ValuesID lets CancelCount stop this call; the caller picks any text up to 100 characters.
	ValuesID  string `json:"valuesId,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

// ColumnValues lists the distinct values of a column with their counts.
func (s *QueryService) ColumnValues(ctx context.Context, req ColumnValuesRequest) (query.ColumnValuesResult, error) {
	return do(ctx, s.a, "QueryService.ColumnValues", func(ctx context.Context) (query.ColumnValuesResult, error) {
		if len(req.ValuesID) > 100 || req.TimeoutMs < 0 {
			return query.ColumnValuesResult{}, errs.New(errs.InvalidArgument, "The values id is too long or the timeout is negative.").WithDetail("field: valuesId")
		}
		q := query.ColumnValuesRequest{Connection: string(req.ConnectionID), Database: req.Database, Schema: req.Schema,
			Table: req.Table, SQL: req.SQL, Column: req.Column, Search: req.Search, Limit: req.Limit, Caller: uiCaller}
		switch {
		case req.ExecutionID != "":
			if req.Table != "" || req.SQL != "" {
				return query.ColumnValuesResult{}, errs.New(errs.InvalidArgument, "Give a table, a SQL text or an execution, only one.").WithDetail("field: executionId")
			}
			ex, err := s.a.Executions.Get(req.ExecutionID)
			if err != nil {
				return query.ColumnValuesResult{}, err
			}
			c, catalog, schema, sql := ex.Origin()
			q.Connection, q.Database, q.Schema, q.SQL = string(c.ID), catalog, schema, sql
		case req.ConnectionID == "":
			return query.ColumnValuesResult{}, errs.New(errs.InvalidArgument, "A connection is required.").WithDetail("field: connectionId")
		}
		if req.TimeoutMs == 0 {
			req.TimeoutMs = 30_000
		}
		q.Timeout = time.Duration(req.TimeoutMs) * time.Millisecond
		ctx, done := s.cancellable(ctx, req.ValuesID)
		defer done()
		return s.a.Query.ColumnValues(ctx, q)
	})
}

// cancellable returns ctx with a cancel func that CancelCount reaches through id (when id is not empty).
func (s *QueryService) cancellable(ctx context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	if id == "" {
		return ctx, cancel
	}
	s.mu.Lock()
	if s.counts == nil {
		s.counts = map[string]context.CancelFunc{}
	}
	s.counts[id] = cancel
	s.mu.Unlock()
	return ctx, func() { s.mu.Lock(); delete(s.counts, id); s.mu.Unlock(); cancel() }
}

// TableFilter keeps rows whose column is one of Values, or NULL when IncludeNull is set.
type TableFilter struct {
	Column      string            `json:"column"`
	Values      []json.RawMessage `json:"values,omitempty"`
	IncludeNull bool              `json:"includeNull,omitempty"`
}

// TableSort orders the rows by one column.
type TableSort struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// BuildTableQueryRequest names a table and the filters and order to put on it.
type BuildTableQueryRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	Table        string              `json:"table"`
	Filters      []TableFilter       `json:"filters,omitempty"`
	OrderBy      []TableSort         `json:"orderBy,omitempty"`
}

// BuildTableQuery returns the SQL of a paged table result with the filters applied. It runs nothing.
func (s *QueryService) BuildTableQuery(ctx context.Context, req BuildTableQueryRequest) (query.TableQueryResult, error) {
	return do(ctx, s.a, "QueryService.BuildTableQuery", func(ctx context.Context) (query.TableQueryResult, error) {
		q := query.TableQueryRequest{Connection: string(req.ConnectionID), Database: req.Database, Schema: req.Schema, Table: req.Table, Caller: uiCaller}
		for _, f := range req.Filters {
			q.Filters = append(q.Filters, query.TableFilter(f))
		}
		for _, o := range req.OrderBy {
			q.OrderBy = append(q.OrderBy, query.TableSort(o))
		}
		return s.a.Query.BuildTableQuery(ctx, q)
	})
}
