package ddl_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

// target is one database the suite runs against.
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

// lab is a service with one connection to a throwaway database of the target.
type lab struct {
	t     *testing.T
	svc   *ddl.Service
	d     domain.Dialect
	conns *conn.Service
	form  domain.Connection
	pw    domain.Secret
	// schema is the schema or database that holds the test objects ("" for the default).
	schema string
}

func dbName(tgt target) string { return "r2_ddl_" + tgt.name }

// newLab opens the target. For a server database it creates the throwaway database r2_ddl_<name> through the service
// itself (a test of create_database), connects to it, and drops it when the test ends.
func newLab(t *testing.T, tgt target, mode domain.AccessMode) *lab {
	t.Helper()
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), app.Registry(), &testkit.SeqIDs{}, time.Now)
	l := &lab{t: t, conns: conns, d: tgt.dialect}
	ctx := context.Background()
	if tgt.env == "" {
		path := filepath.Join(t.TempDir(), "ddl.db")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		l.form = domain.Connection{Name: "lab", TypeID: "sqlite", Database: path, Mode: mode}
		l.save(ctx, "")
		l.svc = ddl.New(conns)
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
	l.pw = domain.Secret(pw)
	l.form = domain.Connection{Name: "admin", TypeID: tgt.typeID, Host: u.Hostname(), Port: port, Database: u.Path[1:], User: u.User.Username(), Mode: domain.ModeFull, TLS: domain.TLSDisable}
	l.save(ctx, "")
	l.svc = ddl.New(conns)

	db := dbName(tgt)
	l.drop(ctx, ddl.Spec{Action: ddl.DropDatabase, Name: db})
	if _, err := l.apply(ctx, "admin", ddl.Spec{Action: ddl.CreateDatabase, Name: db, IfNotExists: true}); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { l.drop(context.Background(), ddl.Spec{Action: ddl.DropDatabase, Name: db}) })
	l.form.Name, l.form.Database, l.form.Mode = "lab", db, mode
	l.save(ctx, "")
	return l
}

func (l *lab) save(ctx context.Context, id string) {
	l.t.Helper()
	pw := l.pw
	in := conn.SaveInput{Connection: l.form, Password: &pw}
	if l.form.TypeID == "sqlite" {
		in.Password = nil
	}
	if _, err := l.conns.Save(ctx, in); err != nil {
		l.t.Fatalf("save connection %s: %v", l.form.Name, err)
	}
}

func (l *lab) drop(ctx context.Context, sp ddl.Spec) {
	if _, err := l.apply(ctx, "admin", sp); err != nil && errs.CodeOf(err) != errs.NotFound {
		l.t.Logf("drop %s: %v", sp.Name, err)
	}
}

var cli = guard.Caller{Type: guard.CallerCLI}

// plan plans a spec on the lab connection.
func (l *lab) plan(sp ddl.Spec) (ddl.Plan, error) {
	l.t.Helper()
	sp = l.at(sp)
	return l.svc.Plan(context.Background(), ddl.Request{Connection: "lab", Caller: cli, Spec: sp})
}

func (l *lab) at(sp ddl.Spec) ddl.Spec {
	if sp.Schema == "" {
		sp.Schema = l.schema
	}
	return sp
}

// apply plans, then applies with approval, on the named connection.
func (l *lab) apply(ctx context.Context, connection string, sp ddl.Spec) (ddl.Applied, error) {
	req := ddl.Request{Connection: connection, Caller: cli, Spec: sp}
	p, err := l.svc.Plan(ctx, req)
	if err != nil {
		return ddl.Applied{}, err
	}
	return l.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Approved: true, Fingerprint: p.Fingerprint})
}

// must applies a spec on the lab connection and fails the test on any error.
func (l *lab) must(sp ddl.Spec) ddl.Applied {
	l.t.Helper()
	out, err := l.apply(context.Background(), "lab", l.at(sp))
	if err != nil {
		l.t.Fatalf("%s %s: %v\nsteps: %+v", sp.Action, sp.Name, err, out.Steps)
	}
	return out
}

// table reads a table back from the database.
func (l *lab) table(name string) (ddl.Table, error) {
	return l.svc.Table(context.Background(), "lab", "", l.schema, name)
}

// exec runs raw SQL on the lab connection through a plan-free path (test setup only).
func (l *lab) exec(sql string) {
	l.t.Helper()
	c, err := l.conns.Resolve(context.Background(), "lab")
	if err != nil {
		l.t.Fatal(err)
	}
	sess, err := l.conns.Open(context.Background(), c, "", "")
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	cur, err := sess.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		l.t.Fatalf("exec %q: %v", sql, err)
	}
	for done := false; !done; {
		if _, done, err = cur.Next(100); err != nil {
			l.t.Fatalf("exec %q: %v", sql, err)
		}
	}
	_ = cur.Close()
}

// scalar runs a read and returns the first cell as text.
func (l *lab) scalar(sql string) string {
	l.t.Helper()
	c, _ := l.conns.Resolve(context.Background(), "lab")
	sess, err := l.conns.Open(context.Background(), c, "", "")
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	cur, err := sess.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		l.t.Fatalf("scalar %q: %v", sql, err)
	}
	defer func() { _ = cur.Close() }()
	rows, _, err := cur.Next(1)
	if err != nil || len(rows) == 0 {
		l.t.Fatalf("scalar %q: %v %v", sql, rows, err)
	}
	return rows[0][0].String()
}
