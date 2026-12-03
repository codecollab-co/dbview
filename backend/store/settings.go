package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// Settings is the settings repository.
type Settings struct {
	db *sql.DB
}

// Settings returns the repository backed by this database.
func (d *DB) Settings() *Settings { return &Settings{db: d.sql} }

// Get returns the stored JSON text, or NOT_FOUND.
func (r *Settings) Get(ctx context.Context, key string) (string, error) {
	var v string
	err := r.db.QueryRowContext(ctx, `SELECT value_json FROM setting WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errs.New(errs.NotFound, "That setting has no stored value.")
	}
	if err != nil {
		return "", internal("Could not read the setting.", err)
	}
	return v, nil
}

// Set stores or replaces a value.
func (r *Settings) Set(ctx context.Context, key, valueJSON string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO setting (key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, valueJSON, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return internal("Could not save the setting.", err)
	}
	return nil
}

// Delete removes a value; a missing key is not an error.
func (r *Settings) Delete(ctx context.Context, key string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM setting WHERE key = ?`, key); err != nil {
		return internal("Could not remove the setting.", err)
	}
	return nil
}
