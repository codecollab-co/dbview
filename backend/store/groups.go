package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Groups is the connection-group repository.
type Groups struct {
	db *sql.DB
}

// Groups returns the repository backed by this database.
func (d *DB) Groups() *Groups { return &Groups{db: d.sql} }

// List returns the groups in tree order.
func (r *Groups) List(ctx context.Context) ([]domain.Group, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, color, collapsed, position FROM conn_group ORDER BY position, name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the groups.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Group{}
	for rows.Next() {
		var g domain.Group
		var id string
		var collapsed int
		if err := rows.Scan(&id, &g.Name, &g.Color, &collapsed, &g.Position); err != nil {
			return nil, internal("A group is damaged.", err)
		}
		g.ID, g.Collapsed = domain.GroupID(id), collapsed != 0
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the groups.", err)
	}
	return out, nil
}

// Save inserts or updates a group by id. The position of an existing group is not changed here.
func (r *Groups) Save(ctx context.Context, g domain.Group) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO conn_group (id, name, color, collapsed, position) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, color = excluded.color, collapsed = excluded.collapsed`,
		string(g.ID), g.Name, g.Color, boolInt(g.Collapsed), g.Position)
	if err != nil {
		return internal("Could not save the group.", err)
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Delete removes a group; its connections become ungrouped (the foreign key does it).
func (r *Groups) Delete(ctx context.Context, id domain.GroupID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM conn_group WHERE id = ?`, string(id))
	if err != nil {
		return internal("Could not delete the group.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "No group has that id.")
	}
	return nil
}

// MoveConnections puts the connections into the group (empty means ungrouped), before beforeID (a connection
// already in that group; empty means at the end), and renumbers the group. The order of ids is kept.
func (r *Groups) MoveConnections(ctx context.Context, ids []domain.ConnectionID, group domain.GroupID, beforeID domain.ConnectionID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal("Could not move the connections.", err)
	}
	defer func() { _ = tx.Rollback() }()
	var target any
	if group != "" {
		target = string(group)
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM conn_group WHERE id = ?`, target).Scan(&n); err != nil {
			return internal("Could not move the connections.", err)
		}
		if n == 0 {
			return errs.New(errs.NotFound, "No group has that id.").WithDetail("field: groupId")
		}
	}
	for _, id := range ids {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM connection WHERE id = ?`, string(id)).Scan(&n); err != nil {
			return internal("Could not move the connections.", err)
		}
		if n == 0 {
			return errs.New(errs.NotFound, "No connection has that id.").WithDetail("field: ids")
		}
	}
	siblings, err := idsIn(ctx, tx, `SELECT id FROM connection WHERE group_id IS ? ORDER BY position, name COLLATE NOCASE`, target)
	if err != nil {
		return err
	}
	order, err := placed(siblings, toStrings(ids), string(beforeID))
	if err != nil {
		return err
	}
	for i, id := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE connection SET group_id = ?, position = ? WHERE id = ?`, target, i, id); err != nil {
			var se *sqlite.Error
			if errors.As(err, &se) && se.Code() == sqliteConstraintUnique {
				return errs.New(errs.Conflict, "A connection with that name is already in the group.")
			}
			return internal("Could not move the connections.", err)
		}
	}
	return commit(tx, "Could not move the connections.")
}

// MoveGroups puts the groups before beforeID (empty means at the end) and renumbers all groups.
func (r *Groups) MoveGroups(ctx context.Context, ids []domain.GroupID, beforeID domain.GroupID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal("Could not move the groups.", err)
	}
	defer func() { _ = tx.Rollback() }()
	all, err := idsIn(ctx, tx, `SELECT id FROM conn_group ORDER BY position, name COLLATE NOCASE`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !slices.Contains(all, string(id)) {
			return errs.New(errs.NotFound, "No group has that id.").WithDetail("field: ids")
		}
	}
	order, err := placed(all, groupStrings(ids), string(beforeID))
	if err != nil {
		return err
	}
	for i, id := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE conn_group SET position = ? WHERE id = ?`, i, id); err != nil {
			return internal("Could not move the groups.", err)
		}
	}
	return commit(tx, "Could not move the groups.")
}

func commit(tx *sql.Tx, msg string) error {
	if err := tx.Commit(); err != nil {
		return internal(msg, err)
	}
	return nil
}

func idsIn(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal("Could not read the order.", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, internal("Could not read the order.", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// placed returns siblings without moved, with moved inserted before beforeID (at the end when empty).
func placed(siblings, moved []string, beforeID string) ([]string, error) {
	rest := slices.DeleteFunc(slices.Clone(siblings), func(s string) bool { return slices.Contains(moved, s) })
	at := len(rest)
	if beforeID != "" {
		if at = slices.Index(rest, beforeID); at < 0 {
			return nil, errs.New(errs.InvalidArgument, "The item to place before is not in that group, or is being moved.").WithDetail("field: beforeId")
		}
	}
	return slices.Concat(rest[:at], moved, rest[at:]), nil
}

func toStrings(ids []domain.ConnectionID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

func groupStrings(ids []domain.GroupID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}
