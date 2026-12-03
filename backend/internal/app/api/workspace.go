package api

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
)

// WorkspaceService keeps the UI's workspace document (tabs, editor text, layout, positions).
type WorkspaceService struct{ a *app.App }

// WorkspaceState is the stored document; State is null when nothing was saved.
type WorkspaceState struct {
	State     json.RawMessage `json:"state" ts_type:"Record<string, unknown> | null"`
	Revision  int64           `json:"revision"`
	UpdatedAt *time.Time      `json:"updatedAt,omitempty"`
}

// GetWorkspaceState returns the saved document.
func (s *WorkspaceService) GetWorkspaceState(ctx context.Context, _ Empty) (WorkspaceState, error) {
	return do(ctx, s.a, "WorkspaceService.GetWorkspaceState", func(ctx context.Context) (WorkspaceState, error) {
		doc, err := s.a.Workspace.Get(ctx)
		if err != nil {
			return WorkspaceState{}, err
		}
		if doc.Revision == 0 {
			return WorkspaceState{State: json.RawMessage("null")}, nil
		}
		return WorkspaceState{State: doc.State, Revision: doc.Revision, UpdatedAt: &doc.UpdatedAt}, nil
	})
}

// SaveWorkspaceRequest replaces the document. BaseRevision, when set, must be the stored revision.
type SaveWorkspaceRequest struct {
	State        json.RawMessage `json:"state" ts_type:"Record<string, unknown>"`
	BaseRevision *int64          `json:"baseRevision,omitempty"`
}

// SaveWorkspaceResponse reports the new revision.
type SaveWorkspaceResponse struct {
	Revision  int64     `json:"revision"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SaveWorkspaceState stores the document.
func (s *WorkspaceService) SaveWorkspaceState(ctx context.Context, req SaveWorkspaceRequest) (SaveWorkspaceResponse, error) {
	return do(ctx, s.a, "WorkspaceService.SaveWorkspaceState", func(ctx context.Context) (SaveWorkspaceResponse, error) {
		if t := bytes.TrimSpace(req.State); len(t) == 0 || t[0] != '{' || !json.Valid(t) {
			return SaveWorkspaceResponse{}, errs.New(errs.InvalidArgument, "The workspace state must be a JSON object.").WithDetail("field: state")
		}
		at := time.Now().UTC()
		rev, err := s.a.Workspace.Save(ctx, req.State, req.BaseRevision, at)
		return SaveWorkspaceResponse{Revision: rev, UpdatedAt: at}, err
	})
}
