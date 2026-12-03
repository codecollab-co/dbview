package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/internal/app"
)

// DDLService plans and applies schema changes. Everything is a plan first; Apply runs only the plan whose fingerprint the
// caller reviewed, through the Guard, and stops at the first failing step. The AI and MCP tools do not use this service.
type DDLService struct{ a *app.App }

func (s *DDLService) core() *ddl.Service { return ddl.New(s.a.Connections).WithHistory(s.a.History) }

// DDLConnection names a connection and, optionally, another database of its server.
type DDLConnection struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Database     string              `json:"database,omitempty"`
}

// ListTypesResponse is the portable type picker with the native type each entry becomes on the connection's database.
type ListTypesResponse struct {
	Items []ddl.TypeOption `json:"items"`
}

// ListTypes returns the type picker for a connection.
func (s *DDLService) ListTypes(ctx context.Context, req DDLConnection) (ListTypesResponse, error) {
	return do(ctx, s.a, "DDLService.ListTypes", func(ctx context.Context) (ListTypesResponse, error) {
		items, err := s.core().Types(ctx, string(req.ConnectionID))
		return ListTypesResponse{Items: nonNil(items)}, err
	})
}

// DDLTableRequest names one table.
type DDLTableRequest struct {
	DDLConnection
	Schema string `json:"schema,omitempty"`
	Name   string `json:"name"`
}

// GetTable reads the current definition of a table in the shape the table designer edits and sends back to Plan.
func (s *DDLService) GetTable(ctx context.Context, req DDLTableRequest) (ddl.Table, error) {
	return do(ctx, s.a, "DDLService.GetTable", func(ctx context.Context) (ddl.Table, error) {
		t, err := s.core().Table(ctx, string(req.ConnectionID), req.Database, req.Schema, req.Name)
		t.Columns = nonNil(t.Columns)
		return t, err
	})
}

// DDLListRequest lists views, functions, procedures or triggers of a schema.
type DDLListRequest struct {
	DDLConnection
	Schema string `json:"schema,omitempty"`
	Kind   string `json:"kind"` // view, function, procedure or trigger
}

// DDLListResponse lists objects.
type DDLListResponse struct {
	Items []ddl.ObjectInfo `json:"items"`
}

// ListObjects lists views, functions, procedures or triggers.
func (s *DDLService) ListObjects(ctx context.Context, req DDLListRequest) (DDLListResponse, error) {
	return do(ctx, s.a, "DDLService.ListObjects", func(ctx context.Context) (DDLListResponse, error) {
		items, err := s.core().List(ctx, string(req.ConnectionID), req.Database, req.Schema, req.Kind)
		return DDLListResponse{Items: nonNil(items)}, err
	})
}

// DDLDefinitionRequest names one view, routine or trigger. Arguments tells PostgreSQL overloads apart and OnTable tells
// triggers of the same name apart.
type DDLDefinitionRequest struct {
	DDLConnection
	Schema    string `json:"schema,omitempty"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
	OnTable   string `json:"onTable,omitempty"`
}

// GetDefinition returns the CREATE text of a view, routine or trigger, and the query of a view for editing.
func (s *DDLService) GetDefinition(ctx context.Context, req DDLDefinitionRequest) (ddl.Definition, error) {
	return do(ctx, s.a, "DDLService.GetDefinition", func(ctx context.Context) (ddl.Definition, error) {
		return s.core().Definition(ctx, string(req.ConnectionID), req.Database, req.Schema, req.Kind, req.Name, req.Arguments, req.OnTable)
	})
}

// DDLPlanRequest asks for the plan of one change. The Spec's own Database field is used when DDLConnection's is empty.
type DDLPlanRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Spec         ddl.Spec            `json:"spec"`
}

func (r DDLPlanRequest) request() ddl.Request {
	return ddl.Request{Connection: string(r.ConnectionID), Caller: guard.Caller{Type: guard.CallerUI}, Spec: r.Spec}
}

// Plan works out the statements and the risks. Nothing runs. Show the statements to the person, then call Apply with
// the fingerprint.
func (s *DDLService) Plan(ctx context.Context, req DDLPlanRequest) (ddl.Plan, error) {
	return do(ctx, s.a, "DDLService.Plan", func(ctx context.Context) (ddl.Plan, error) {
		p, err := s.core().Plan(ctx, req.request())
		p.Steps, p.Dependencies = nonNil(p.Steps), nonNil(p.Dependencies)
		return p, err
	})
}

// DDLApplyRequest runs a reviewed plan. Fingerprint must be the one Plan returned; Approved is the person's confirmation,
// needed when the plan's approval verdict is needs-approval.
type DDLApplyRequest struct {
	DDLPlanRequest
	Fingerprint string `json:"fingerprint"`
	Approved    bool   `json:"approved,omitempty"`
}

// DDLApplyResponse says what ran. When a step failed, Error holds the failure and Result says which step and what already
// ran (and whether the transaction was rolled back); the call itself succeeds so the UI keeps the per-step results.
type DDLApplyResponse struct {
	Result ddl.Applied    `json:"result"`
	Error  *app.ErrorBody `json:"error,omitempty"`
}

// Apply runs a plan. Refusals before anything ran (read-only connection, needs approval, a plan that is not the one
// reviewed) are errors of the call.
func (s *DDLService) Apply(ctx context.Context, req DDLApplyRequest) (DDLApplyResponse, error) {
	return do(ctx, s.a, "DDLService.Apply", func(ctx context.Context) (DDLApplyResponse, error) {
		out, err := s.core().Apply(ctx, ddl.ApplyRequest{Request: req.request(), Approved: req.Approved, Fingerprint: req.Fingerprint})
		out.Steps = nonNil(out.Steps)
		out.Plan.Steps, out.Plan.Dependencies = nonNil(out.Plan.Steps), nonNil(out.Plan.Dependencies)
		if err != nil && out.Failed > 0 {
			body := app.ToErrorBody(err, "")
			return DDLApplyResponse{Result: out, Error: &body}, nil
		}
		return DDLApplyResponse{Result: out}, err
	})
}
