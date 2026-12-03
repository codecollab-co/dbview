package diff_test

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
	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

// target is one database family the suite runs against.
type target struct {
	name    string
	typeID  string
	env     string // environment variable with the URL; empty for SQLite
	dialect domain.Dialect
}

var targets = []target{
	{"postgres", "postgres", "DBVIEW_TEST_PG", domain.DialectPostgres},
	{"mysql", "mysql", "DBVIEW_TEST_MYSQL", domain.DialectMySQL},
	{"mariadb", "mariadb", "DBVIEW_TEST_MARIADB", domain.DialectMariaDB},
	{"sqlite", "sqlite", "", domain.DialectSQLite},
}

var cli = guard.Caller{Type: guard.CallerCLI}

// lab has two databases of one family, "a" (the source in most tests) and "b" (the target), each with its own
// connection in full mode, plus read-only and ask connections to "b".
type lab struct {
	t     *testing.T
	d     domain.Dialect
	conns *conn.Service
	ddl   *ddl.Service
	svc   *diff.Service
	// schema is the schema name inside the databases: "public" on PostgreSQL, "main" on SQLite, the database on MySQL.
	schemaA, schemaB string
}

func dbNames(tgt target) (string, string) { return "w2_er_a_" + tgt.name, "w2_er_b_" + tgt.name }

// newLab creates two empty databases (files for SQLite) and drops them when the test ends.
func newLab(t *testing.T, tgt target) *lab {
	t.Helper()
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), app.Registry(), &testkit.SeqIDs{}, time.Now)
	l := &lab{t: t, conns: conns, d: tgt.dialect}
	l.ddl = ddl.New(conns)
	l.svc = diff.New(conns, l.ddl)
	ctx := context.Background()
	save := func(c domain.Connection, pw domain.Secret) {
		t.Helper()
		in := conn.SaveInput{Connection: c, Password: &pw}
		if c.TypeID == "sqlite" {
			in.Password = nil
		}
		if _, err := conns.Save(ctx, in); err != nil {
			t.Fatalf("save %s: %v", c.Name, err)
		}
	}
	if tgt.env == "" {
		for _, n := range []string{"a", "b"} {
			path := filepath.Join(t.TempDir(), n+".db")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			save(domain.Connection{Name: n, TypeID: "sqlite", Database: path, Mode: domain.ModeFull}, "")
			if n == "b" {
				save(domain.Connection{Name: "b-ro", TypeID: "sqlite", Database: path, Mode: domain.ModeReadOnly}, "")
				save(domain.Connection{Name: "b-ask", TypeID: "sqlite", Database: path, Mode: domain.ModeAsk}, "")
			}
		}
		l.schemaA, l.schemaB = "main", "main"
		return l
	}
	raw := os.Getenv(tgt.env)
	if raw == "" {
		t.Skip(tgt.env + " is not set (see `make dbs-up`)")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	admin := domain.Connection{Name: "admin", TypeID: tgt.typeID, Host: u.Hostname(), Port: port, Database: u.Path[1:], User: u.User.Username(), Mode: domain.ModeFull, TLS: domain.TLSDisable}
	save(admin, domain.Secret(pw))
	a, b := dbNames(tgt)
	for _, db := range []string{a, b} {
		l.dropDB(db)
		if _, err := l.apply("admin", ddl.Spec{Action: ddl.CreateDatabase, Name: db}); err != nil {
			t.Fatalf("create database %s: %v", db, err)
		}
		db := db
		t.Cleanup(func() { l.dropDB(db) })
	}
	for _, c := range []struct {
		name, db string
		mode     domain.AccessMode
	}{{"a", a, domain.ModeFull}, {"b", b, domain.ModeFull}, {"b-ro", b, domain.ModeReadOnly}, {"b-ask", b, domain.ModeAsk}} {
		x := admin
		x.Name, x.Database, x.Mode = c.name, c.db, c.mode
		save(x, domain.Secret(pw))
	}
	l.schemaA, l.schemaB = "public", "public"
	if tgt.dialect != domain.DialectPostgres {
		l.schemaA, l.schemaB = a, b
	}
	return l
}

func (l *lab) dropDB(db string) {
	if _, err := l.apply("admin", ddl.Spec{Action: ddl.DropDatabase, Name: db}); err != nil && errs.CodeOf(err) != errs.NotFound {
		l.t.Logf("drop database %s: %v", db, err)
	}
}

func (l *lab) apply(connection string, sp ddl.Spec) (ddl.Applied, error) {
	ctx := context.Background()
	req := ddl.Request{Connection: connection, Caller: cli, Spec: sp}
	p, err := l.ddl.Plan(ctx, req)
	if err != nil {
		return ddl.Applied{}, err
	}
	return l.ddl.Apply(ctx, ddl.ApplyRequest{Request: req, Approved: true, Fingerprint: p.Fingerprint})
}

// exec runs raw SQL (test setup) on a connection. Statements are separated by a line with only ";;".
func (l *lab) exec(connection, script string) {
	l.t.Helper()
	ctx := context.Background()
	c, err := l.conns.Resolve(ctx, connection)
	if err != nil {
		l.t.Fatal(err)
	}
	sess, err := l.conns.Open(ctx, c, "", "")
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	for _, stmt := range strings.Split(script, "\n;;\n") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		cur, err := sess.Query(ctx, driver.Statement{SQL: stmt})
		if err != nil {
			l.t.Fatalf("exec %q: %v", stmt, err)
		}
		for done := false; !done; {
			if _, done, err = cur.Next(100); err != nil {
				l.t.Fatalf("exec %q: %v", stmt, err)
			}
		}
		_ = cur.Close()
	}
}

func (l *lab) ref(connection string) diff.Ref { return diff.Ref{Connection: connection} }

func (l *lab) compare(src, tgt string) diff.Result {
	l.t.Helper()
	res, err := l.svc.Compare(context.Background(), diff.Request{Source: l.ref(src), Target: l.ref(tgt)})
	if err != nil {
		l.t.Fatalf("compare: %v", err)
	}
	return res
}

func (l *lab) plan(src, tgt string, dir diff.Direction, keys ...string) diff.Plan {
	l.t.Helper()
	p, err := l.svc.Plan(context.Background(), diff.PlanRequest{Request: diff.Request{Source: l.ref(src), Target: l.ref(tgt)}, Direction: dir, Keys: keys, Caller: cli})
	if err != nil {
		l.t.Fatalf("plan: %v", err)
	}
	return p
}

func (l *lab) applyPlan(src, tgt string, dir diff.Direction, p diff.Plan, approved bool, keys ...string) (ddl.Applied, error) {
	return l.svc.Apply(context.Background(), diff.ApplyRequest{PlanRequest: diff.PlanRequest{Request: diff.Request{Source: l.ref(src), Target: l.ref(tgt)}, Direction: dir, Keys: keys, Caller: cli},
		Approved: approved, Fingerprint: p.Plan.Fingerprint})
}

// keys lists the item keys of a result.
func keys(res diff.Result) []string {
	out := make([]string, len(res.Items))
	for i, it := range res.Items {
		out[i] = it.Status + " " + it.Key
	}
	return out
}

func has(res diff.Result, status, key string) bool {
	for _, it := range res.Items {
		if it.Key == key && it.Status == status {
			return true
		}
	}
	return false
}
