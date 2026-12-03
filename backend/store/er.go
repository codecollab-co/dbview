package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/er"
	"github.com/codecollab-co/dbview/core/errs"
)

// ERDiagrams is the saved-diagram repository.
type ERDiagrams struct{ db *sql.DB }

// ERDiagrams returns the repository backed by this database.
func (d *DB) ERDiagrams() *ERDiagrams { return &ERDiagrams{db: d.sql} }

const erColumns = `id, connection_id, name, database, schema, state_json, created_at, updated_at`

func scanDiagram(sc interface{ Scan(...any) error }) (er.Diagram, error) {
	var d er.Diagram
	var conn, state, created, updated string
	if err := sc.Scan(&d.ID, &conn, &d.Name, &d.Database, &d.Schema, &state, &created, &updated); err != nil {
		return d, err
	}
	d.ConnectionID, d.State = domain.ConnectionID(conn), json.RawMessage(state)
	var err error
	if d.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return d, err
	}
	d.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return d, err
}

// List returns the diagrams, newest change first.
func (r *ERDiagrams) List(ctx context.Context, connection domain.ConnectionID) ([]er.Diagram, error) {
	q, args := `SELECT `+erColumns+` FROM er_diagram`, []any{}
	if connection != "" {
		q, args = q+` WHERE connection_id = ?`, append(args, string(connection))
	}
	rows, err := r.db.QueryContext(ctx, q+` ORDER BY updated_at DESC, name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, internal("Could not read the saved diagrams.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []er.Diagram{}
	for rows.Next() {
		d, err := scanDiagram(rows)
		if err != nil {
			return nil, internal("A saved diagram is damaged.", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the saved diagrams.", err)
	}
	return out, nil
}

// Get returns one diagram.
func (r *ERDiagrams) Get(ctx context.Context, id string) (er.Diagram, error) {
	d, err := scanDiagram(r.db.QueryRowContext(ctx, `SELECT `+erColumns+` FROM er_diagram WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, errs.New(errs.NotFound, "No saved diagram has that id.")
	}
	if err != nil {
		return d, internal("Could not read the saved diagram.", err)
	}
	return d, nil
}

// Save inserts or updates by id.
func (r *ERDiagrams) Save(ctx context.Context, d er.Diagram) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO er_diagram (`+erColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, database = excluded.database, schema = excluded.schema,
		state_json = excluded.state_json, updated_at = excluded.updated_at`,
		d.ID, string(d.ConnectionID), d.Name, d.Database, d.Schema, string(d.State), d.CreatedAt.UTC().Format(time.RFC3339Nano), d.UpdatedAt.UTC().Format(time.RFC3339Nano))
	var se *sqlite.Error
	if errors.As(err, &se) && strings.Contains(err.Error(), "UNIQUE") {
		return errs.New(errs.Conflict, "Another diagram of this connection already has that name.").WithDetail("field: name")
	}
	if err != nil {
		return internal("Could not save the diagram.", err)
	}
	return nil
}

// Delete removes a diagram.
func (r *ERDiagrams) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM er_diagram WHERE id = ?`, id)
	if err != nil {
		return internal("Could not delete the diagram.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "No saved diagram has that id.")
	}
	return nil
}
