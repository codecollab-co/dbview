// Package errs defines the error type shared by every layer and surface.
//
// Callers branch on Code, never on message text. The code set is part of the
// API contract (see _design_docs/03-backend-api.md).
package errs

import (
	"context"
	"errors"
	"fmt"
)

// Code is a stable, machine-readable error code.
type Code string

// The full set of error codes. Adding one is an additive contract change.
const (
	InvalidArgument     Code = "INVALID_ARGUMENT"
	NotFound            Code = "NOT_FOUND"
	Conflict            Code = "CONFLICT"
	Cancelled           Code = "CANCELLED"
	Timeout             Code = "TIMEOUT"
	ConnFailed          Code = "CONN_FAILED"
	AuthFailed          Code = "AUTH_FAILED"
	TunnelFailed        Code = "TUNNEL_FAILED"
	SessionBusy         Code = "SESSION_BUSY"
	SessionClosed       Code = "SESSION_CLOSED"
	ReadonlyBlocked     Code = "READONLY_BLOCKED"
	PermissionDenied    Code = "PERMISSION_DENIED"
	DatabaseError       Code = "DATABASE_ERROR"
	NeedsApproval       Code = "NEEDS_APPROVAL"
	NotSupported        Code = "NOT_SUPPORTED"
	SyntaxError         Code = "SYNTAX_ERROR"
	ConstraintViolation Code = "CONSTRAINT_VIOLATION"
	NoPrimaryKey        Code = "NO_PRIMARY_KEY"
	DriverMissing       Code = "DRIVER_MISSING"
	JavaMissing         Code = "JAVA_MISSING"
	SecretUnavailable   Code = "SECRET_UNAVAILABLE"
	AIProviderError     Code = "AI_PROVIDER_ERROR"
	AIRateLimited       Code = "AI_RATE_LIMITED"
	TaskFailed          Code = "TASK_FAILED"
	Internal            Code = "INTERNAL"
)

// ExitCode maps a code to the process exit code documented for the CLI.
//
//	0 ok, 1 general, 2 invalid arguments, 3 connection or tunnel failure,
//	4 blocked by policy, 5 not found, 6 cancelled or timed out.
func (c Code) ExitCode() int {
	switch c {
	case InvalidArgument:
		return 2
	case ConnFailed, AuthFailed, TunnelFailed, DriverMissing, JavaMissing:
		return 3
	case ReadonlyBlocked, NeedsApproval, PermissionDenied:
		return 4
	case NotFound:
		return 5
	case Cancelled, Timeout:
		return 6
	default:
		return 1
	}
}

// Error is the error type returned by core services.
type Error struct {
	Code       Code
	Message    string // safe to show to the user
	Detail     string // technical detail; must never contain secrets
	Hint       string // what the user can try
	NextAction string // machine-readable suggestion, e.g. "change_mode"
	Risk       string // "read", "write", "ddl", "admin" when relevant
	Retryable  bool
	Cause      error // never sent over the wire
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

// New returns an error with a code and a user-safe message.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Newf is New with a formatted message.
func Newf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Wrap attaches a cause. The cause stays inside the process.
func Wrap(code Code, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

// WithDetail returns a copy with technical detail.
func (e *Error) WithDetail(detail string) *Error { c := *e; c.Detail = detail; return &c }

// WithHint returns a copy with a hint for the user.
func (e *Error) WithHint(hint string) *Error { c := *e; c.Hint = hint; return &c }

// WithNextAction returns a copy with a machine-readable next action.
func (e *Error) WithNextAction(action string) *Error { c := *e; c.NextAction = action; return &c }

// WithRisk returns a copy that names the kind of action that was blocked.
func (e *Error) WithRisk(risk string) *Error { c := *e; c.Risk = risk; return &c }

// AsRetryable returns a copy marked as safe to retry.
func (e *Error) AsRetryable() *Error { c := *e; c.Retryable = true; return &c }

// As finds an *Error anywhere in the chain.
func As(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// CodeOf returns the code of err. Context cancellation and deadline errors are
// translated; anything unknown is Internal.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	if e, ok := As(err); ok {
		return e.Code
	}
	switch {
	case errors.Is(err, context.Canceled):
		return Cancelled
	case errors.Is(err, context.DeadlineExceeded):
		return Timeout
	}
	return Internal
}

// From converts any error into an *Error, so adapters have one shape to
// serialise. Unknown errors become Internal with a generic message; the
// original stays as Cause and is never exposed.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := As(err); ok {
		return e
	}
	switch CodeOf(err) {
	case Cancelled:
		return Wrap(Cancelled, "The operation was cancelled.", err)
	case Timeout:
		return Wrap(Timeout, "The operation timed out.", err).AsRetryable()
	}
	return Wrap(Internal, "Something went wrong inside DBView.", err)
}
