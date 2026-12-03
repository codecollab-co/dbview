// Package guard decides whether a statement may run. Every statement from every
// caller (UI, CLI, MCP, AI agent, task) goes through Check before it reaches a
// driver. The package is pure code with no I/O, so it can be tested to death.
//
// The guard is a first layer, not a proof: it reads statement text, and a
// user-defined function can still write. The second layer is the read-only
// database session; the third is a database account without write rights.
package guard

import (
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// CallerType says who is running the statement.
type CallerType string

// The callers the guard knows.
const (
	CallerUI    CallerType = "ui"
	CallerCLI   CallerType = "cli"
	CallerMCP   CallerType = "mcp"
	CallerAgent CallerType = "agent"
	CallerTask  CallerType = "task"
)

// AgentPolicy is the per-connection permission given to agents (MCP and AI chat).
type AgentPolicy string

// The agent policies.
const (
	PolicyNone              AgentPolicy = "none"
	PolicyRead              AgentPolicy = "read"
	PolicyWriteWithApproval AgentPolicy = "write-with-approval"
)

// Caller identifies the caller. Policy matters only for MCP and agent callers.
type Caller struct {
	Type   CallerType
	Policy AgentPolicy
}

// IsAgent reports whether the caller is an AI agent (MCP or the in-app agent), which never gets a writable session without an approval.
func (c Caller) IsAgent() bool { return c.Type == CallerMCP || c.Type == CallerAgent }

// Verdict is the outcome for one statement, ordered by severity.
type Verdict uint8

// Verdicts.
const (
	Allow Verdict = iota
	NeedsApproval
	Block
)

var verdictNames = [...]string{"allow", "needs-approval", "block"}

// String returns the name used in JSON.
func (v Verdict) String() string { return verdictNames[v] }

// MarshalText makes verdicts appear as names in JSON.
func (v Verdict) MarshalText() ([]byte, error) { return []byte(v.String()), nil }

// Classified is one statement with the guard's judgement of it.
type Classified struct {
	SQL      string  `json:"sql"`
	Kind     Kind    `json:"kind"`
	Verdict  Verdict `json:"verdict"`
	Reason   string  `json:"reason,omitempty"`
	Pageable bool    `json:"-"`
}

// Decision is the result of Check.
type Decision struct {
	Statements []Classified
	// Verdict is the most severe verdict of any statement.
	Verdict Verdict
	// BlockCode is the error code to report when Verdict is Block.
	BlockCode errs.Code
	// Reason explains the first statement that is not simply allowed.
	Reason string
}

// MaxStatements is the most statements one call may contain.
const MaxStatements = 100

// Check classifies every statement in sql (read with the rules of dialect) and
// decides, for the connection mode and the caller, whether each may run.
//
// The error is INVALID_ARGUMENT only: no statement at all, or too many. A
// blocked statement is not an error here; it is a Decision with Verdict Block.
func Check(c Caller, mode domain.AccessMode, dialect domain.Dialect, sql string) (Decision, error) {
	if !mode.Valid() {
		return Decision{}, errs.New(errs.InvalidArgument, "The connection has an unknown access mode.")
	}
	if !dialect.Valid() {
		return Decision{}, errs.New(errs.InvalidArgument, "The connection has an unknown SQL dialect.")
	}
	stmts := split(sql, dialect)
	if len(stmts) == 0 {
		return Decision{}, errs.New(errs.InvalidArgument, "There is no SQL to run.").WithHint("The text is empty or only comments.")
	}
	if len(stmts) > MaxStatements {
		return Decision{}, errs.Newf(errs.InvalidArgument, "Too many statements (%d); the limit is %d.", len(stmts), MaxStatements)
	}

	d := Decision{Statements: make([]Classified, len(stmts)), BlockCode: errs.ReadonlyBlocked}
	for i, st := range stmts {
		kind := classify(st, dialect)
		verdict, code, reason := decide(c, mode, kind, len(stmts))
		code, reason = refine(st, kind, verdict, code, reason)
		d.Statements[i] = Classified{SQL: st.sql, Kind: kind, Verdict: verdict, Reason: reason, Pageable: pageable(st) && kind == KindRead}
		if verdict > d.Verdict {
			d.Verdict, d.Reason = verdict, reason
			if verdict == Block {
				d.BlockCode = code
			}
		}
	}
	return d, nil
}

// decide applies the rules. Reads are allowed; everything else (write, ddl,
// admin and unknown) follows the connection mode. Agents are further limited by
// their policy, and CLI and agent callers always need an explicit approval for
// anything that is not a read.
func decide(c Caller, mode domain.AccessMode, kind Kind, count int) (Verdict, errs.Code, string) {
	if c.IsAgent() {
		if count > 1 {
			return Block, errs.PermissionDenied, "Agents may run one statement per call."
		}
		switch c.Policy {
		case PolicyRead:
			if kind != KindRead {
				return Block, errs.PermissionDenied, "This connection lets agents read only."
			}
		case PolicyWriteWithApproval:
			// handled below: writes need approval at least
		default: // PolicyNone and anything unrecognised
			return Block, errs.PermissionDenied, "Agents may not use this connection."
		}
	}
	if kind == KindRead {
		return Allow, "", ""
	}

	what := "a " + kind.String() + " statement"
	switch kind {
	case KindAdmin:
		what = "an admin statement"
	case KindUnknown:
		what = "an unrecognised statement"
	}
	switch mode {
	case domain.ModeReadOnly:
		return Block, errs.ReadonlyBlocked, "This connection is read-only and the statement is " + what + "."
	case domain.ModeAsk:
		return NeedsApproval, "", "The statement is " + what + " and this connection asks before running those."
	}
	// Full mode: the connection allows it, but CLI and agent callers still confirm.
	if c.Type == CallerCLI || c.IsAgent() {
		return NeedsApproval, "", "The statement is " + what + " and needs an explicit confirmation."
	}
	return Allow, "", ""
}
