package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// sqliteConstraintUnique is SQLITE_CONSTRAINT_UNIQUE.
const sqliteConstraintUnique = 2067

// Connections is the connection repository.
type Connections struct {
	db *sql.DB
}

// Connections returns the repository backed by this database.
func (d *DB) Connections() *Connections { return &Connections{db: d.sql} }

const connectionColumns = `id, name, type_id, color, environment, mode, host, port, database, username,
	secret_ref, options_json, tls_json, COALESCE(group_id, ''), pos, created_at, updated_at`

// connectionSource numbers the connections of each group (or of the ungrouped ones) in tree order, so a connection that
// was never dragged still reports its real place instead of the stored 0.
const connectionSource = `(SELECT *, ROW_NUMBER() OVER (PARTITION BY group_id ORDER BY position, name COLLATE NOCASE) - 1 AS pos FROM connection)`

// tlsJSON is how the TLS setting is stored: an object, so more fields can be added.
type tlsJSON struct {
	Mode domain.TLSMode `json:"mode"`
}

type scanner interface{ Scan(dest ...any) error }

func scanConnection(row scanner) (domain.Connection, error) {
	var (
		c                      domain.Connection
		id, mode, group        string
		optionsRaw, tlsRaw     string
		createdRaw, updatedRaw string
	)
	if err := row.Scan(&id, &c.Name, &c.TypeID, &c.Color, &c.Environment, &mode, &c.Host, &c.Port,
		&c.Database, &c.User, &c.SecretRef, &optionsRaw, &tlsRaw, &group, &c.Position, &createdRaw, &updatedRaw); err != nil {
		return domain.Connection{}, err
	}
	c.ID, c.Mode, c.GroupID = domain.ConnectionID(id), domain.AccessMode(mode), domain.GroupID(group)

	if err := json.Unmarshal([]byte(optionsRaw), &c.Options); err != nil {
		return domain.Connection{}, fmt.Errorf("connection %s: options: %w", id, err)
	}
	if len(c.Options) == 0 {
		c.Options = nil
	}
	var t tlsJSON
	if err := json.Unmarshal([]byte(tlsRaw), &t); err != nil {
		return domain.Connection{}, fmt.Errorf("connection %s: tls: %w", id, err)
	}
	c.TLS = t.Mode
	if c.TLS == "" {
		c.TLS = domain.TLSPrefer
	}
	var err error
	if c.CreatedAt, err = time.Parse(time.RFC3339Nano, createdRaw); err != nil {
		return domain.Connection{}, fmt.Errorf("connection %s: created_at: %w", id, err)
	}
	if c.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedRaw); err != nil {
		return domain.Connection{}, fmt.Errorf("connection %s: updated_at: %w", id, err)
	}
	return c, nil
}

func internal(msg string, err error) error { return errs.Wrap(errs.Internal, msg, err) }

// List returns all connections in tree order: by position (set by dragging), then by name.
func (r *Connections) List(ctx context.Context) ([]domain.Connection, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+connectionColumns+` FROM `+connectionSource+` ORDER BY position, name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the saved connections.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, internal("A saved connection is damaged.", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the saved connections.", err)
	}
	return out, nil
}

// Get returns a connection by id.
func (r *Connections) Get(ctx context.Context, id domain.ConnectionID) (domain.Connection, error) {
	return r.one(ctx, `WHERE id = ?`, string(id), "No connection has that id.")
}

// FindByName returns a connection by name, ignoring case.
func (r *Connections) FindByName(ctx context.Context, name string) (domain.Connection, error) {
	return r.one(ctx, `WHERE name = ? COLLATE NOCASE ORDER BY group_id IS NULL DESC LIMIT 1`, name, "No connection has that name.")
}

func (r *Connections) one(ctx context.Context, where, arg, notFound string) (domain.Connection, error) {
	c, err := scanConnection(r.db.QueryRowContext(ctx, `SELECT `+connectionColumns+` FROM `+connectionSource+` `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Connection{}, errs.New(errs.NotFound, notFound)
	}
	if err != nil {
		return domain.Connection{}, internal("Could not read the saved connection.", err)
	}
	return c, nil
}

// Save inserts or updates a connection by id. Group and position are not touched.
func (r *Connections) Save(ctx context.Context, c domain.Connection) error {
	opts := c.Options
	if opts == nil {
		opts = map[string]string{}
	}
	optionsRaw, err := json.Marshal(opts)
	if err != nil {
		return internal("Could not encode the connection options.", err)
	}
	tlsRaw, err := json.Marshal(tlsJSON{Mode: c.TLS})
	if err != nil {
		return internal("Could not encode the TLS settings.", err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO connection (id, name, type_id, color, environment, mode, host, port, database, username,
			secret_ref, options_json, tls_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, type_id=excluded.type_id, color=excluded.color, environment=excluded.environment,
			mode=excluded.mode, host=excluded.host, port=excluded.port, database=excluded.database,
			username=excluded.username, secret_ref=excluded.secret_ref, options_json=excluded.options_json,
			tls_json=excluded.tls_json, updated_at=excluded.updated_at`,
		string(c.ID), c.Name, c.TypeID, c.Color, c.Environment, string(c.Mode), c.Host, c.Port, c.Database, c.User,
		c.SecretRef, string(optionsRaw), string(tlsRaw),
		c.CreatedAt.UTC().Format(time.RFC3339Nano), c.UpdatedAt.UTC().Format(time.RFC3339Nano))
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqliteConstraintUnique {
		return errs.Newf(errs.Conflict, "A connection called %q already exists.", c.Name)
	}
	if err != nil {
		return internal("Could not save the connection.", err)
	}
	return nil
}

// Delete removes a connection by id.
func (r *Connections) Delete(ctx context.Context, id domain.ConnectionID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM connection WHERE id = ?`, string(id))
	if err != nil {
		return internal("Could not delete the connection.", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errs.New(errs.NotFound, "No connection has that id.")
	}
	return nil
}
