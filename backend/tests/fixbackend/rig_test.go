// Package fixbackend_test runs the wave-3 backend features (column values, table filters, test data, driver
// catalogue) against real databases: SQLite files always; PostgreSQL, MySQL and MariaDB when DBVIEW_TEST_PG,
// DBVIEW_TEST_MYSQL and DBVIEW_TEST_MARIADB are set (see the Makefile). Servers get a database named w4_backend,
// dropped when the package ends.
package fixbackend_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/secret"
)

const dbName = "w4_backend"

var ui = guard.Caller{Type: guard.CallerUI}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, e := range []struct{ env, typeID string }{{"DBVIEW_TEST_PG", "postgres"}, {"DBVIEW_TEST_MYSQL", "mysql"}, {"DBVIEW_TEST_MARIADB", "mariadb"}} {
		dropDatabase(e.env, e.typeID)
	}
	os.Exit(code)
}

func dropDatabase(env, typeID string) {
	raw := os.Getenv(env)
	if raw == "" {
		return
	}
	ctx := context.Background()
	home, _ := os.MkdirTemp("", "dbv")
	defer func() { _ = os.RemoveAll(home) }()
	a, err := app.OpenWith(ctx, app.Options{Home: home, Secrets: secret.NewMemory()})
	if err != nil {
		return
	}
	defer func() { _ = a.Close() }()
	u, _ := url.Parse(raw)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	secretPw := domain.Secret(pw)
	c, err := a.Connections.Save(ctx, conn.SaveInput{Connection: domain.Connection{Name: "drop", TypeID: typeID, Host: u.Hostname(), Port: port,
		Database: strings.TrimPrefix(u.Path, "/"), User: u.User.Username(), Mode: domain.ModeFull, TLS: domain.TLSDisable, Environment: "test"}, Password: &secretPw})
	if err != nil {
		return
	}
	stmt := "DROP DATABASE IF EXISTS " + dbName
	if typeID == "postgres" {
		stmt += " WITH (FORCE)"
	}
	_, _ = a.Query.Run(ctx, query.RunRequest{Connection: string(c.ID), SQL: stmt, Caller: ui, Approved: true})
}

// rig is an app over a throwaway home with one connection.
type rig struct {
	t       *testing.T
	a       *app.App
	ctx     context.Context
	conn    domain.Connection
	dialect domain.Dialect
}

type target struct {
	name    string
	dialect domain.Dialect
	open    func(t *testing.T, a *app.App, mode domain.AccessMode) domain.Connection
}

func serverTarget(env, typeID string, dialect domain.Dialect) target {
	return target{name: typeID, dialect: dialect, open: func(t *testing.T, a *app.App, mode domain.AccessMode) domain.Connection {
		raw := os.Getenv(env)
		if raw == "" {
			t.Skip(env + " is not set (see the Makefile test-* targets)")
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		pw, _ := u.User.Password()
		port, _ := strconv.Atoi(u.Port())
		secretPw := domain.Secret(pw)
		save := func(name, database string, m domain.AccessMode) domain.Connection {
			c, err := a.Connections.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
				Name: name, TypeID: typeID, Host: u.Hostname(), Port: port, Database: database,
				User: u.User.Username(), Mode: m, TLS: domain.TLSDisable, Environment: "test"}, Password: &secretPw})
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		admin := save("w4-admin-"+typeID, strings.TrimPrefix(u.Path, "/"), domain.ModeFull)
		create := "CREATE DATABASE IF NOT EXISTS " + dbName
		if dialect == domain.DialectPostgres {
			res, err := a.Query.Run(context.Background(), query.RunRequest{Connection: string(admin.ID), SQL: "SELECT 1 FROM pg_database WHERE datname = '" + dbName + "'", Caller: ui})
			if err != nil {
				t.Fatal(err)
			}
			create = "SELECT 1"
			if len(res.Statements[0].Rows) == 0 {
				create = "CREATE DATABASE " + dbName
			}
		}
		if _, err := a.Query.Run(context.Background(), query.RunRequest{Connection: string(admin.ID), SQL: create, Caller: ui, Approved: true}); err != nil {
			t.Fatal(err)
		}
		return save("w4-"+typeID+"-"+string(mode), dbName, mode)
	}}
}

func sqliteTarget() target {
	return target{name: "sqlite", dialect: domain.DialectSQLite, open: func(t *testing.T, a *app.App, mode domain.AccessMode) domain.Connection {
		path := filepath.Join(t.TempDir(), "t.db")
		if err := os.WriteFile(path, nil, 0o600); err != nil { // an empty file is an empty SQLite database
			t.Fatal(err)
		}
		c, err := a.Connections.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
			Name: "w4-sqlite-" + string(mode), TypeID: "sqlite", Database: path, Mode: mode, TLS: domain.TLSDisable, Environment: "test"}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}}
}

func allTargets() []target {
	return []target{
		sqliteTarget(),
		serverTarget("DBVIEW_TEST_PG", "postgres", domain.DialectPostgres),
		serverTarget("DBVIEW_TEST_MYSQL", "mysql", domain.DialectMySQL),
		serverTarget("DBVIEW_TEST_MARIADB", "mariadb", domain.DialectMariaDB),
	}
}

// each runs fn once per database.
func each(t *testing.T, mode domain.AccessMode, fn func(t *testing.T, r *rig)) {
	t.Helper()
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) {
			a, err := app.OpenWith(context.Background(), app.Options{Home: t.TempDir(), Secrets: secret.NewMemory()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close() })
			c := tg.open(t, a, mode)
			fn(t, &rig{t: t, a: a, ctx: context.Background(), conn: c, dialect: tg.dialect})
		})
	}
}

// sql runs statements as the UI would and returns the last statement's rows as text (NULL as "<NULL>").
func (r *rig) sql(stmt string) [][]string {
	r.t.Helper()
	res, err := r.a.Query.Run(r.ctx, query.RunRequest{Connection: string(r.conn.ID), SQL: stmt, Caller: ui, Approved: true, Limit: 100000})
	if err != nil {
		r.t.Fatalf("%s: %v", stmt, err)
	}
	last := res.Statements[len(res.Statements)-1]
	out := make([][]string, len(last.Rows))
	for i, row := range last.Rows {
		out[i] = make([]string, len(row))
		for j, c := range row {
			out[i][j] = c.String()
			if c.Kind == domain.CellNull {
				out[i][j] = "<NULL>"
			}
		}
	}
	return out
}

func (r *rig) q(name string) string { return quoteFor(r.dialect, name) }

func quoteFor(d domain.Dialect, name string) string {
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// drop removes tables now and when the test ends (children first: list them in that order).
func (r *rig) drop(names ...string) {
	r.t.Helper()
	do := func() {
		for _, n := range names {
			_, _ = r.a.Query.Run(r.ctx, query.RunRequest{Connection: string(r.conn.ID), SQL: "DROP TABLE IF EXISTS " + r.q(n), Caller: ui, Approved: true})
		}
	}
	do()
	r.t.Cleanup(do)
}

func codeOf(err error) errs.Code { return errs.CodeOf(err) }

func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// withMode returns the rig on a copy of the connection in another access mode.
func (r *rig) withMode(mode domain.AccessMode) *rig {
	r.t.Helper()
	dup, err := r.a.Connections.Duplicate(r.ctx, r.conn.ID, "w4-"+string(mode))
	if err != nil {
		r.t.Fatal(err)
	}
	dup.Mode = mode
	dup, err = r.a.Connections.Save(r.ctx, conn.SaveInput{Connection: dup})
	if err != nil {
		r.t.Fatal(err)
	}
	c := *r
	c.conn = dup
	return &c
}
