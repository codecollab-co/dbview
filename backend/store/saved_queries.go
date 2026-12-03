package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

// SavedQueries is the saved-query repository.
type SavedQueries struct {
	db *sql.DB
}

// SavedQueries returns the repository backed by this database.
func (d *DB) SavedQueries() *SavedQueries { return &SavedQueries{db: d.sql} }

const savedColumns = `q.id, COALESCE(q.connection_id, ''), COALESCE(c.name, ''), q.folder, q.name, q.sql, q.created_at, q.updated_at`

const savedFrom = ` FROM saved_query q LEFT JOIN connection c ON c.id = q.connection_id`

func scanSaved(row scanner) (query.SavedQuery, error) {
	var (
		q                query.SavedQuery
		conn             string
		created, updated string
	)
	if err := row.Scan(&q.ID, &conn, &q.ConnectionName, &q.Folder, &q.Name, &q.SQL, &created, &updated); err != nil {
		return query.SavedQuery{}, err
	}
	q.ConnectionID = domain.ConnectionID(conn)
	var err error
	if q.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return query.SavedQuery{}, fmt.Errorf("saved query %s: created_at: %w", q.ID, err)
	}
	if q.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return query.SavedQuery{}, fmt.Errorf("saved query %s: updated_at: %w", q.ID, err)
	}
	return q, nil
}

// List returns saved queries ordered by folder and name. A filter with an empty
// ConnectionID returns all of them.
func (r *SavedQueries) List(ctx context.Context, f query.SavedFilter) ([]query.SavedQuery, error) {
	q := `SELECT ` + savedColumns + savedFrom
	var args []any
	if f.ConnectionID != "" {
		q += ` WHERE q.connection_id = ?`
		args = append(args, string(f.ConnectionID))
	}
	q += ` ORDER BY q.folder COLLATE NOCASE, q.name COLLATE NOCASE`
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal("Could not read the saved queries.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []query.SavedQuery{}
	for rows.Next() {
		sq, err := scanSaved(rows)
		if err != nil {
			return nil, internal("A saved query is damaged.", err)
		}
		out = append(out, sq)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the saved queries.", err)
	}
	return out, nil
}

// Get returns one saved query by id, or NOT_FOUND.
func (r *SavedQueries) Get(ctx context.Context, id string) (query.SavedQuery, error) {
	sq, err := scanSaved(r.db.QueryRowContext(ctx, `SELECT `+savedColumns+savedFrom+` WHERE q.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return query.SavedQuery{}, errs.New(errs.NotFound, "No saved query has that id.")
	}
	if err != nil {
		return query.SavedQuery{}, internal("Could not read the saved query.", err)
	}
	return sq, nil
}

// Save inserts or updates by id. A name that is already used in the same
// connection and folder is CONFLICT.
func (r *SavedQueries) Save(ctx context.Context, q query.SavedQuery) error {
	var conn any
	if q.ConnectionID != "" {
		conn = string(q.ConnectionID)
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO saved_query (id, connection_id, folder, name, sql, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET connection_id = excluded.connection_id, folder = excluded.folder,
			name = excluded.name, sql = excluded.sql, updated_at = excluded.updated_at`,
		q.ID, conn, q.Folder, q.Name, q.SQL,
		q.CreatedAt.UTC().Format(time.RFC3339Nano), q.UpdatedAt.UTC().Format(time.RFC3339Nano))
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqliteConstraintUnique {
		return errs.Newf(errs.Conflict, "A saved query called %q already exists there.", q.Name)
	}
	if err != nil {
		return internal("Could not save the query.", err)
	}
	return nil
}

// Delete removes a saved query, or returns NOT_FOUND.
func (r *SavedQueries) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM saved_query WHERE id = ?`, id)
	if err != nil {
		return internal("Could not delete the saved query.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "No saved query has that id.")
	}
	return nil
}
