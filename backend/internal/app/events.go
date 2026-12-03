package app

import (
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Event names of the UI contract (_design_docs/09-e2e-adapter-contract.md, section 5).
const (
	EventConnectionState = "connection.state"
	EventQueryStarted    = "query.started"
	EventQueryColumns    = "query.columns"
	EventQueryRows       = "query.rows"
	EventQueryProgress   = "query.progress"
	EventQueryDone       = "query.done"
	EventQueryFailed     = "query.failed"
	EventHeartbeat       = "system.heartbeat"
)

// ErrorBody is the error shape on the wire; see ToErrorBody.
type ErrorBody struct {
	Code       errs.Code `json:"code"`
	Message    string    `json:"message"`
	Detail     string    `json:"detail,omitempty"`
	Hint       string    `json:"hint,omitempty"`
	NextAction string    `json:"nextAction,omitempty"`
	Risk       string    `json:"risk,omitempty"`
	Retryable  bool      `json:"retryable"`
	RequestID  string    `json:"requestId,omitempty"`
}

// ToErrorBody converts any error to the wire shape; the cause never leaves the process.
func ToErrorBody(err error, requestID string) ErrorBody {
	e := errs.From(err)
	return ErrorBody{Code: e.Code, Message: e.Message, Detail: e.Detail, Hint: e.Hint, NextAction: e.NextAction,
		Risk: e.Risk, Retryable: e.Retryable, RequestID: requestID}
}

// TruncatedCell marks a cell that was cut at domain.MaxCellBytes.
type TruncatedCell struct {
	Row  int   `json:"row"`
	Col  int   `json:"col"`
	Size int64 `json:"size"`
}

// ConnectionStateEvent reports a connection opening or closing.
type ConnectionStateEvent struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	State        string              `json:"state"` // opening, open, closed or failed
	Message      string              `json:"message,omitempty"`
}

// EventName implements events.Event.
func (ConnectionStateEvent) EventName() string { return EventConnectionState }

// QueryStartedEvent is sent when a statement starts.
type QueryStartedEvent struct {
	ExecutionID    domain.ExecutionID `json:"executionId"`
	SessionID      domain.SessionID   `json:"sessionId"`
	StatementIndex int                `json:"statementIndex"`
	SQL            string             `json:"sql"`
	Kind           string             `json:"kind"`
}

// EventName implements events.Event.
func (QueryStartedEvent) EventName() string { return EventQueryStarted }

// QueryColumnsEvent carries the result header.
type QueryColumnsEvent struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Columns     []domain.Column    `json:"columns"`
}

// EventName implements events.Event.
func (QueryColumnsEvent) EventName() string { return EventQueryColumns }

// QueryRowsEvent carries the first page; later pages are pulled with FetchPage.
type QueryRowsEvent struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	FirstRow    int                `json:"firstRow"`
	Rows        []domain.Row       `json:"rows"`
	Truncated   []TruncatedCell    `json:"truncated"`
	HasMore     bool               `json:"hasMore"`
}

// EventName implements events.Event.
func (QueryRowsEvent) EventName() string { return EventQueryRows }

// QueryProgressEvent tells the UI how many rows the server holds.
type QueryProgressEvent struct {
	ExecutionID  domain.ExecutionID `json:"executionId"`
	RowsBuffered int                `json:"rowsBuffered"`
	HasMore      bool               `json:"hasMore"`
}

// EventName implements events.Event.
func (QueryProgressEvent) EventName() string { return EventQueryProgress }

// QueryDoneEvent ends a successful statement.
type QueryDoneEvent struct {
	ExecutionID  domain.ExecutionID `json:"executionId"`
	RowCount     *int               `json:"rowCount,omitempty"`
	RowsAffected *int64             `json:"rowsAffected,omitempty"`
	DurationMs   int64              `json:"durationMs"`
	HasMore      bool               `json:"hasMore"`
	ForwardOnly  bool               `json:"forwardOnly"`
}

// EventName implements events.Event.
func (QueryDoneEvent) EventName() string { return EventQueryDone }

// QueryFailedEvent ends a failed or cancelled statement.
type QueryFailedEvent struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Error       ErrorBody          `json:"error"`
}

// EventName implements events.Event.
func (QueryFailedEvent) EventName() string { return EventQueryFailed }

// HeartbeatEvent proves the event path is alive.
type HeartbeatEvent struct {
	Seq  int       `json:"seq"`
	Time time.Time `json:"time"`
}

// EventName implements events.Event.
func (HeartbeatEvent) EventName() string { return EventHeartbeat }
