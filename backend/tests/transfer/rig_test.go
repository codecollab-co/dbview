// Package transfer_test runs import, export and run-file against real databases: SQLite files always, PostgreSQL,
// MySQL and MariaDB when DBVIEW_TEST_PG, DBVIEW_TEST_MYSQL and DBVIEW_TEST_MARIADB are set (see the Makefile).
// The server tests use a database named r2_transfer on those servers.
package transfer_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/secret"
)

// rig is an app over a throwaway home, with helpers to talk to one connection.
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

func newApp(t *testing.T) *app.App {
	t.Helper()
	a, err := app.OpenWith(context.Background(), app.Options{Home: t.TempDir(), Secrets: secret.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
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
		save := func(name, database string, mode domain.AccessMode) domain.Connection {
			c, err := a.Connections.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
				Name: name, TypeID: typeID, Host: u.Hostname(), Port: port, Database: database,
				User: u.User.Username(), Mode: mode, TLS: domain.TLSDisable, Environment: "test"}, Password: &secretPw})
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		// The tests work in their own database; make it through the database of the URL when it is missing.
		admin := save("r2-admin-"+typeID, strings.TrimPrefix(u.Path, "/"), domain.ModeFull)
		create := "CREATE DATABASE IF NOT EXISTS r2_transfer"
		if dialect == domain.DialectPostgres {
			res, err := a.Query.Run(context.Background(), query.RunRequest{Connection: string(admin.ID), SQL: "SELECT 1 FROM pg_database WHERE datname = 'r2_transfer'", Caller: guard.Caller{Type: guard.CallerUI}})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Statements[0].Rows) > 0 {
				create = "SELECT 1"
			} else {
				create = "CREATE DATABASE r2_transfer"
			}
		}
		if _, err := a.Query.Run(context.Background(), query.RunRequest{Connection: string(admin.ID), SQL: create, Caller: guard.Caller{Type: guard.CallerUI}, Approved: true}); err != nil {
			t.Fatal(err)
		}
		return save("r2-"+typeID+"-"+string(mode), "r2_transfer", mode)
	}}
}

func sqliteTarget() target {
	return target{name: "sqlite", dialect: domain.DialectSQLite, open: func(t *testing.T, a *app.App, mode domain.AccessMode) domain.Connection {
		path := filepath.Join(t.TempDir(), "t.db")
		if err := os.WriteFile(path, nil, 0o600); err != nil { // an empty file is an empty SQLite database
			t.Fatal(err)
		}
		c, err := a.Connections.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
			Name: "r2-sqlite-" + string(mode), TypeID: "sqlite", Database: path, Mode: mode, TLS: domain.TLSDisable, Environment: "test"}})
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

func (tg target) rig(t *testing.T, mode domain.AccessMode) *rig {
	t.Helper()
	a := newApp(t)
	c := tg.open(t, a, mode)
	return &rig{t: t, a: a, ctx: context.Background(), conn: c, dialect: tg.dialect}
}

// sql runs statements as the UI would on a full-mode connection and returns the last statement's rows as text (NULL as "<NULL>").
func (r *rig) sql(stmt string) [][]string {
	r.t.Helper()
	res, err := r.a.Query.Run(r.ctx, query.RunRequest{Connection: string(r.conn.ID), SQL: stmt, Caller: guard.Caller{Type: guard.CallerUI}, Approved: true, Limit: 100000})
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

func (r *rig) cells(stmt string) [][]domain.Cell {
	r.t.Helper()
	res, err := r.a.Query.Run(r.ctx, query.RunRequest{Connection: string(r.conn.ID), SQL: stmt, Caller: guard.Caller{Type: guard.CallerUI}, Approved: true, Limit: 100000})
	if err != nil {
		r.t.Fatalf("%s: %v", stmt, err)
	}
	last := res.Statements[len(res.Statements)-1]
	out := make([][]domain.Cell, len(last.Rows))
	for i, row := range last.Rows {
		out[i] = row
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

// drop removes tables now and when the test ends.
func (r *rig) drop(names ...string) {
	r.t.Helper()
	do := func() {
		for _, n := range names {
			_, _ = r.a.Query.Run(r.ctx, query.RunRequest{Connection: string(r.conn.ID), SQL: "DROP TABLE IF EXISTS " + r.q(n), Caller: guard.Caller{Type: guard.CallerUI}, Approved: true})
		}
	}
	do()
	r.t.Cleanup(do)
}

// wait runs a task to its end and returns it; the test fails if it does not end.
func (r *rig) wait(tk task.Task, err error) task.Task {
	r.t.Helper()
	if err != nil {
		r.t.Fatalf("start: %v", err)
	}
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Minute)
	defer cancel()
	done, err := r.a.Tasks.Wait(ctx, tk.ID)
	if err != nil {
		r.t.Fatalf("wait: %v", err)
	}
	return done
}

func (r *rig) must(tk task.Task, err error) task.Task {
	r.t.Helper()
	done := r.wait(tk, err)
	if done.State != task.Succeeded {
		log, _ := r.a.Tasks.Log(r.ctx, done.ID, 0, 100)
		var lines []string
		for _, l := range log {
			lines = append(lines, l.Level+": "+l.Line)
		}
		r.t.Fatalf("task %s is %s: %+v\n%s", done.Kind, done.State, done.Error, strings.Join(lines, "\n"))
	}
	return done
}

func (r *rig) export(spec transfer.ExportSpec) task.Task {
	r.t.Helper()
	spec.Connection = r.conn.ID
	spec.Caller = guard.CallerCLI
	return r.must(r.a.Transfer.StartExport(r.ctx, spec))
}

func (r *rig) imp(spec transfer.ImportSpec) task.Task {
	r.t.Helper()
	spec.Connection = r.conn.ID
	spec.Caller = guard.CallerCLI
	spec.Approved = true
	return r.must(r.a.Transfer.StartImport(r.ctx, spec))
}

func codeOf(err error) errs.Code { return errs.CodeOf(err) }

func result[T any](t *testing.T, tk task.Task) T {
	t.Helper()
	var v T
	if err := jsonUnmarshal(tk.Result, &v); err != nil {
		t.Fatalf("result: %v (%s)", err, tk.Result)
	}
	return v
}

func allTargetsByName(t *testing.T, name string) target {
	t.Helper()
	for _, tg := range allTargets() {
		if tg.name == name {
			return tg
		}
	}
	t.Fatal("no target " + name)
	return target{}
}

func queryRun(r *rig, stmt string) query.RunRequest {
	return query.RunRequest{Connection: string(r.conn.ID), SQL: stmt, Caller: guard.Caller{Type: guard.CallerUI}, Approved: true}
}
