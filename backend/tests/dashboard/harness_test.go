// Package dashboard_test runs charts and dashboards against a real app store and real PostgreSQL, MySQL, MariaDB
// (each when its variable is set, see `make test-all`) and SQLite (always). Servers get their own database, w2_dash,
// dropped at the end.
package dashboard_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/secret"
)

const dbName = "w2_dash"

// backend is one database under test.
type backend struct {
	name    string
	dialect domain.Dialect
	base    domain.Connection
	secret  domain.Secret
	sleep   string // a read that takes 30 seconds (or never ends), for the time cap and cancel tests
}

var (
	backends []*backend
	tmpDir   string
)

func TestMain(m *testing.M) {
	tmpDir, _ = os.MkdirTemp("", "dbv")
	server := func(env, typeID string, d domain.Dialect, sleep string) {
		raw := os.Getenv(env)
		if raw == "" {
			return
		}
		u, err := url.Parse(raw)
		if err != nil {
			panic(err)
		}
		pass, _ := u.User.Password()
		port, _ := strconv.Atoi(u.Port())
		b := &backend{name: typeID, dialect: d, secret: domain.Secret(pass), sleep: sleep, base: domain.Connection{
			TypeID: typeID, Host: u.Hostname(), Port: port, User: u.User.Username(), Database: dbName, TLS: domain.TLSDisable, Environment: "test"}}
		admin := *b
		admin.base.Database = u.Path[1:]
		if err := admin.execAll(context.Background(), "DROP DATABASE IF EXISTS "+dbName, "CREATE DATABASE "+dbName); err != nil {
			fmt.Fprintln(os.Stderr, "setup", typeID, err)
			os.Exit(1)
		}
		backends = append(backends, b)
	}
	server("DBVIEW_TEST_PG", "postgres", domain.DialectPostgres, "SELECT pg_sleep(30)")
	server("DBVIEW_TEST_MYSQL", "mysql", domain.DialectMySQL, "SELECT SLEEP(30)")
	server("DBVIEW_TEST_MARIADB", "mariadb", domain.DialectMariaDB, "SELECT SLEEP(30)")
	_ = os.WriteFile(filepath.Join(tmpDir, "dash.db"), nil, 0o600)
	backends = append(backends, &backend{name: "sqlite", dialect: domain.DialectSQLite,
		sleep: "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) FROM c",
		base:  domain.Connection{TypeID: "sqlite", Database: filepath.Join(tmpDir, "dash.db"), TLS: domain.TLSDisable, Environment: "test"}})

	code := m.Run()
	for _, b := range backends {
		if b.base.TypeID != "sqlite" {
			admin := *b
			admin.base.Database = ""
			if b.base.TypeID == "postgres" {
				admin.base.Database = "postgres"
			}
			_ = admin.execAll(context.Background(), "DROP DATABASE IF EXISTS "+dbName)
		}
	}
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func (b *backend) session(ctx context.Context) (driver.Session, error) {
	_, drv, err := app.Registry().Lookup(b.base.TypeID)
	if err != nil {
		return nil, err
	}
	return drv.Open(ctx, driver.OpenConfig{Host: b.base.Host, Port: b.base.Port, User: b.base.User, Secret: b.secret, Database: b.base.Database, TLS: b.base.TLS})
}

func (b *backend) execAll(ctx context.Context, sqls ...string) error {
	s, err := b.session(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	for _, q := range sqls {
		if _, err := b.rows(ctx, s, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

func (b *backend) rows(ctx context.Context, s driver.Session, q string) ([]domain.Row, error) {
	cur, err := s.Query(ctx, driver.Statement{SQL: q})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []domain.Row
	for {
		r, done, err := cur.Next(1000)
		out = append(out, r...)
		if err != nil || done {
			return out, err
		}
	}
}

// count returns the number of rows of a table, read on a fresh full-access session.
func (b *backend) count(t *testing.T, table string) int64 {
	t.Helper()
	s, err := b.session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	r, err := b.rows(context.Background(), s, "SELECT count(*) FROM "+table)
	if err != nil || len(r) != 1 {
		t.Fatalf("count %s: %v", table, err)
	}
	if r[0][0].Kind == domain.CellInt {
		return r[0][0].Int
	}
	n, _ := strconv.ParseInt(r[0][0].Text, 10, 64)
	return n
}

// rig is an app over a temp home with the backend saved as a connection (mode full: a chart must still be read-only).
type rig struct {
	t    *testing.T
	b    *backend
	app  *app.App
	svc  *dashboard.Service
	conn string // connection name
}

var seq atomic.Int64

// each runs fn once per backend with a fresh app and a fresh `sales` table.
func each(t *testing.T, fn func(t *testing.T, r *rig)) {
	t.Helper()
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a, err := app.OpenWith(context.Background(), app.Options{Home: filepath.Join(t.TempDir(), "home"), Secrets: secret.NewMemory()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close() })
			c := b.base
			c.Name, c.Mode = fmt.Sprintf("dash_%s_%d", b.name, seq.Add(1)), domain.ModeFull
			pw := b.secret
			if _, err := a.Connections.Save(context.Background(), conn.SaveInput{Connection: c, Password: &pw}); err != nil {
				t.Fatal(err)
			}
			amount := "numeric(10,2)"
			if b.dialect == domain.DialectSQLite {
				amount = "REAL"
			}
			day := "date"
			if b.dialect == domain.DialectSQLite {
				day = "TEXT"
			}
			err = b.execAll(context.Background(), "DROP TABLE IF EXISTS sales",
				"CREATE TABLE sales (id integer PRIMARY KEY, day "+day+" NOT NULL, region varchar(20) NOT NULL, amount "+amount+" NOT NULL)",
				`INSERT INTO sales VALUES (1,'2026-01-01','north',10.50),(2,'2026-01-02','north',20),(3,'2026-01-03','south',5.25),
				 (4,'2026-02-01','south',40),(5,'2026-02-02','east',7),(6,'2026-02-03','east',8),(7,'2026-03-01','north',30),
				 (8,'2026-03-02','south',1),(9,'2026-03-03','east',2),(10,'2026-03-04','north',3)`)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = b.execAll(context.Background(), "DROP TABLE IF EXISTS sales") })
			fn(t, &rig{t: t, b: b, app: a, svc: a.Dashboards, conn: c.Name})
		})
	}
}

// chart saves a chart on the rig's connection.
func (r *rig) chart(name, sql string, typ dashboard.ChartType, m dashboard.Mapping, mod ...func(*dashboard.Chart)) dashboard.Chart {
	r.t.Helper()
	c := dashboard.Chart{Name: name, ConnectionID: domain.ConnectionID(r.conn), SQL: sql, Type: typ, Mapping: m}
	for _, f := range mod {
		f(&c)
	}
	out, err := r.svc.SaveChart(context.Background(), c)
	if err != nil {
		r.t.Fatalf("save chart %s: %v", name, err)
	}
	return out
}
