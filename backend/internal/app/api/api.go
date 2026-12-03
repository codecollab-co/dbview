// Package api holds the services the UI calls: the same structs are bound by Wails in the
// desktop app and dispatched over HTTP by the end-to-end adapter. They stay thin: decode,
// call the core, shape the answer. See _design_docs/09-e2e-adapter-contract.md.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
)

// Empty is the request or response of a method with no fields.
type Empty struct{}

// Error is what a failed call returns; it marshals to the contract's error body.
type Error struct {
	app.ErrorBody
}

// Error implements error.
func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// MarshalError is the Wails error marshaller: bound calls reject with the contract's error body.
func MarshalError(err error) []byte {
	var e *Error
	if !asError(err, &e) {
		return nil // not ours: Wails falls back to its default
	}
	b, jerr := json.Marshal(e.ErrorBody)
	if jerr != nil {
		return nil
	}
	return b
}

func asError(err error, target **Error) bool {
	for err != nil {
		if e, ok := err.(*Error); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Set is every service of the UI contract. A new service is a field here, a line in New and Map,
// and one application.NewService line in cmd/dbview-app/main.go (Wails needs the concrete type).
type Set struct {
	System     *SystemService
	Connection *ConnectionService
	Schema     *SchemaService
	Query      *QueryService
	Workspace  *WorkspaceService
	Settings   *SettingsService
	AI         *AIService
	Approval   *ApprovalService
	DataEdit   *DataEditService
	Txn        *TxnService
	DDL        *DDLService
	Transfer   *TransferService
	Task       *TaskService
	TestData   *TestDataService
	Driver     *DriverService
	ER         *ERService
	Diff       *DiffService
	Dashboard  *DashboardService
}

// New builds the services over a.
func New(a *app.App) *Set {
	return &Set{
		System: &SystemService{a: a}, Connection: &ConnectionService{a: a}, Schema: &SchemaService{a: a},
		Query: &QueryService{a: a}, Workspace: &WorkspaceService{a: a}, Settings: &SettingsService{a: a},
		AI: &AIService{a: a}, Approval: &ApprovalService{a: a},
		DataEdit: &DataEditService{a: a}, Txn: &TxnService{a: a}, DDL: &DDLService{a: a},
		Transfer: &TransferService{a: a}, Task: &TaskService{a: a}, TestData: &TestDataService{a: a}, Driver: &DriverService{a: a},
		ER: &ERService{a: a}, Diff: &DiffService{a: a},
		Dashboard: &DashboardService{a: a},
	}
}

// Map returns the services by their contract name, for the end-to-end adapter.
func (s *Set) Map() map[string]any {
	return map[string]any{
		"SystemService": s.System, "ConnectionService": s.Connection, "SchemaService": s.Schema,
		"QueryService": s.Query, "WorkspaceService": s.Workspace, "SettingsService": s.Settings,
		"AIService": s.AI, "ApprovalService": s.Approval,
		"DataEditService": s.DataEdit, "TxnService": s.Txn, "DDLService": s.DDL,
		"TransferService": s.Transfer, "TaskService": s.Task, "TestDataService": s.TestData, "DriverService": s.Driver, "DashboardService": s.Dashboard,
		"ERService": s.ER, "DiffService": s.Diff,
	}
}

// do runs one call: it gives it a request id, logs it and turns any error into *Error.
func do[R any](ctx context.Context, a *app.App, method string, fn func(context.Context) (R, error)) (R, error) {
	id := (domain.UUIDv7{}).New()
	start := time.Now()
	out, err := fn(ctx)
	ms := time.Since(start).Milliseconds()
	if err == nil {
		a.Log.Debug("call", "method", method, "ms", ms, "request", id)
		return out, nil
	}
	body := app.ToErrorBody(err, id)
	attrs := []any{"method", method, "ms", ms, "code", body.Code, "request", id}
	if body.Code == errs.Internal {
		attrs = append(attrs, "cause", fmt.Sprint(err)) // the wire message is generic; the log keeps the cause
		a.Log.Error("call failed", attrs...)
	} else {
		a.Log.Info("call failed", attrs...)
	}
	var zero R
	return zero, &Error{ErrorBody: body}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
