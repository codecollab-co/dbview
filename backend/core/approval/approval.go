// Package approval holds the pending actions an agent may not run on its own.
//
// A statement that the Guard says needs approval becomes a pending Approval
// with the exact SQL. A person approves or rejects it (CLI or app, never over
// MCP). An approved one can be used once, within its lifetime, for exactly that
// SQL on exactly that connection. Every step is written to an audit trail.
package approval

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// DefaultTTL is how long a request waits for a decision, and how long an approval stays usable.
const DefaultTTL = 5 * time.Minute

// Status is where an approval is in its life.
type Status string

// The statuses. Pending moves to approved, rejected or expired; approved moves to used or expired.
const (
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
	Expired  Status = "expired"
	Used     Status = "used"
)

// Approval is one request to run one statement.
type Approval struct {
	ID             string              `json:"id"`
	ConnectionID   domain.ConnectionID `json:"connectionId"`
	ConnectionName string              `json:"connectionName"`
	Database       string              `json:"database,omitempty"`
	Schema         string              `json:"schema,omitempty"`
	SQL            string              `json:"sql"`
	Kind           string              `json:"kind,omitempty"` // write, ddl, admin or unknown
	Reason         string              `json:"reason,omitempty"`
	Caller         string              `json:"caller"`
	Status         Status              `json:"status"`
	CreatedAt      time.Time           `json:"createdAt"`
	ExpiresAt      time.Time           `json:"expiresAt"`
	DecidedAt      *time.Time          `json:"decidedAt,omitempty"`
	DecidedBy      string              `json:"decidedBy,omitempty"`
	UsedAt         *time.Time          `json:"usedAt,omitempty"`
}

// AuditEntry is one step in an approval's life.
type AuditEntry struct {
	ApprovalID string    `json:"approvalId"`
	At         time.Time `json:"at"`
	Event      string    `json:"event"` // requested, approved, rejected, expired, used, refused
	Actor      string    `json:"actor"`
	Detail     string    `json:"detail,omitempty"`
}

// Filter selects approvals. An empty Status means all; Limit 0 means 50.
type Filter struct {
	Status Status
	Limit  int
}

// Store keeps approvals. Move must be atomic: of two callers racing to move the
// same approval out of the same status, exactly one gets true.
type Store interface {
	Insert(ctx context.Context, a Approval) error
	// Get returns NOT_FOUND for an unknown id.
	Get(ctx context.Context, id string) (Approval, error)
	// List returns newest first.
	List(ctx context.Context, f Filter) ([]Approval, error)
	// Move sets status to `to` when the approval is currently `from`, and, when
	// live is true, has not expired at time `at`. It reports whether it moved.
	Move(ctx context.Context, id string, from, to Status, at time.Time, by string, live bool) (bool, error)
	AddAudit(ctx context.Context, e AuditEntry) error
	Trail(ctx context.Context, id string) ([]AuditEntry, error)
}

// Service is the approval workflow.
type Service struct {
	store Store
	ids   domain.IDGenerator
	now   func() time.Time
	ttl   time.Duration
}

// New returns a Service with the default lifetime.
func New(store Store, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{store: store, ids: ids, now: now, ttl: DefaultTTL}
}

// NewRequest describes the statement to approve.
type NewRequest struct {
	ConnectionID   domain.ConnectionID
	ConnectionName string
	Database       string
	Schema         string
	SQL            string
	Kind           string
	Reason         string
	Caller         string
}

// Request records a pending approval. Asking again for the same statement on
// the same connection while one is still pending returns that one.
func (s *Service) Request(ctx context.Context, r NewRequest) (Approval, error) {
	if r.ConnectionID == "" || r.SQL == "" || r.Caller == "" {
		return Approval{}, errs.New(errs.InvalidArgument, "An approval needs a connection, the SQL and the caller.")
	}
	pending, err := s.List(ctx, Filter{Status: Pending, Limit: 200})
	if err != nil {
		return Approval{}, err
	}
	for _, p := range pending {
		if p.ConnectionID == r.ConnectionID && p.SQL == r.SQL && p.Database == r.Database && p.Schema == r.Schema {
			return p, nil
		}
	}
	now := s.now().UTC()
	a := Approval{
		ID: s.ids.New(), ConnectionID: r.ConnectionID, ConnectionName: r.ConnectionName, Database: r.Database,
		Schema: r.Schema, SQL: r.SQL, Kind: r.Kind, Reason: r.Reason, Caller: r.Caller,
		Status: Pending, CreatedAt: now, ExpiresAt: now.Add(s.ttl),
	}
	if err := s.store.Insert(ctx, a); err != nil {
		return Approval{}, err
	}
	return a, s.audit(ctx, a.ID, "requested", r.Caller, r.Kind)
}

// Get returns one approval; a pending or approved one past its time becomes expired.
func (s *Service) Get(ctx context.Context, id string) (Approval, error) {
	a, err := s.store.Get(ctx, id)
	if err != nil {
		return Approval{}, err
	}
	return s.expire(ctx, a)
}

// List returns approvals newest first, expiring stale ones on the way.
func (s *Service) List(ctx context.Context, f Filter) ([]Approval, error) {
	// Expire first so a status filter sees the current state.
	all, err := s.store.List(ctx, Filter{Limit: 500})
	if err != nil {
		return nil, err
	}
	out := []Approval{}
	for _, a := range all {
		if a, err = s.expire(ctx, a); err != nil {
			return nil, err
		}
		if f.Status == "" || a.Status == f.Status {
			out = append(out, a)
		}
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Approve lets the pending statement run once. by names the person or surface.
func (s *Service) Approve(ctx context.Context, id, by string) (Approval, error) {
	return s.decide(ctx, id, Approved, by)
}

// Reject refuses the pending statement.
func (s *Service) Reject(ctx context.Context, id, by string) (Approval, error) {
	return s.decide(ctx, id, Rejected, by)
}

func (s *Service) decide(ctx context.Context, id string, to Status, by string) (Approval, error) {
	if by == "" {
		return Approval{}, errs.New(errs.InvalidArgument, "A decision needs to say who made it.")
	}
	if _, err := s.Get(ctx, id); err != nil { // also settles an expiry, so the answer below is accurate
		return Approval{}, err
	}
	moved, err := s.store.Move(ctx, id, Pending, to, s.now().UTC(), by, true)
	if err != nil {
		return Approval{}, err
	}
	if !moved {
		a, _ := s.Get(ctx, id)
		return a, errs.Newf(errs.Conflict, "This approval is %s and can no longer be decided.", a.Status).
			WithHint("Ask the agent to request it again.")
	}
	if err := s.audit(ctx, id, string(to), by, ""); err != nil {
		return Approval{}, err
	}
	return s.Get(ctx, id)
}

// Consume uses an approved statement. It succeeds once, for exactly this
// connection, database, schema and SQL (the same text means something else in
// another database); every other case is an error and leaves nothing behind
// that could be used later.
func (s *Service) Consume(ctx context.Context, id string, connection domain.ConnectionID, database, schema, sql string) error {
	a, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	switch a.Status {
	case Approved:
	case Pending:
		return errs.New(errs.NeedsApproval, "This approval has not been decided yet.").
			WithNextAction("wait_for_approval").WithHint("Ask the user to run `dbview approvals approve " + id + "`.").AsRetryable()
	case Rejected:
		return errs.New(errs.PermissionDenied, "The user rejected this statement.").WithNextAction("stop")
	case Expired:
		return errs.New(errs.Conflict, "This approval has expired.").WithNextAction("request_again")
	default:
		return errs.New(errs.Conflict, "This approval was already used; each approval runs once.").WithNextAction("request_again")
	}
	if a.ConnectionID != connection || a.Database != database || a.Schema != schema || a.SQL != sql {
		_ = s.audit(ctx, id, "refused", "mcp", "the statement, connection, database or schema differs from the approved one")
		return errs.New(errs.PermissionDenied, "This approval is for a different statement, connection, database or schema.").
			WithHint("Send exactly the approved SQL on the approved connection, database and schema.")
	}
	moved, err := s.store.Move(ctx, id, Approved, Used, s.now().UTC(), a.Caller, true)
	if err != nil {
		return err
	}
	if !moved { // lost a race with another use, or it expired a moment ago
		return errs.New(errs.Conflict, "This approval was already used or has expired.").WithNextAction("request_again")
	}
	return s.audit(ctx, id, "used", a.Caller, "")
}

// Trail returns the audit entries of an approval, oldest first.
func (s *Service) Trail(ctx context.Context, id string) ([]AuditEntry, error) {
	return s.store.Trail(ctx, id)
}

// expire turns a pending or approved approval past its time into expired.
func (s *Service) expire(ctx context.Context, a Approval) (Approval, error) {
	if (a.Status != Pending && a.Status != Approved) || s.now().Before(a.ExpiresAt) {
		return a, nil
	}
	moved, err := s.store.Move(ctx, a.ID, a.Status, Expired, s.now().UTC(), "system", false)
	if err != nil {
		return a, err
	}
	if moved {
		if err := s.audit(ctx, a.ID, "expired", "system", ""); err != nil {
			return a, err
		}
	}
	return s.store.Get(ctx, a.ID)
}

func (s *Service) audit(ctx context.Context, id, event, actor, detail string) error {
	return s.store.AddAudit(ctx, AuditEntry{ApprovalID: id, At: s.now().UTC(), Event: event, Actor: actor, Detail: detail})
}
