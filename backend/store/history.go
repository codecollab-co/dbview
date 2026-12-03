package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

// History is the operation-log repository.
type History struct {
	db *sql.DB
}

// History returns the repository backed by this database.
func (d *DB) History() *History { return &History{db: d.sql} }

// Add appends an entry.
func (h *History) Add(ctx context.Context, e query.HistoryEntry) error {
	var connID any
	if e.ConnectionID != "" {
		connID = string(e.ConnectionID)
	}
	var errCode, errMsg any
	if e.ErrorCode != "" {
		errCode, errMsg = e.ErrorCode, e.ErrorMessage
	}
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO history (id, at, connection_id, connection_name, catalog, schema_name, kind, sql, status,
			duration_ms, rows, error_code, error_message, caller)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.At.UTC().Format(time.RFC3339Nano), connID, e.ConnectionName, e.Catalog, e.Schema, e.Kind, e.SQL,
		e.Status, e.DurationMs, e.Rows, errCode, errMsg, e.Caller)
	if err != nil {
		return internal("Could not write to the history.", err)
	}
	return nil
}

// List returns entries newest first, optionally for one connection.
func (h *History) List(ctx context.Context, f query.HistoryFilter) ([]query.HistoryEntry, error) {
	q := `SELECT id, at, COALESCE(connection_id, ''), connection_name, catalog, schema_name, kind, sql, status,
		duration_ms, rows, COALESCE(error_code, ''), COALESCE(error_message, ''), caller FROM history`
	var args []any
	var where []string
	add := func(cond string, a ...any) { where, args = append(where, cond), append(args, a...) }
	if f.ConnectionID != "" {
		add(`connection_id = ?`, string(f.ConnectionID))
	}
	if f.Search != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Search) + "%"
		add(`(sql LIKE ? ESCAPE '\' OR connection_name LIKE ? ESCAPE '\' OR COALESCE(error_message, '') LIKE ? ESCAPE '\')`, like, like, like)
	}
	for col, v := range map[string]string{"status": f.Status, "kind": f.Kind, "caller": f.Caller} {
		if v != "" {
			add(col+` = ?`, v)
		}
	}
	if !f.Since.IsZero() {
		add(`at >= ?`, f.Since.UTC().Format(time.RFC3339Nano))
	}
	if !f.Until.IsZero() {
		add(`at < ?`, f.Until.UTC().Format(time.RFC3339Nano))
	}
	if f.BeforeID != "" {
		at := f.BeforeAt.UTC().Format(time.RFC3339Nano)
		add(`(at < ? OR (at = ? AND id < ?))`, at, at, f.BeforeID)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `) //nolint:gosec // the fragments are constants in this function; every value is bound with ?
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	q += ` ORDER BY at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := h.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal("Could not read the history.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []query.HistoryEntry{}
	for rows.Next() {
		var (
			e      query.HistoryEntry
			connID string
			at     string
			n      sql.NullInt64
		)
		if err := rows.Scan(&e.ID, &at, &connID, &e.ConnectionName, &e.Catalog, &e.Schema, &e.Kind, &e.SQL, &e.Status,
			&e.DurationMs, &n, &e.ErrorCode, &e.ErrorMessage, &e.Caller); err != nil {
			return nil, internal("A history entry is damaged.", err)
		}
		e.ConnectionID = domain.ConnectionID(connID)
		if e.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, internal(fmt.Sprintf("History entry %s has a bad time.", e.ID), err)
		}
		if n.Valid {
			v := n.Int64
			e.Rows = &v
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not read the history.", err)
	}
	return out, nil
}
