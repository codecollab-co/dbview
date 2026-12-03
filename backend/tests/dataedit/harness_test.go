// Package dataedit_test runs the data editor against real PostgreSQL, MySQL, MariaDB and SQLite.
// Each server is used when its variable is set (DBVIEW_TEST_PG, DBVIEW_TEST_MYSQL, DBVIEW_TEST_MARIADB, see
// `make test-all`); SQLite always runs. Servers get their own database, r2_data_edit, dropped at the end.
package dataedit_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/testkit"
)

const dbName = "r2_data_edit"

type secrets struct {
	mu sync.Mutex
	m  map[string]domain.Secret
}

func (s *secrets) Get(ref string) (domain.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[ref]
	if !ok {
		return "", errs.New(errs.NotFound, "no secret")
	}
	return v, nil
}
func (s *secrets) Set(ref string, v domain.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[ref] = v
	return nil
}
func (s *secrets) Delete(ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, ref)
	return nil
}

// backend is one database under test.
type backend struct {
	name    string
	typeID  string
	dialect domain.Dialect
	// base is the connection record without its name and mode.
	base   domain.Connection
	secret domain.Secret
	cols   string // the columns of the main table, after "id"
}

var (
	backends []*backend
	conns    *conn.Service
	svc      *dataedit.Service
	hist     = &testkit.History{}
	ids      = &testkit.SeqIDs{}
	tmpDir   string
)

func parseURL(env string) (u *url.URL, pass string, ok bool) {
	raw := os.Getenv(env)
	if raw == "" {
		return nil, "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	pass, _ = u.User.Password()
	return u, pass, true
}

func TestMain(m *testing.M) {
	tmpDir, _ = os.MkdirTemp("", "dbv")
	conns = conn.New(testkit.NewRepo(), &secrets{m: map[string]domain.Secret{}}, app.Registry(), ids, time.Now)
	svc = dataedit.New(conns, hist, ids, time.Now)

	server := func(env, typeID string, d domain.Dialect, cols string) {
		u, pass, ok := parseURL(env)
		if !ok {
			return
		}
		port, _ := strconv.Atoi(u.Port())
		b := &backend{name: typeID, typeID: typeID, dialect: d, secret: domain.Secret(pass), cols: cols, base: domain.Connection{
			TypeID: typeID, Host: u.Hostname(), Port: port, User: u.User.Username(), Database: dbName, TLS: domain.TLSDisable, Environment: "test"}}
		admin := *b
		admin.base.Database = u.Path[1:]
		if err := admin.execAll(context.Background(), "DROP DATABASE IF EXISTS "+dbName, "CREATE DATABASE "+dbName); err != nil {
			fmt.Fprintln(os.Stderr, "setup", typeID, err)
			os.Exit(1)
		}
		backends = append(backends, b)
	}
	server("DBVIEW_TEST_PG", "postgres", domain.DialectPostgres, pgCols)
	server("DBVIEW_TEST_MYSQL", "mysql", domain.DialectMySQL, mysqlCols)
	server("DBVIEW_TEST_MARIADB", "mariadb", domain.DialectMariaDB, mysqlCols)
	_ = os.WriteFile(filepath.Join(tmpDir, "edit.db"), nil, 0o600) // an empty file is an empty SQLite database
	backends = append(backends, &backend{name: "sqlite", typeID: "sqlite", dialect: domain.DialectSQLite, cols: sqliteCols,
		base: domain.Connection{TypeID: "sqlite", Database: filepath.Join(tmpDir, "edit.db"), TLS: domain.TLSDisable, Environment: "test"}})

	code := m.Run()
	for _, b := range backends {
		if b.typeID != "sqlite" {
			admin := *b
			admin.base.Database = ""
			if b.typeID == "postgres" {
				admin.base.Database = "postgres"
			}
			_ = admin.execAll(context.Background(), "DROP DATABASE IF EXISTS "+dbName)
		}
	}
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

const (
	pgCols = `name text NOT NULL, note text, qty integer, price numeric(12,2), flag boolean, doc jsonb, data bytea, at timestamptz,
		big bigint, dbl double precision, tags text[], twice integer GENERATED ALWAYS AS (qty * 2) STORED`
	mysqlCols = "name varchar(200) CHARACTER SET utf8mb4 NOT NULL, note longtext CHARACTER SET utf8mb4, qty int, price decimal(12,2), flag tinyint(1), doc json, data blob, " +
		"at datetime(6), big bigint, dbl double, tags varchar(100), twice int GENERATED ALWAYS AS (qty * 2) STORED"
	sqliteCols = `name TEXT NOT NULL, note TEXT, qty INTEGER, price NUMERIC, flag INTEGER, doc JSON, data BLOB, at TEXT, big INTEGER, dbl REAL,
		tags TEXT, twice INTEGER GENERATED ALWAYS AS (qty * 2) STORED`
)

func (b *backend) record(name string, mode domain.AccessMode) domain.Connection {
	c := b.base
	c.Name, c.Mode = name, mode
	return c
}

// open opens a plain session for fixtures and checks (full access).
func (b *backend) session(ctx context.Context) (driver.Session, error) {
	c := b.record("fixture", domain.ModeFull)
	typ, drv, err := app.Registry().Lookup(c.TypeID)
	_ = typ
	if err != nil {
		return nil, err
	}
	return drv.Open(ctx, driver.OpenConfig{Host: c.Host, Port: c.Port, User: c.User, Secret: b.secret, Database: c.Database, TLS: c.TLS})
}

func (b *backend) execAll(ctx context.Context, sqls ...string) error {
	s, err := b.session(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	for _, q := range sqls {
		if err := drain(ctx, s, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

func drain(ctx context.Context, s driver.Session, q string, args ...domain.Cell) error {
	_, err := rows(ctx, s, q, args...)
	return err
}

func rows(ctx context.Context, s driver.Session, q string, args ...domain.Cell) ([]domain.Row, error) {
	cur, err := s.Query(ctx, driver.Statement{SQL: q, Args: args})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []domain.Row
	for {
		r, done, err := cur.Next(1000)
		out = append(out, r...)
		if err != nil {
			return nil, err
		}
		if done {
			return out, nil
		}
	}
}

// q runs a read through a fresh session.
func (b *backend) q(t *testing.T, sql string, args ...domain.Cell) []domain.Row {
	t.Helper()
	s, err := b.session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	r, err := rows(context.Background(), s, sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return r
}

func (b *backend) exec(t *testing.T, sqls ...string) {
	t.Helper()
	if err := b.execAll(context.Background(), sqls...); err != nil {
		t.Fatal(err)
	}
}

// q quotes an identifier for the backend.
func (b *backend) id(name string) string { return dataedit.QuoteIdent(b.dialect, name) }

// table creates a fresh table (dropping an old one) and returns its name. Tests use their own names.
func (b *backend) table(t *testing.T, name string, ddl string) string {
	t.Helper()
	b.exec(t, "DROP TABLE IF EXISTS "+b.id(name), strings.ReplaceAll(ddl, "{t}", b.id(name)))
	t.Cleanup(func() { _ = b.execAll(context.Background(), "DROP TABLE IF EXISTS "+b.id(name)) })
	return name
}

// items creates the main test table: bigint key plus the typed columns.
func (b *backend) items(t *testing.T, name string) string {
	idType := "bigint NOT NULL PRIMARY KEY"
	if b.dialect == domain.DialectSQLite {
		idType = "INTEGER PRIMARY KEY"
	}
	return b.table(t, name, "CREATE TABLE {t} (id "+idType+", "+b.cols+")")
}

// connect saves the connection in a mode, returns its name.
func (b *backend) connect(t *testing.T, mode domain.AccessMode) string {
	t.Helper()
	name := fmt.Sprintf("c%d_%s_%s", seq.Add(1), b.name, mode)
	pw := b.secret
	_, err := conns.Save(context.Background(), conn.SaveInput{Connection: b.record(name, mode), Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	return name
}

var seq atomic.Int64

var ui = guard.Caller{Type: guard.CallerUI}
var cli = guard.Caller{Type: guard.CallerCLI}

// each runs fn once per available backend.
func each(t *testing.T, fn func(t *testing.T, b *backend)) {
	t.Helper()
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) { fn(t, b) })
	}
}

func queryFilter() query.HistoryFilter { return query.HistoryFilter{Limit: 1000} }
