package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// MaxWorkspaceBytes is the largest workspace document the store accepts.
const MaxWorkspaceBytes = 8 << 20

// Workspace is the repository of the UI's workspace document.
type Workspace struct {
	db *sql.DB
}

// Workspace returns the repository backed by this database.
func (d *DB) Workspace() *Workspace { return &Workspace{db: d.sql} }

// WorkspaceDoc is the stored document. State is nil and Revision 0 when nothing was saved.
type WorkspaceDoc struct {
	State     json.RawMessage
	Revision  int64
	UpdatedAt time.Time
}

// Get returns the stored document.
func (w *Workspace) Get(ctx context.Context) (WorkspaceDoc, error) {
	var doc WorkspaceDoc
	var state, at string
	err := w.db.QueryRowContext(ctx, `SELECT state_json, revision, updated_at FROM workspace_state WHERE id = 1`).Scan(&state, &doc.Revision, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkspaceDoc{}, nil
	}
	if err != nil {
		return WorkspaceDoc{}, internal("Could not read the saved workspace.", err)
	}
	doc.State = json.RawMessage(state)
	if doc.UpdatedAt, err = time.Parse(time.RFC3339Nano, at); err != nil {
		return WorkspaceDoc{}, internal("The saved workspace is damaged.", err)
	}
	return doc, nil
}

// Save replaces the document and returns the new revision. A non-nil base that is not the
// stored revision is CONFLICT; the check and the write are one statement.
func (w *Workspace) Save(ctx context.Context, state json.RawMessage, base *int64, at time.Time) (int64, error) {
	if len(state) > MaxWorkspaceBytes {
		return 0, errs.New(errs.InvalidArgument, "The workspace state is too large.").WithDetail("field: state")
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, internal("Could not save the workspace.", err)
	}
	defer func() { _ = tx.Rollback() }()
	var cur int64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM workspace_state WHERE id = 1`).Scan(&cur); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, internal("Could not save the workspace.", err)
	}
	if base != nil && *base != cur {
		return 0, errs.New(errs.Conflict, "The workspace was saved by another window since you loaded it.").
			WithHint("Reload the workspace and apply your change again.")
	}
	next := cur + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO workspace_state (id, state_json, revision, updated_at) VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET state_json = excluded.state_json, revision = excluded.revision, updated_at = excluded.updated_at`,
		string(state), next, at.UTC().Format(time.RFC3339Nano)); err != nil {
		return 0, internal("Could not save the workspace.", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, internal("Could not save the workspace.", err)
	}
	return next, nil
}

// ResetAll removes the workspace, settings, history, approvals (and their audit trail) and
// the per-connection AI limits. Chats, presets and providers go through the AI service so
// their keys leave the keychain too. It exists for the end-to-end adapter,
// which needs a clean app between tests; nothing in the product calls it.
func (d *DB) ResetAll(ctx context.Context) error {
	for _, table := range []string{"workspace_state", "setting", "history", "approval_audit", "approval", "ai_context_policy", "task", "saved_query", "conn_group"} {
		if _, err := d.sql.ExecContext(ctx, `DELETE FROM `+table); err != nil { //nolint:gosec // table names come from the fixed list above
			return internal("Could not reset "+table+".", err)
		}
	}
	return nil
}
