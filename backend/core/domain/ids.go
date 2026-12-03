// Package domain holds identifiers and plain types shared by core services.
// It contains no behaviour beyond construction and validation.
package domain

import (
	"github.com/google/uuid"

	"github.com/codecollab-co/dbview/core/errs"
)

// Each identifier is its own type so values cannot be mixed up by accident.
// All are UUIDv7 strings: sortable by creation time, no coordination needed.

// ConnectionID identifies a saved connection.
type ConnectionID string

// GroupID identifies a connection group.
type GroupID string

// SessionID identifies an open database session.
type SessionID string

// ExecutionID identifies one statement execution.
type ExecutionID string

// EditSessionID identifies a data-editing session.
type EditSessionID string

// PlanID identifies a DDL plan.
type PlanID string

// TaskID identifies a background task.
type TaskID string

// ChatID identifies an AI conversation.
type ChatID string

// PendingActionID identifies an action awaiting approval.
type PendingActionID string

// IDGenerator creates new identifiers. Services take one so tests can use a
// deterministic generator.
type IDGenerator interface {
	New() string
}

// UUIDv7 is the production generator.
type UUIDv7 struct{}

// New returns a fresh UUIDv7. uuid.NewV7 fails only if the system random source
// does; there is no useful recovery, so that is a panic.
func (UUIDv7) New() string {
	id, err := uuid.NewV7()
	if err != nil {
		panic("domain: random source failed: " + err.Error())
	}
	return id.String()
}

// ParseID validates the text form of an identifier and returns it unchanged.
// Use at trust boundaries (CLI arguments, MCP input, socket requests).
func ParseID(kind, s string) (string, error) {
	id, err := uuid.Parse(s)
	if err != nil || id.Version() != 7 || id.String() != s {
		return "", errs.Newf(errs.InvalidArgument, "%s is not a valid id", kind).WithDetail("expected a lower-case UUIDv7")
	}
	return s, nil
}
