// Package sqlite is the SQLite driver, built on modernc.org/sqlite (pure Go, no cgo).
//
// A connection is a file: Connection.Database holds its absolute path. A
// read-only connection opens the file with mode=ro, so the library itself
// refuses writes, and the Guard and PRAGMA query_only are two more layers on top.
// A path that does not exist is an error; DBView never creates a database by accident.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Type describes SQLite in the registry.
var Type = driver.DatabaseType{ID: "sqlite", Name: "SQLite", Dialect: domain.DialectSQLite, FileBased: true}

// Driver opens SQLite sessions.
type Driver struct{}

// busyTimeoutMs is how long a statement waits for another process's lock.
const busyTimeoutMs = 5000

// fileURI builds the file: URI SQLite opens. A Windows path (C:\dir\f.db, \\server\share\f.db) needs forward slashes and,
// with a drive letter, a leading slash (file:///C:/dir/f.db); SQLite reads anything else as a URI authority and fails.
func fileURI(path, mode string) string {
	p := path
	switch {
	case len(p) >= 2 && p[1] == ':' && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z'):
		p = "/" + strings.ReplaceAll(p, `\`, "/")
	case strings.HasPrefix(p, `\\`):
		p = strings.ReplaceAll(p, `\`, "/")
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=" + mode}
	return u.String()
}

// Open opens the file named by cfg.Database.
func (Driver) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	path := cfg.Database
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// the path is detail, which agents are not shown
		return nil, errs.New(errs.NotFound, "The database file does not exist.").WithDetail(path).
			WithHint("Check the path. DBView does not create database files.")
	case err != nil:
		return nil, errs.Wrap(errs.ConnFailed, "The database file cannot be read.", err).WithDetail(path)
	case info.IsDir():
		return nil, errs.New(errs.InvalidArgument, "The database path is a folder, not a database file.").WithDetail(path)
	}

	mode := "rw"
	if cfg.ReadOnly {
		mode = "ro"
	}
	db, err := sql.Open("sqlite", fileURI(path, mode))
	if err != nil {
		return nil, errs.Wrap(errs.ConnFailed, "The database file cannot be opened.", err).WithDetail(path)
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, mapErr(err, true)
	}
	s := &session{db: db, conn: conn, path: path}
	if err := s.prepare(ctx, cfg.ReadOnly); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

type session struct {
	db   *sql.DB
	conn *sql.Conn
	path string
	mu   sync.Mutex // held while a statement or a metadata call is running
}

// prepare sets the session up. Opening a file does not read it, so the first
// pragma is also the check that the file is a database at all.
func (s *session) prepare(ctx context.Context, readOnly bool) error {
	stmts := []string{"PRAGMA busy_timeout = " + strconv.Itoa(busyTimeoutMs)}
	if readOnly {
		stmts = append(stmts, "PRAGMA query_only = ON")
	} else {
		stmts = append(stmts, "PRAGMA foreign_keys = ON")
	}
	for _, q := range stmts {
		if _, err := s.conn.ExecContext(ctx, q); err != nil {
			return mapErr(err, true)
		}
	}
	// Reads the first page, so a file that is not a database fails now.
	var n int
	if err := s.conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
		return mapErr(err, true)
	}
	return nil
}

func (s *session) Ping(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return mapErr(s.conn.PingContext(ctx), false)
}

func (s *session) ServerInfo(ctx context.Context) (driver.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v string
	if err := s.conn.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&v); err != nil {
		return driver.ServerInfo{}, mapErr(err, false)
	}
	return driver.ServerInfo{Product: "SQLite", Version: v}, nil
}

func (s *session) Meta() driver.MetadataReader { return meta{s} }

// Close closes the file. A statement that is still stopping (see cursor.Next) is
// waited for in the background, so Close never blocks the caller.
func (s *session) Close() error {
	closeAll := func() error { return errors.Join(s.conn.Close(), s.db.Close()) }
	if s.mu.TryLock() {
		defer s.mu.Unlock()
		return closeAll()
	}
	go func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = closeAll()
	}()
	return nil
}

// sqliteCode is satisfied by modernc's *sqlite.Error.
type sqliteCode interface{ Code() int }

// mapErr turns a library error into an errs.Error. opening is true while connecting.
func mapErr(err error, opening bool) error {
	if err == nil {
		return nil
	}
	var coded sqliteCode
	if !errors.As(err, &coded) {
		return errs.From(err)
	}
	code := coded.Code()
	msg := err.Error()
	detail := "sqlite code " + strconv.Itoa(code)
	switch code & 0xff { // the low byte is the primary result code
	case 5, 6: // BUSY, LOCKED
		return errs.Wrap(errs.DatabaseError, "The database is locked by another connection.", err).WithDetail(detail).
			WithHint("Wait for the other writer to finish, or retry.")
	case 8: // READONLY
		return errs.Wrap(errs.ReadonlyBlocked, "The database refused the change because this connection is read-only.", err).WithDetail(detail)
	case 9: // INTERRUPT
		return errs.Wrap(errs.Cancelled, "The statement was cancelled.", err).WithDetail(detail)
	case 14, 26: // CANTOPEN, NOTADB
		if opening {
			return errs.Wrap(errs.ConnFailed, "The file cannot be opened as a SQLite database. It may be encrypted or damaged.", err).WithDetail(detail)
		}
	case 23: // AUTH
		return errs.Wrap(errs.PermissionDenied, "SQLite refused the operation.", err).WithDetail(detail)
	case 19: // CONSTRAINT
		return errs.Wrap(errs.ConstraintViolation, "The change breaks a constraint.", err).WithDetail(detail + ": " + msg)
	case 1: // generic SQL error: the message tells which
		switch {
		case strings.Contains(msg, "no such table"), strings.Contains(msg, "no such column"), strings.Contains(msg, "no such index"), strings.Contains(msg, "unknown database"):
			return errs.Wrap(errs.NotFound, "That table, column, index or schema does not exist.", err).WithDetail(detail + ": " + msg)
		case strings.Contains(msg, "already exists"):
			return errs.Wrap(errs.Conflict, "That table, index, view or trigger already exists.", err).WithDetail(detail + ": " + msg)
		case strings.Contains(msg, "syntax error"), strings.Contains(msg, "incomplete input"):
			return errs.Wrap(errs.SyntaxError, "The SQL has a syntax error.", err).WithDetail(detail + ": " + msg)
		}
	}
	return errs.Wrap(errs.DatabaseError, "SQLite reported an error.", err).WithDetail(detail + ": " + msg)
}
