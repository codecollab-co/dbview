package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/er"
	"github.com/codecollab-co/dbview/internal/app"
)

// ERService builds the model behind an ER diagram and keeps saved diagrams. It only reads structure.
type ERService struct{ a *app.App }

// GetModelRequest asks for the tables and relationships of a schema, or of the named tables only. Views adds the
// schema's views (columns only).
type GetModelRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	Tables       []string            `json:"tables,omitempty"`
	Views        bool                `json:"views,omitempty"`
}

// GetModel returns tables with their columns and keys, and one relation per foreign key between those tables. A
// foreign key that leaves the chosen set is listed in outside. Tables that do not exist are listed in missing.
func (s *ERService) GetModel(ctx context.Context, req GetModelRequest) (er.Model, error) {
	return do(ctx, s.a, "ERService.GetModel", func(ctx context.Context) (er.Model, error) {
		m, err := s.a.ER.Model(ctx, er.Request{Connection: string(req.ConnectionID), Database: req.Database, Schema: req.Schema, Tables: req.Tables, Views: req.Views})
		for i := range m.Relations {
			m.Relations[i].ChildColumns, m.Relations[i].ParentColumns = nonNil(m.Relations[i].ChildColumns), nonNil(m.Relations[i].ParentColumns)
		}
		for i := range m.Tables {
			m.Tables[i].Columns = nonNil(m.Tables[i].Columns)
		}
		return m, err
	})
}

// ListDiagramsRequest limits the list to one connection when ConnectionID is set.
type ListDiagramsRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
}

// ListDiagramsResponse lists saved diagrams, newest change first.
type ListDiagramsResponse struct {
	Items []er.Diagram `json:"items"`
}

// ListDiagrams lists the saved diagrams.
func (s *ERService) ListDiagrams(ctx context.Context, req ListDiagramsRequest) (ListDiagramsResponse, error) {
	return do(ctx, s.a, "ERService.ListDiagrams", func(ctx context.Context) (ListDiagramsResponse, error) {
		items, err := s.a.ER.List(ctx, req.ConnectionID)
		return ListDiagramsResponse{Items: nonNil(items)}, err
	})
}

// DiagramIDRequest names one saved diagram.
type DiagramIDRequest struct {
	ID string `json:"id"`
}

// GetDiagram returns one saved diagram.
func (s *ERService) GetDiagram(ctx context.Context, req DiagramIDRequest) (er.Diagram, error) {
	return do(ctx, s.a, "ERService.GetDiagram", func(ctx context.Context) (er.Diagram, error) { return s.a.ER.Get(ctx, req.ID) })
}

// DiagramInput is a diagram to save: a new one when ID is empty. State is the UI's own JSON object (tables, positions,
// collapsed boxes, the view); the core keeps it as it is.
type DiagramInput struct {
	ID           string              `json:"id,omitempty"`
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Name         string              `json:"name"`
	Database     string              `json:"database,omitempty"`
	Schema       string              `json:"schema,omitempty"`
	State        json.RawMessage     `json:"state"`
}

// SaveDiagramRequest saves a diagram. UpdatedAt, when set, must be the stored one, otherwise the call is CONFLICT.
type SaveDiagramRequest struct {
	Diagram   DiagramInput `json:"diagram"`
	UpdatedAt *time.Time   `json:"updatedAt,omitempty"`
}

// SaveDiagram creates or replaces a saved diagram. A name used by another diagram of the connection is CONFLICT.
func (s *ERService) SaveDiagram(ctx context.Context, req SaveDiagramRequest) (er.Diagram, error) {
	return do(ctx, s.a, "ERService.SaveDiagram", func(ctx context.Context) (er.Diagram, error) {
		d := req.Diagram
		return s.a.ER.Save(ctx, er.Diagram{ID: d.ID, ConnectionID: d.ConnectionID, Name: d.Name, Database: d.Database, Schema: d.Schema, State: d.State}, req.UpdatedAt)
	})
}

// DeleteDiagram removes a saved diagram.
func (s *ERService) DeleteDiagram(ctx context.Context, req DiagramIDRequest) (Empty, error) {
	return do(ctx, s.a, "ERService.DeleteDiagram", func(ctx context.Context) (Empty, error) { return Empty{}, s.a.ER.Delete(ctx, req.ID) })
}
