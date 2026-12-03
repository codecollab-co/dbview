// Package mariadb_test runs the MariaDB driver against a real server.
// It is skipped unless DBVIEW_TEST_MARIADB is set to a URL such as
// mariadb://root:secret@127.0.0.1:55435/appdb (see `make mariadb-up`).
// The shared checks (streaming, cancel, timeout, read-only) are in contract_test.go;
// this file tests what is different about MariaDB.
package mariadb_test

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/mariadb"
)

func cfgFromEnv(t *testing.T) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_MARIADB")
	if raw == "" {
		t.Skip("DBVIEW_TEST_MARIADB is not set")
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
	s, err := mariadb.Driver{}.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// admin opens a plain connection for fixtures and server settings.
func admin(t *testing.T, cfg driver.OpenConfig) *sql.DB {
	t.Helper()
	mc := gomysql.NewConfig()
	mc.User, mc.Passwd, mc.Net, mc.Addr, mc.DBName = cfg.User, cfg.Secret.Reveal(), "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), cfg.Database
	mc.MultiStatements = true
	c, err := gomysql.NewConnector(mc)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(c)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// fetch runs sql and reads every row.
func fetch(t *testing.T, s driver.Session, sql string) ([]domain.Column, []domain.Row) {
	t.Helper()
	cols, rows, err := try(s, sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return cols, rows
}

func try(s driver.Session, sql string) ([]domain.Column, []domain.Row, error) {
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		all = append(all, rows...)
		if err != nil || done {
			return cur.Columns(), all, err
		}
	}
}

func seed(t *testing.T, cfg driver.OpenConfig) {
	t.Helper()
	_, err := admin(t, cfg).Exec(`
		DROP DATABASE IF EXISTS dbview_t;
		CREATE DATABASE dbview_t;
		CREATE TABLE dbview_t.items (a int NOT NULL, b varchar(20) NOT NULL DEFAULT 'x' COMMENT 'the b column', c decimal(10,2) NULL,
			d timestamp NULL DEFAULT current_timestamp(), e int NULL DEFAULT NULL, PRIMARY KEY (b, a));
		CREATE VIEW dbview_t.items_v AS SELECT * FROM dbview_t.items;
		CREATE TABLE dbview_t.hist (id int NOT NULL PRIMARY KEY, v int) WITH SYSTEM VERSIONING;
		CREATE SEQUENCE dbview_t.seq START WITH 10;
		CREATE SEQUENCE dbview_t.seq2;
		CREATE TABLE dbview_t.nums (n int NOT NULL PRIMARY KEY);
		INSERT INTO dbview_t.nums SELECT seq FROM seq_1_to_1000;`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin(t, cfg).Exec(`DROP DATABASE IF EXISTS dbview_t`) })
}

func TestConnectAndProduct(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	info, err := s.ServerInfo(context.Background())
	if err != nil || info.Product != "MariaDB" || !strings.Contains(info.Version, "MariaDB") {
		t.Fatalf("%+v %v", info, err)
	}
	if mariadb.Type.Dialect != domain.DialectMariaDB || mariadb.Type.ID != "mariadb" {
		t.Fatalf("%+v", mariadb.Type)
	}
}

func TestMissingDatabaseAndUnreachableHost(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.Database = "no_such_db"
	if _, err := (mariadb.Driver{}).Open(context.Background(), cfg); errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("missing database: %v", err)
	}
	cfg = cfgFromEnv(t)
	cfg.Port = 1
	_, err := (mariadb.Driver{}).Open(context.Background(), cfg)
	if e := errs.From(err); errs.CodeOf(err) != errs.ConnFailed || !e.Retryable {
		t.Fatalf("an unreachable server should be a retryable ConnFailed: %v", err)
	}
}

func TestSessionModeIsMadeSafeForTheGuard(t *testing.T) {
	cfg := cfgFromEnv(t)
	db := admin(t, cfg)
	var old string
	if err := db.QueryRow(`SELECT @@GLOBAL.sql_mode`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	// ORACLE turns on ANSI_QUOTES and makes BEGIN open a block; NO_BACKSLASH_ESCAPES makes a backslash plain.
	if _, err := db.Exec(`SET GLOBAL sql_mode = 'ORACLE,NO_BACKSLASH_ESCAPES,STRICT_TRANS_TABLES'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`SET GLOBAL sql_mode = '` + old + `'`) })

	s := open(t, cfg)
	_, rows := fetch(t, s, "SELECT @@SESSION.sql_mode")
	mode := rows[0][0].Text
	for _, bad := range []string{"ORACLE", "ANSI_QUOTES", "NO_BACKSLASH_ESCAPES"} {
		if strings.Contains(mode, bad) {
			t.Fatalf("session sql_mode %q still has %s", mode, bad)
		}
	}
	if !strings.Contains(mode, "STRICT_TRANS_TABLES") {
		t.Fatalf("the other flags are kept: %q", mode)
	}
	if _, rows := fetch(t, s, `SELECT 'a\'b' AS s, "q" AS d`); rows[0][0].Text != "a'b" || rows[0][1].Text != "q" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestServerRefusesWhatTheGuardCannotSee(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	for _, sql := range []string{
		"SELECT 1; SELECT 2",         // multi-statement mode is off
		"DELIMITER ;;",               // a client command, not SQL
		"SELECT 1 /*M!100100 , 2 /*", // an unterminated comment is a syntax error, not a statement
	} {
		if _, _, err := try(s, sql); errs.CodeOf(err) != errs.SyntaxError {
			t.Errorf("%q: want a syntax error, got %v", sql, err)
		}
	}
}

func TestMetadata(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	ctx := context.Background()
	m := s.Meta()
	names := func(kind domain.ObjectKind) string {
		refs, err := m.Objects(ctx, "dbview_t", kind)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range refs {
			if r.Kind != kind || r.Schema != "dbview_t" {
				t.Errorf("%+v", r)
			}
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(domain.KindTable); got != "hist,items,nums" { // hist is system-versioned: a different TABLE_TYPE
		t.Errorf("tables: %s", got)
	}
	if got := names(domain.KindView); got != "items_v" {
		t.Errorf("views: %s", got)
	}
	if got := names(domain.KindSequence); got != "seq,seq2" {
		t.Errorf("sequences: %s", got)
	}
	cats, err := m.Catalogs(ctx)
	found := map[string]bool{}
	for _, c := range cats {
		found[c.Name] = true
	}
	if err != nil || !found["dbview_t"] || !found["appdb"] || !found["information_schema"] {
		t.Fatalf("%v %v", cats, err)
	}
	if schemas, err := m.Schemas(ctx); err != nil || len(schemas) != 1 || schemas[0].Name != "appdb" {
		t.Fatalf("the database is the one schema: %v %v", schemas, err)
	}
	if _, err := m.Objects(ctx, "dbview_t", "routine"); errs.CodeOf(err) != errs.NotSupported {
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
	def := map[string]string{}
	for _, c := range d.Columns {
		def[c.Name] = c.Default
	}
	if len(d.Columns) != 5 || d.Columns[0].Name != "a" || d.Columns[0].Nullable || !d.Columns[2].Nullable || d.Columns[1].Comment != "the b column" {
		t.Fatalf("%+v", d.Columns)
	}
	// MariaDB keeps defaults as SQL text; "no default" is the word NULL, which must not leak out.
	if def["a"] != "" || def["c"] != "" || def["e"] != "" || def["b"] != "'x'" || def["d"] != "current_timestamp()" {
		t.Fatalf("defaults %v", def)
	}
	if strings.Join(d.PrimaryKey, ",") != "b,a" {
		t.Fatalf("primary key keeps its index order: %v", d.PrimaryKey)
	}
	if h, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "hist"}); err != nil || len(h.Columns) < 2 || strings.Join(h.PrimaryKey, ",") != "id" {
		t.Fatalf("a system-versioned table is described like any other: %+v %v", h, err)
	}
	if sq, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "seq", Kind: domain.KindSequence}); err != nil || len(sq.Columns) == 0 {
		t.Fatalf("a sequence has columns: %+v %v", sq, err)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Schema: "dbview_t", Name: "nope"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("missing table: %v", err)
	}
}

func TestSequencesReturningAndVersioning(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	cols, rows := fetch(t, s, "INSERT INTO dbview_t.items (a, b) VALUES (NEXT VALUE FOR dbview_t.seq, 'r'), (NEXTVAL(dbview_t.seq), 'r') RETURNING a, b")
	if len(cols) != 2 || len(rows) != 2 || rows[0][0].Int != 10 || rows[1][0].Int != 11 || rows[0][1].Text != "r" {
		t.Fatalf("RETURNING gives a result set: %v %+v", cols, rows)
	}
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "DELETE FROM dbview_t.items WHERE b = 'r' RETURNING a"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := cur.Next(10); err != nil || len(got) != 2 {
		t.Fatalf("delete returning: %v %v", got, err)
	}
	_ = cur.Close()
	if _, rows := fetch(t, s, "SELECT LASTVAL(dbview_t.seq)"); rows[0][0].Int != 11 {
		t.Fatalf("%+v", rows[0][0])
	}
	fetch(t, s, "INSERT INTO dbview_t.hist VALUES (1, 1)")
	fetch(t, s, "UPDATE dbview_t.hist SET v = 2")
	if _, rows := fetch(t, s, "SELECT v FROM dbview_t.hist FOR SYSTEM_TIME ALL ORDER BY v"); len(rows) != 2 {
		t.Fatalf("history rows: %v", rows)
	}
}

func TestValuesKeepTheirTypes(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cols, rows := fetch(t, s, `SELECT CAST(9007199254740993 AS SIGNED) AS big, CAST(18446744073709551615 AS UNSIGNED) AS huge, CAST(1.50 AS DECIMAL(5,2)) AS n,
		'héllo' AS t, NULL AS nul, JSON_OBJECT('a', 1) AS j, CAST(0xdeadbeef AS BINARY) AS raw, CAST(2.5 AS DOUBLE) AS f, DATE '2026-12-01' AS d,
		CAST('2026-12-01 10:00:00' AS DATETIME) AS dt, TIME '10:11:12' AS tm, '' AS blank, UUID() AS u, CAST('::1' AS INET6) AS ip`)
	by := map[string]domain.Cell{}
	for i, c := range cols {
		by[c.Name] = rows[0][i]
	}
	if c := by["big"]; c.Kind != domain.CellInt || c.Int != 9007199254740993 {
		t.Errorf("bigint: %+v", c)
	}
	if c := by["huge"]; c.Kind != domain.CellDecimal || c.Text != "18446744073709551615" {
		t.Errorf("unsigned above int64: %+v", c)
	}
	if c := by["n"]; c.Kind != domain.CellDecimal || c.Text != "1.50" {
		t.Errorf("decimal: %+v", c)
	}
	if c := by["nul"]; c.Kind != domain.CellNull {
		t.Errorf("null: %+v", c)
	}
	if c := by["blank"]; c.Kind == domain.CellNull || c.Text != "" {
		t.Errorf("empty string: %+v", c)
	}
	if c := by["raw"]; c.Kind != domain.CellBytes || c.Text != `\xdeadbeef` {
		t.Errorf("binary: %+v", c)
	}
	if c := by["f"]; c.Kind != domain.CellFloat {
		t.Errorf("double: %+v", c)
	}
	if c := by["dt"]; c.Kind != domain.CellTime || c.Text != "2026-12-01 10:00:00" {
		t.Errorf("datetime: %+v", c)
	}
	if c := by["j"]; !strings.Contains(c.Text, `"a"`) { // JSON is LONGTEXT in MariaDB, so it shows as text
		t.Errorf("json: %+v", c)
	}
	if c := by["u"]; len(c.Text) != 36 {
		t.Errorf("uuid: %+v", c)
	}
	if c := by["ip"]; c.Text != "::1" {
		t.Errorf("inet6: %+v", c)
	}
}

func TestMaxStatementTimeIsATimeout(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	start := time.Now()
	_, _, err := try(s, "SET STATEMENT max_statement_time=0.3 FOR SELECT SLEEP(20) FROM seq_1_to_5")
	if errs.CodeOf(err) != errs.Timeout || time.Since(start) > 5*time.Second {
		t.Fatalf("want TIMEOUT from the server's own limit, got %v after %v", err, time.Since(start))
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable")
	}
}

func TestReadOnlySessionAndTheStatementsTheGuardMustBlock(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	cfg.ReadOnly = true
	s := open(t, cfg)
	for _, sql := range []string{
		"INSERT INTO dbview_t.nums VALUES (5000)",
		"CREATE TABLE dbview_t.ro_probe (a int)",
		"SELECT NEXTVAL(dbview_t.seq)", // a sequence is a write: the server agrees
		"DELETE FROM dbview_t.nums RETURNING n",
	} {
		if _, _, err := try(s, sql); errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Errorf("%s: want READONLY_BLOCKED from the server, got %v", sql, err)
		}
	}
	if _, rows := fetch(t, s, "SELECT @@SESSION.tx_read_only"); rows[0][0].Int != 1 {
		t.Fatalf("session is not read-only: %v", rows[0][0])
	}
	if _, rows := fetch(t, s, "SELECT * FROM dbview_t.hist FOR SYSTEM_TIME ALL"); len(rows) != 0 {
		t.Fatalf("%v", rows)
	}
	// Measured: the server lets SET STATEMENT lift the read-only flag for one statement, and ANALYZE runs
	// a DELETE. These are why the Guard calls both admin or write, and why it is the first fence, not the second.
	if _, _, err := try(s, "SET STATEMENT tx_read_only=0 FOR DELETE FROM dbview_t.nums WHERE n = 1"); err != nil {
		t.Fatalf("expected the server to allow this (it is the reason for the Guard rule): %v", err)
	}
	if _, rows := fetch(t, s, "SELECT COUNT(*) FROM dbview_t.nums"); rows[0][0].Int != 999 {
		t.Fatalf("the row should be gone: %v", rows[0][0])
	}
	if _, _, err := try(s, "ANALYZE DELETE FROM dbview_t.nums WHERE n = 2"); errs.CodeOf(err) != errs.ReadonlyBlocked {
		t.Fatalf("ANALYZE DELETE in a read-only transaction: %v", err)
	}
	for _, sql := range []string{"SET STATEMENT tx_read_only=0 FOR DELETE FROM t", "ANALYZE DELETE FROM t", "SELECT NEXT VALUE FOR s"} {
		d, err := guard.Check(guard.Caller{Type: guard.CallerUI}, domain.ModeReadOnly, domain.DialectMariaDB, sql)
		if err != nil || d.Verdict != guard.Block {
			t.Errorf("%s: %v %v", sql, d.Verdict, err)
		}
	}
}

func TestErrorsAreMapped(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	for sql, want := range map[string]errs.Code{
		"SELEC 1":                                          errs.SyntaxError,
		"SELECT * FROM dbview_t.no_such":                   errs.NotFound,
		"SELECT nope FROM dbview_t.nums":                   errs.SyntaxError,
		"INSERT INTO dbview_t.nums VALUES (1)":             errs.ConstraintViolation,
		"USE no_such_db":                                   errs.NotFound,
		"SELECT NEXTVAL(dbview_t.no_such)":                 errs.NotFound,
		"SELECT * FROM dbview_t.items FOR SYSTEM_TIME ALL": errs.DatabaseError, // not system-versioned
	} {
		if _, _, err := try(s, sql); errs.CodeOf(err) != want {
			t.Errorf("%s: got %v, want %s", sql, err, want)
		}
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after errors")
	}
}

// A paged result keeps the statement's own ORDER BY: MariaDB drops it inside a derived table, and
// a CTE statement needs the limit after the CTE list. Rows 3,1,2 sorted descending, second row only.
func TestPagedResultsKeepOrderBy(t *testing.T) {
	cfg := cfgFromEnv(t)
	s := open(t, cfg)
	pager := s.(driver.Pager)
	three := "SELECT 3 AS a UNION ALL SELECT 1 UNION ALL SELECT 2"
	for name, sql := range map[string]string{
		"plain":            "SELECT a FROM (" + three + ") AS t ORDER BY a DESC",
		"trailing ;":       "SELECT a FROM (" + three + ") AS t ORDER BY a DESC;",
		"trailing comment": "SELECT a FROM (" + three + ") AS t ORDER BY a DESC -- newest first",
		"union":            "(" + three + ") ORDER BY a DESC",
		"cte":              "WITH c AS (" + three + ") SELECT a FROM c ORDER BY a DESC",
		"cte comment":      "/* WITH x */ -- note\nWITH c(a) AS (SELECT 'SELECT (' UNION ALL SELECT 3 UNION ALL SELECT 1 UNION ALL SELECT 2) SELECT a FROM c WHERE a > 0 ORDER BY a DESC",
		"cte backtick":     "WITH `with` AS (" + three + ") SELECT a FROM `with` ORDER BY a DESC",
	} {
		_, rows := fetch(t, s, pager.WrapPage(sql, 1, 1))
		if len(rows) != 1 || (rows[0][0].Int != 2 && rows[0][0].Text != "2") {
			t.Errorf("%s: want the second row of 3,2,1 to be 2, got %+v", name, rows)
		}
	}
	// Duplicate column names are legal in a plain result and were an error in a derived table.
	if _, rows := fetch(t, s, pager.WrapPage("SELECT 1 AS a, 2 AS a", 10, 0)); len(rows) != 1 {
		t.Errorf("duplicate column names: %+v", rows)
	}
}
