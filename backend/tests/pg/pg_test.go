// Package pg_test runs the PostgreSQL driver against a real server.
// It is skipped unless DBVIEW_TEST_PG is set to a URL such as
// postgres://postgres:secret@127.0.0.1:55433/appdb?sslmode=disable (see `make pg-up`).
package pg_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/pg"
)

func cfgFromEnv(t *testing.T) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_PG")
	if raw == "" {
		t.Skip("DBVIEW_TEST_PG is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return driver.OpenConfig{
		Host: u.Hostname(), Port: port, User: u.User.Username(), Secret: domain.Secret(pass),
		Database: u.Path[1:], TLS: domain.TLSDisable,
	}
}

func open(t *testing.T, cfg driver.OpenConfig) driver.Session {
	t.Helper()
	s, err := pg.Driver{}.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// adminConn opens a plain pgx connection for fixtures.
func adminConn(t *testing.T, cfg driver.OpenConfig) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	u := url.URL{Scheme: "postgres", User: url.UserPassword(cfg.User, cfg.Secret.Reveal()),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Path: "/" + cfg.Database, RawQuery: "sslmode=disable"}
	c, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(ctx) })
	return c
}

// seed creates fixtures with a plain pgx connection and removes them afterwards.
func seed(t *testing.T, cfg driver.OpenConfig) {
	t.Helper()
	ctx := context.Background()
	u := url.URL{Scheme: "postgres", User: url.UserPassword(cfg.User, cfg.Secret.Reveal()),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Path: "/" + cfg.Database, RawQuery: "sslmode=disable"}
	c, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	_, err = c.Exec(ctx, `
		DROP SCHEMA IF EXISTS dbview_t CASCADE;
		CREATE SCHEMA dbview_t;
		CREATE TABLE dbview_t.items (a int, b text NOT NULL DEFAULT 'x', c numeric(10,2), PRIMARY KEY (b, a));
		COMMENT ON COLUMN dbview_t.items.b IS 'the b column';
		CREATE VIEW dbview_t.items_v AS SELECT * FROM dbview_t.items;
		CREATE SEQUENCE dbview_t.seq1;
		CREATE TABLE dbview_t."Odd Name" (id int);`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c2, err := pgx.Connect(ctx, c.Config().ConnString())
		if err == nil {
			_, _ = c2.Exec(ctx, `DROP SCHEMA IF EXISTS dbview_t CASCADE`)
			_ = c2.Close(ctx)
		}
	})
}

func TestConnectPingAndVersion(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := s.ServerInfo(ctx)
	if err != nil || info.Product != "PostgreSQL" || info.Version == "" {
		t.Fatalf("info %+v %v", info, err)
	}
}

func TestBadPasswordIsAuthFailed(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.Secret = "definitely-wrong"
	_, err := pg.Driver{}.Open(context.Background(), cfg)
	if errs.CodeOf(err) != errs.AuthFailed {
		t.Fatalf("want AUTH_FAILED, got %v", err)
	}
	if e, ok := errs.As(err); !ok || strings.Contains(e.Message+e.Detail+e.Hint, "definitely-wrong") {
		t.Fatal("the password must not appear in the error text")
	}
}

func TestMissingDatabaseAndUnreachableHost(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.Database = "no_such_database_xyz"
	if _, err := (pg.Driver{}).Open(context.Background(), cfg); errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("missing database: want CONN_FAILED, got %v", err)
	}
	cfg = cfgFromEnv(t)
	cfg.Port = 1
	if _, err := (pg.Driver{}).Open(context.Background(), cfg); errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("unreachable: want CONN_FAILED, got %v", err)
	}
}

func TestSpecialCharactersInPasswordAndUser(t *testing.T) {
	// The URL builder must escape; a bad build would change which host is contacted or fail to parse.
	cfg := cfgFromEnv(t)
	cfg.Secret = "p@ss/w:rd?#&=% x"
	_, err := pg.Driver{}.Open(context.Background(), cfg)
	if c := errs.CodeOf(err); c != errs.AuthFailed && c != errs.NotFound {
		// The server has a different password, so authentication must fail cleanly (not a parse error).
		t.Fatalf("want AUTH_FAILED, got %v (%v)", c, err)
	}
}

// Opening with ReadOnly set must work. That the server then rejects writes is
// tested once the query service exists (it needs a way to run a statement).
func TestReadOnlySessionOpens(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.ReadOnly = true
	if err := open(t, cfg).Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestMetadata(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	m := open(t, cfg).Meta()
	ctx := context.Background()

	cats, err := m.Catalogs(ctx)
	if err != nil || !hasCatalog(cats, cfg.Database) {
		t.Fatalf("catalogs %v %v", cats, err)
	}

	schemas, err := m.Schemas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sawPublic, sawCatalog, sawTest bool
	for _, s := range schemas {
		switch s.Name {
		case "public":
			sawPublic = !s.System
		case "pg_catalog":
			sawCatalog = s.System
		case "dbview_t":
			sawTest = !s.System
		}
		if s.Name == "pg_toast" {
			t.Fatal("pg_toast must be hidden")
		}
	}
	if !sawPublic || !sawCatalog || !sawTest {
		t.Fatalf("schemas %v", schemas)
	}

	tables, err := m.Objects(ctx, "dbview_t", domain.KindTable)
	if err != nil || len(tables) != 2 || tables[0].Name != "Odd Name" || tables[1].Name != "items" {
		t.Fatalf("tables %v %v", tables, err)
	}
	views, _ := m.Objects(ctx, "dbview_t", domain.KindView)
	seqs, _ := m.Objects(ctx, "dbview_t", domain.KindSequence)
	if len(views) != 1 || views[0].Name != "items_v" || len(seqs) != 1 || seqs[0].Name != "seq1" {
		t.Fatalf("views %v seqs %v", views, seqs)
	}
	if _, err := m.Objects(ctx, "dbview_t", "bogus"); errs.CodeOf(err) != errs.NotSupported {
		t.Fatalf("unsupported kind: %v", err)
	}
}

func TestTableDetail(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	m := open(t, cfg).Meta()
	ctx := context.Background()

	d, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "items"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Columns) != 3 || d.Columns[0].Name != "a" || d.Columns[0].TypeName != "integer" || d.Columns[0].Nullable {
		t.Fatalf("columns %+v", d.Columns)
	}
	b := d.Columns[1]
	if b.Name != "b" || b.Nullable || b.Default != "'x'::text" || b.Comment != "the b column" {
		t.Fatalf("column b %+v", b)
	}
	if d.Columns[2].TypeName != "numeric(10,2)" || !d.Columns[2].Nullable {
		t.Fatalf("column c %+v", d.Columns[2])
	}
	if len(d.PrimaryKey) != 2 || d.PrimaryKey[0] != "b" || d.PrimaryKey[1] != "a" {
		t.Fatalf("primary key must follow index order (b, a), got %v", d.PrimaryKey)
	}

	odd, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "Odd Name"})
	if err != nil || len(odd.Columns) != 1 {
		t.Fatalf("name needing quotes: %v %v", odd, err)
	}
	view, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "items_v"})
	if err != nil || len(view.Columns) != 3 || len(view.PrimaryKey) != 0 {
		t.Fatalf("view: %+v %v", view, err)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "ghost"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("missing table: %v", err)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Schema: "no_schema", Name: "x"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("missing schema: %v", err)
	}
	// A name that tries to break out of quoting must be treated as a plain (missing) name.
	if _, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: `items"; DROP TABLE dbview_t.items; --`}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("injection attempt: %v", err)
	}
	if again, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "items"}); err != nil || len(again.Columns) != 3 {
		t.Fatal("table vanished after the injection attempt")
	}
}

func TestEmptySchemaMeansDefault(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	m := open(t, cfg).Meta()
	objs, err := m.Objects(context.Background(), "", domain.KindTable)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if o.Schema != "public" {
			t.Fatalf("default schema should be public, got %q", o.Schema)
		}
	}
}

func hasCatalog(cs []domain.Catalog, name string) bool {
	for _, c := range cs {
		if c.Name == name {
			return true
		}
	}
	return false
}
