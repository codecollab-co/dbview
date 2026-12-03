package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/internal/app"
)

// DiffService compares two schemas of the same database family and plans the migration. A plan goes through
// core/ddl: exact statements, risk labels, the Guard's verdict and a fingerprint. Apply runs only the plan whose
// fingerprint the caller reviewed. The AI and MCP tools do not use this service.
type DiffService struct{ a *app.App }

func (s *DiffService) core() *diff.Service {
	return diff.New(s.a.Connections, ddl.New(s.a.Connections).WithHistory(s.a.History))
}

// DiffSide names one schema: a connection, optionally another database of its server, and a schema (empty: the
// default; in MySQL and MariaDB the schema is the database).
type DiffSide struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
}

func (d DiffSide) ref() diff.Ref {
	return diff.Ref{Connection: string(d.ConnectionID), Database: d.Database, Schema: d.Schema}
}

// CompareRequest names the two sides.
type CompareRequest struct {
	Source DiffSide `json:"source"`
	Target DiffSide `json:"target"`
}

// Compare lists what differs, seen from the source towards the target. Two different database families are
// NOT_SUPPORTED.
func (s *DiffService) Compare(ctx context.Context, req CompareRequest) (diff.Result, error) {
	return do(ctx, s.a, "DiffService.Compare", func(ctx context.Context) (diff.Result, error) {
		r, err := s.core().Compare(ctx, diff.Request{Source: req.Source.ref(), Target: req.Target.ref()})
		r.Items, r.Notes = nonNil(r.Items), nonNil(r.Notes)
		return r, err
	})
}

// DiffPlanRequest asks for the migration of the chosen items. Direction is "to_target" (change the target to match the
// source, the default) or "to_source". Keys are item keys from Compare; none means every item that has a plan.
type DiffPlanRequest struct {
	Source    DiffSide       `json:"source"`
	Target    DiffSide       `json:"target"`
	Direction diff.Direction `json:"direction,omitempty"`
	Keys      []string       `json:"keys,omitempty"`
}

func (r DiffPlanRequest) request() diff.PlanRequest {
	return diff.PlanRequest{Request: diff.Request{Source: r.Source.ref(), Target: r.Target.ref()}, Direction: r.Direction, Keys: r.Keys, Caller: guard.Caller{Type: guard.CallerUI}}
}

// Plan works out the statements and their risks. Nothing runs.
func (s *DiffService) Plan(ctx context.Context, req DiffPlanRequest) (diff.Plan, error) {
	return do(ctx, s.a, "DiffService.Plan", func(ctx context.Context) (diff.Plan, error) {
		p, err := s.core().Plan(ctx, req.request())
		p.Items, p.Skipped = nonNil(p.Items), nonNil(p.Skipped)
		p.Plan.Steps, p.Plan.Dependencies = nonNil(p.Plan.Steps), nonNil(p.Plan.Dependencies)
		return p, err
	})
}

// DiffApplyRequest runs a reviewed plan. Fingerprint must be the one Plan returned; Approved is the person's
// confirmation, needed when the plan's approval verdict is needs-approval.
type DiffApplyRequest struct {
	DiffPlanRequest
	Fingerprint string `json:"fingerprint"`
	Approved    bool   `json:"approved,omitempty"`
}

// DiffApplyResponse says what ran. When a step failed, Error holds the failure and Result says which step and what
// already ran (and whether the transaction was rolled back); the call itself succeeds so the UI keeps the per-step results.
type DiffApplyResponse struct {
	Result ddl.Applied    `json:"result"`
	Error  *app.ErrorBody `json:"error,omitempty"`
}

// Apply runs the plan through the Guard and the connection's mode. Refusals before anything ran (read-only
// connection, needs approval, a plan that is not the one reviewed) are errors of the call.
func (s *DiffService) Apply(ctx context.Context, req DiffApplyRequest) (DiffApplyResponse, error) {
	return do(ctx, s.a, "DiffService.Apply", func(ctx context.Context) (DiffApplyResponse, error) {
		out, err := s.core().Apply(ctx, diff.ApplyRequest{PlanRequest: req.request(), Approved: req.Approved, Fingerprint: req.Fingerprint})
		out.Steps = nonNil(out.Steps)
		out.Plan.Steps, out.Plan.Dependencies = nonNil(out.Plan.Steps), nonNil(out.Plan.Dependencies)
		if err != nil && out.Failed > 0 {
			body := app.ToErrorBody(err, "")
			return DiffApplyResponse{Result: out, Error: &body}, nil
		}
		return DiffApplyResponse{Result: out}, err
	})
}
