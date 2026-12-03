package query

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
)

// HistoryEntry is one line of the operation log: what ran, who ran it and how it ended.
type HistoryEntry struct {
	ID             string              `json:"id"`
	At             time.Time           `json:"at"`
	ConnectionID   domain.ConnectionID `json:"connectionId"`
	ConnectionName string              `json:"connectionName"`
	Catalog        string              `json:"catalog,omitempty"`
	Schema         string              `json:"schema,omitempty"`
	Kind           string              `json:"kind"` // query, admin, task or agent
	SQL            string              `json:"sql"`
	Status         string              `json:"status"` // ok, failed, cancelled or blocked
	DurationMs     int64               `json:"durationMs"`
	Rows           *int64              `json:"rows,omitempty"`
	ErrorCode      string              `json:"errorCode,omitempty"`
	ErrorMessage   string              `json:"errorMessage,omitempty"`
	Caller         string              `json:"caller"`
}

// HistoryFilter selects entries. A zero ConnectionID means all connections.
type HistoryFilter struct {
	ConnectionID domain.ConnectionID
	Limit        int
	// Search matches the SQL, the connection name or the error message, ignoring case.
	Search string
	// Status, Kind and Caller match exactly when not empty (ok, failed, cancelled, blocked; query, admin, task, agent; ui, cli, ...).
	Status, Kind, Caller string
	// Since and Until bound the time of the entry (Since inclusive, Until exclusive) when not zero.
	Since, Until time.Time
	// BeforeAt and BeforeID continue after the last entry of the previous page (the list is newest first).
	BeforeAt time.Time
	BeforeID string
}

// History stores the operation log. List returns the newest entries first.
type History interface {
	Add(ctx context.Context, e HistoryEntry) error
	List(ctx context.Context, f HistoryFilter) ([]HistoryEntry, error)
}
