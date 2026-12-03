package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// tsFormat is a fixed-width UTC time, so text comparison in SQL orders like time does.
const tsFormat = "2006-01-02T15:04:05.000000000Z"

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func parseTS(s string) (time.Time, error) { return time.Parse(tsFormat, s) }

// Approvals is the approval repository.
type Approvals struct {
	db *sql.DB
}

// Approvals returns the repository backed by this database.
func (d *DB) Approvals() *Approvals { return &Approvals{db: d.sql} }

// Insert adds a new approval.
func (r *Approvals) Insert(ctx context.Context, a approval.Approval) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO approval (id, connection_id, connection_name, catalog, schema_name, sql, kind, reason, caller,
			status, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, string(a.ConnectionID), a.ConnectionName, a.Database, a.Schema, a.SQL, a.Kind, a.Reason, a.Caller,
		string(a.Status), ts(a.CreatedAt), ts(a.ExpiresAt))
	if err != nil {
		return internal("Could not save the approval request.", err)
	}
	return nil
}

const approvalColumns = `id, connection_id, connection_name, catalog, schema_name, sql, kind, reason, caller, status,
	created_at, expires_at, decided_at, COALESCE(decided_by, ''), used_at`

func scanApproval(row scanner) (approval.Approval, error) {
	var (
		a                approval.Approval
		connID, status   string
		created, expires string
		decided, used    sql.NullString
	)
	if err := row.Scan(&a.ID, &connID, &a.ConnectionName, &a.Database, &a.Schema, &a.SQL, &a.Kind, &a.Reason, &a.Caller,
		&status, &created, &expires, &decided, &a.DecidedBy, &used); err != nil {
		return approval.Approval{}, err
	}
	a.ConnectionID, a.Status = domain.ConnectionID(connID), approval.Status(status)
	var err error
	if a.CreatedAt, err = parseTS(created); err != nil {
		return approval.Approval{}, err
	}
	if a.ExpiresAt, err = parseTS(expires); err != nil {
		return approval.Approval{}, err
	}
	if a.DecidedAt, err = optTS(decided); err != nil {
		return approval.Approval{}, err
	}
	if a.UsedAt, err = optTS(used); err != nil {
		return approval.Approval{}, err
	}
	return a, nil
}

func optTS(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := parseTS(s.String)
	return &t, err
}

// Get returns one approval or NOT_FOUND.
func (r *Approvals) Get(ctx context.Context, id string) (approval.Approval, error) {
	a, err := scanApproval(r.db.QueryRowContext(ctx, `SELECT `+approvalColumns+` FROM approval WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return approval.Approval{}, errs.New(errs.NotFound, "No approval has that id.")
	}
	if err != nil {
		return approval.Approval{}, internal("Could not read the approval.", err)
	}
	return a, nil
}

// List returns approvals newest first.
func (r *Approvals) List(ctx context.Context, f approval.Filter) ([]approval.Approval, error) {
	q, args := `SELECT `+approvalColumns+` FROM approval`, []any{}
	if f.Status != "" {
		q += ` WHERE status = ?`
		args = append(args, string(f.Status))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, internal("Could not read the approvals.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []approval.Approval{}
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, internal("An approval is damaged.", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the approvals.", err)
	}
	return out, nil
}

// Move changes the status in one UPDATE, so only one of several racing callers wins.
func (r *Approvals) Move(ctx context.Context, id string, from, to approval.Status, at time.Time, by string, live bool) (bool, error) {
	set, args := "decided_at = ?, decided_by = ?", []any{string(to), ts(at), by}
	if to == approval.Used {
		set, args = "used_at = ?", []any{string(to), ts(at)}
	}
	q := `UPDATE approval SET status = ?, ` + set + ` WHERE id = ? AND status = ?` //nolint:gosec // set is one of two constants above
	args = append(args, id, string(from))
	if live {
		q += ` AND expires_at > ?`
		args = append(args, ts(at))
	}
	res, err := r.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, internal("Could not update the approval.", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, internal("Could not update the approval.", err)
	}
	return n == 1, nil
}

// AddAudit appends one trail entry.
func (r *Approvals) AddAudit(ctx context.Context, e approval.AuditEntry) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO approval_audit (approval_id, at, event, actor, detail) VALUES (?, ?, ?, ?, ?)`,
		e.ApprovalID, ts(e.At), e.Event, e.Actor, e.Detail)
	if err != nil {
		return internal("Could not write the approval audit entry.", err)
	}
	return nil
}

// Trail returns the audit entries of one approval, oldest first.
func (r *Approvals) Trail(ctx context.Context, id string) ([]approval.AuditEntry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT approval_id, at, event, actor, detail FROM approval_audit WHERE approval_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, internal("Could not read the approval audit trail.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []approval.AuditEntry{}
	for rows.Next() {
		var (
			e  approval.AuditEntry
			at string
		)
		if err := rows.Scan(&e.ApprovalID, &at, &e.Event, &e.Actor, &e.Detail); err != nil {
			return nil, internal("An audit entry is damaged.", err)
		}
		if e.At, err = parseTS(at); err != nil {
			return nil, internal("An audit entry has a bad time.", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the approval audit trail.", err)
	}
	return out, nil
}

// Agent holds what the user decided about agent access: the policy per
// connection and whether the MCP endpoint is on.
type Agent struct {
	db *sql.DB
}

// Agent returns the settings backed by this database.
func (d *DB) Agent() *Agent { return &Agent{db: d.sql} }

// Policy returns the agent policy of a connection. A missing connection is NOT_FOUND.
func (a *Agent) Policy(ctx context.Context, id domain.ConnectionID) (guard.AgentPolicy, error) {
	var p string
	err := a.db.QueryRowContext(ctx, `SELECT agent_policy FROM connection WHERE id = ?`, string(id)).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errs.New(errs.NotFound, "No connection has that id.")
	}
	if err != nil {
		return "", internal("Could not read the agent policy.", err)
	}
	return guard.AgentPolicy(p), nil
}

// Policies returns the policy of every connection.
func (a *Agent) Policies(ctx context.Context) (map[domain.ConnectionID]guard.AgentPolicy, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, agent_policy FROM connection`)
	if err != nil {
		return nil, internal("Could not read the agent policies.", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[domain.ConnectionID]guard.AgentPolicy{}
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, internal("Could not read the agent policies.", err)
		}
		out[domain.ConnectionID(id)] = guard.AgentPolicy(p)
	}
	return out, rows.Err()
}

// SetPolicy changes the agent policy of a connection.
func (a *Agent) SetPolicy(ctx context.Context, id domain.ConnectionID, p guard.AgentPolicy) error {
	switch p {
	case guard.PolicyNone, guard.PolicyRead, guard.PolicyWriteWithApproval:
	default:
		return errs.Newf(errs.InvalidArgument, "Unknown agent policy %q.", p).WithHint("Use none, read or write-with-approval.")
	}
	res, err := a.db.ExecContext(ctx, `UPDATE connection SET agent_policy = ? WHERE id = ?`, string(p), string(id))
	if err != nil {
		return internal("Could not save the agent policy.", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errs.New(errs.NotFound, "No connection has that id.")
	}
	return nil
}

// MCP is the saved state of the MCP endpoint. The token is not here: it is in the secret store.
type MCP struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"` // loopback port of the HTTP endpoint; 0 until first enabled
}

const mcpKey = "mcp"

// MCP returns the saved MCP state (off, no port, when nothing was saved).
func (a *Agent) MCP(ctx context.Context) (MCP, error) {
	var raw string
	err := a.db.QueryRowContext(ctx, `SELECT value_json FROM setting WHERE key = ?`, mcpKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return MCP{}, nil
	}
	if err != nil {
		return MCP{}, internal("Could not read the MCP settings.", err)
	}
	var m MCP
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return MCP{}, internal("The MCP settings are damaged.", err)
	}
	return m, nil
}

// SetMCP saves the MCP state.
func (a *Agent) SetMCP(ctx context.Context, m MCP) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return internal("Could not encode the MCP settings.", err)
	}
	_, err = a.db.ExecContext(ctx, `
		INSERT INTO setting (key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		mcpKey, string(raw), ts(time.Now()))
	if err != nil {
		return internal(fmt.Sprintf("Could not save the MCP settings (%s).", mcpKey), err)
	}
	return nil
}
