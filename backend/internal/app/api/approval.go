package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/internal/app"
)

// ApprovalService is the queue of statements an agent wants to run and a person must allow. Requests
// come from the AI agent here and from MCP clients; approval.waiting announces each one.
type ApprovalService struct{ a *app.App }

// ListApprovalsRequest filters by status (pending, approved, rejected, expired or used; empty means all).
type ListApprovalsRequest struct {
	Status approval.Status `json:"status,omitempty"`
	Limit  int             `json:"limit,omitempty"` // default 50
}

// ListApprovalsResponse lists approvals, newest first.
type ListApprovalsResponse struct {
	Items []approval.Approval `json:"items"`
}

// List returns approvals; stale ones are expired on the way.
func (s *ApprovalService) List(ctx context.Context, req ListApprovalsRequest) (ListApprovalsResponse, error) {
	return do(ctx, s.a, "ApprovalService.List", func(ctx context.Context) (ListApprovalsResponse, error) {
		list, err := s.a.Approvals.List(ctx, approval.Filter{Status: req.Status, Limit: req.Limit})
		return ListApprovalsResponse{Items: nonNil(list)}, err
	})
}

// ApprovalIDRequest names one approval.
type ApprovalIDRequest struct {
	ID string `json:"id"`
}

// ApprovalDetail is an approval with its audit trail.
type ApprovalDetail struct {
	Approval approval.Approval     `json:"approval"`
	Trail    []approval.AuditEntry `json:"trail"`
}

// Get returns one approval and its trail (NOT_FOUND for an unknown id).
func (s *ApprovalService) Get(ctx context.Context, req ApprovalIDRequest) (ApprovalDetail, error) {
	return do(ctx, s.a, "ApprovalService.Get", func(ctx context.Context) (ApprovalDetail, error) {
		a, err := s.a.Approvals.Get(ctx, req.ID)
		if err != nil {
			return ApprovalDetail{}, err
		}
		tr, err := s.a.Approvals.Trail(ctx, req.ID)
		return ApprovalDetail{Approval: a, Trail: nonNil(tr)}, err
	})
}

// uiActor is the name the audit trail records for decisions made in the app.
const uiActor = "ui"

// Approve lets the waiting statement run once, exactly as shown. CONFLICT when it was already decided or expired.
func (s *ApprovalService) Approve(ctx context.Context, req ApprovalIDRequest) (approval.Approval, error) {
	return do(ctx, s.a, "ApprovalService.Approve", func(ctx context.Context) (approval.Approval, error) {
		return s.a.Approvals.Approve(ctx, req.ID, uiActor)
	})
}

// Reject refuses the waiting statement. CONFLICT when it was already decided or expired.
func (s *ApprovalService) Reject(ctx context.Context, req ApprovalIDRequest) (approval.Approval, error) {
	return do(ctx, s.a, "ApprovalService.Reject", func(ctx context.Context) (approval.Approval, error) {
		return s.a.Approvals.Reject(ctx, req.ID, uiActor)
	})
}
