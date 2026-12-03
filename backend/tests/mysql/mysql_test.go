// Package mysql_test runs the MySQL driver against a real server.
// It is skipped unless DBVIEW_TEST_MYSQL is set to a URL such as
// mysql://root:secret@127.0.0.1:55434/appdb (see `make mysql-up`).
package mysql_test

import (
	"context"
	"database/sql"
	"math"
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
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/mysql"
)

func cfgFromEnv(t *testing.T) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_MYSQL")
	if raw == "" {
		t.Skip("DBVIEW_TEST_MYSQL is not set")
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
	s, err := mysql.Driver{}.Open(context.Background(), cfg)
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

func seed(t *testing.T, cfg driver.OpenConfig) {
	t.Helper()
	_, err := admin(t, cfg).Exec(`
		DROP DATABASE IF EXISTS dbview_t;
		CREATE DATABASE dbview_t;
		CREATE TABLE dbview_t.items (a int NOT NULL, b varchar(20) NOT NULL DEFAULT 'x' COMMENT 'the b column', c decimal(10,2) NULL, PRIMARY KEY (b, a));
		CREATE VIEW dbview_t.items_v AS SELECT * FROM dbview_t.items;
		CREATE TABLE dbview_t.` + "`Odd Name`" + ` (id int);
		CREATE TABLE dbview_t.nums (n int NOT NULL PRIMARY KEY);
		SET SESSION cte_max_recursion_depth = 5000;
		INSERT INTO dbview_t.nums WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 1000) SELECT n FROM s;`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin(t, cfg).Exec(`DROP DATABASE IF EXISTS dbview_t`) })
}

func TestConnectPingAndVersion(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := s.ServerInfo(ctx)
	if err != nil || info.Product != "MySQL" || !strings.HasPrefix(info.Version, "8.") {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestBadPasswordIsAuthFailed(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.Secret = "wrong"
	if _, err := (mysql.Driver{}).Open(context.Background(), cfg); errs.CodeOf(err) != errs.AuthFailed {
		t.Fatalf("got %v", err)
	}
}

func TestMissingDatabaseAndUnreachableHost(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.Database = "no_such_db"
	if _, err := (mysql.Driver{}).Open(context.Background(), cfg); errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("missing database: %v", err)
	}
	cfg = cfgFromEnv(t)
	cfg.Port = 1 // nothing listens there
	_, err := (mysql.Driver{}).Open(context.Background(), cfg)
	var e *errs.Error
	if code := errs.CodeOf(err); code != errs.ConnFailed {
		t.Fatalf("unreachable: %v", err)
	} else if !errorsAs(err, &e) || !e.Retryable {
		t.Fatalf("an unreachable server should be retryable: %+v", e)
	}
}

func errorsAs(err error, target **errs.Error) bool {
	e := errs.From(err)
	*target = e
	return e != nil
}

func TestSpecialCharactersInPassword(t *testing.T) {
	// The password in the environment already holds @, space, / and :. Opening works only if none of them is misread.
	s := open(t, cfgFromEnv(t))
	if _, rows := fetch(t, s, "SELECT 1"); rows[0][0].Int != 1 {
		t.Fatal("query failed")
	}
}

func TestSessionModeIsMadeSafeForTheGuard(t *testing.T) {
	cfg := cfgFromEnv(t)
	db := admin(t, cfg)
	var old string
	if err := db.QueryRow(`SELECT @@GLOBAL.sql_mode`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	// With these two modes a backslash is not an escape and a double quote is an identifier:
	// the Guard would read statements differently from the server.
	if _, err := db.Exec(`SET GLOBAL sql_mode = 'NO_BACKSLASH_ESCAPES,ANSI_QUOTES,STRICT_TRANS_TABLES'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`SET GLOBAL sql_mode = '` + old + `'`) })

	s := open(t, cfg)
	_, rows := fetch(t, s, "SELECT @@SESSION.sql_mode")
	mode := rows[0][0].Text
	if strings.Contains(mode, "NO_BACKSLASH_ESCAPES") || strings.Contains(mode, "ANSI_QUOTES") || !strings.Contains(mode, "STRICT_TRANS_TABLES") {
		t.Fatalf("session sql_mode is %q", mode)
	}
	// The server now reads a backslash as an escape and "x" as a string, as the Guard does.
	if _, rows := fetch(t, s, `SELECT 'a\'b' AS s, "q" AS d`); rows[0][0].Text != "a'b" || rows[0][1].Text != "q" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestStackedStatementsAreRefusedByTheServer(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1; SELECT 2"})
	if err == nil {
		_, _, err = cur.Next(10)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.SyntaxError {
		t.Fatalf("multi-statement mode must be off, got %v", err)
	}
}

func TestMetadata(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	ctx := context.Background()
	m := s.Meta()

	cats, err := m.Catalogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range cats {
		found[c.Name] = true
	}
	if !found["dbview_t"] || !found["appdb"] || !found["information_schema"] {
		t.Fatalf("%v", cats)
	}

	schemas, err := m.Schemas(ctx)
	if err != nil || len(schemas) != 1 || schemas[0].Name != "appdb" || schemas[0].System {
		t.Fatalf("the database is the one schema: %v %v", schemas, err)
	}

	tables, err := m.Objects(ctx, "dbview_t", domain.KindTable)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, o := range tables {
		names = append(names, o.Name)
	}
	if strings.Join(names, ",") != "Odd Name,items,nums" && strings.Join(names, ",") != "items,nums,Odd Name" {
		t.Fatalf("tables: %v", names)
	}
	views, _ := m.Objects(ctx, "dbview_t", domain.KindView)
	if len(views) != 1 || views[0].Name != "items_v" {
		t.Fatalf("views: %v", views)
	}
	if seqs, err := m.Objects(ctx, "dbview_t", domain.KindSequence); err != nil || len(seqs) != 0 {
		t.Fatalf("MySQL has no sequences: %v %v", seqs, err)
	}
	if _, err := m.Objects(ctx, "dbview_t", "routine"); errs.CodeOf(err) != errs.NotSupported {
		t.Fatalf("unsupported kind: %v", err)
	}
}

func TestTableDetail(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	d, err := s.Meta().Table(context.Background(), domain.ObjectRef{Schema: "dbview_t", Name: "items"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Columns) != 3 || d.Columns[0].Name != "a" || d.Columns[0].TypeName != "int" || d.Columns[0].Nullable {
		t.Fatalf("%+v", d.Columns)
	}
	if b := d.Columns[1]; b.TypeName != "varchar(20)" || b.Default != "x" || b.Comment != "the b column" {
		t.Fatalf("%+v", b)
	}
	if c := d.Columns[2]; c.TypeName != "decimal(10,2)" || !c.Nullable {
		t.Fatalf("%+v", c)
	}
	if strings.Join(d.PrimaryKey, ",") != "b,a" {
		t.Fatalf("primary key keeps its index order: %v", d.PrimaryKey)
	}
	if _, err := s.Meta().Table(context.Background(), domain.ObjectRef{Schema: "dbview_t", Name: "nope"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("missing table: %v", err)
	}
	odd, err := s.Meta().Table(context.Background(), domain.ObjectRef{Schema: "dbview_t", Name: "Odd Name"})
	if err != nil || len(odd.Columns) != 1 {
		t.Fatalf("a name with a space: %v %v", odd, err)
	}
}

// fetch runs sql and reads every row.
func fetch(t *testing.T, s driver.Session, sql string) ([]domain.Column, []domain.Row) {
	t.Helper()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		all = append(all, rows...)
		if done {
			return cur.Columns(), all
		}
	}
}

func TestValuesKeepTheirTypes(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cols, rows := fetch(t, s, `SELECT CAST(1 AS SIGNED) AS i, CAST(9007199254740993 AS SIGNED) AS big, CAST(18446744073709551615 AS UNSIGNED) AS huge,
		CAST(-5 AS SIGNED) AS neg, CAST(1.50 AS DECIMAL(5,2)) AS n, 'héllo' AS t, NULL AS nul, CAST('{"a":[1,2]}' AS JSON) AS j,
		CAST(0xdeadbeef AS BINARY) AS raw, CAST(1.5 AS DOUBLE) AS f, CAST(2.5e0 AS DOUBLE) AS f8, DATE '2026-12-01' AS d,
		CAST('2026-12-01 10:00:00' AS DATETIME) AS dt, TIME '10:11:12' AS tm, '' AS blank, b'101' AS bits`)
	want := map[string]domain.CellKind{
		"i": domain.CellInt, "big": domain.CellInt, "huge": domain.CellInt, "n": domain.CellDecimal, "t": domain.CellText,
		"j": domain.CellJSON, "raw": domain.CellBytes, "f": domain.CellFloat, "d": domain.CellTime, "dt": domain.CellTime,
		"tm": domain.CellTime, "bits": domain.CellBytes,
	}
	for _, c := range cols {
		if k, ok := want[c.Name]; ok && c.Kind != k {
			t.Errorf("column %s (%s): kind %v, want %v", c.Name, c.TypeName, c.Kind, k)
		}
	}
	by := map[string]domain.Cell{}
	for i, c := range cols {
		by[c.Name] = rows[0][i]
	}
	if c := by["big"]; c.Kind != domain.CellInt || c.Int != 9007199254740993 {
		t.Errorf("bigint lost precision: %+v", c)
	}
	if c := by["huge"]; c.Kind != domain.CellDecimal || c.Text != "18446744073709551615" {
		t.Errorf("an unsigned value above int64 must keep every digit: %+v", c)
	}
	if c := by["neg"]; c.Int != -5 {
		t.Errorf("neg: %+v", c)
	}
	if c := by["n"]; c.Text != "1.50" {
		t.Errorf("decimal must keep its scale: %q", c.Text)
	}
	if c := by["nul"]; c.Kind != domain.CellNull {
		t.Errorf("null: %+v", c)
	}
	if c := by["blank"]; c.Kind == domain.CellNull || c.Text != "" {
		t.Errorf("an empty string is not null: %+v", c)
	}
	if c := by["t"]; c.Text != "héllo" {
		t.Errorf("text: %q", c.Text)
	}
	if c := by["raw"]; c.Text != `\xdeadbeef` || c.Size != 4 {
		t.Errorf("binary: %+v", c)
	}
	if c := by["f"]; math.Abs(c.Float-1.5) > 1e-9 {
		t.Errorf("float: %+v", c)
	}
	if c := by["d"]; c.Text != "2026-12-01" {
		t.Errorf("date: %+v", c)
	}
	if c := by["dt"]; c.Text != "2026-12-01 10:00:00" {
		t.Errorf("datetime: %+v", c)
	}
	if c := by["j"]; !strings.Contains(c.Text, `"a"`) {
		t.Errorf("json: %+v", c)
	}
}

func TestLargeValuesAreCutOnACharacterBoundary(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	_, rows := fetch(t, s, `SELECT REPEAT('€', 30000) AS big, REPEAT('x', 100) AS small, REPEAT(0x41, 70000) AS bin`)
	c := rows[0][0]
	if !c.Truncated || len(c.Text) > domain.MaxCellBytes || c.Size != 90000 {
		t.Fatalf("truncated %v, len %d, size %d", c.Truncated, len(c.Text), c.Size)
	}
	if strings.ContainsRune(c.Text, '�') || !strings.HasSuffix(c.Text, "€") {
		t.Fatal("the cut text must end on a whole character")
	}
	if rows[0][1].Truncated {
		t.Fatal("a small value must not be cut")
	}
	if b := rows[0][2]; !b.Truncated || b.Size != 70000 || len(b.Text) != 2+2*domain.MaxCellBytes {
		t.Fatalf("binary cut: truncated %v size %d len %d", b.Truncated, b.Size, len(b.Text))
	}
}

// seedBig adds a table of a million wide rows. A plain table scan streams from the server, and the rows are
// wide enough that the server cannot push them all into the network buffers before the client reads.
func seedBig(t *testing.T, cfg driver.OpenConfig) {
	t.Helper()
	seed(t, cfg)
	if _, err := admin(t, cfg).Exec(`CREATE TABLE dbview_t.big (n int NOT NULL, pad varchar(250) NOT NULL);
		INSERT INTO dbview_t.big SELECT a.n * 1000 + b.n, REPEAT('x', 200) FROM dbview_t.nums a, dbview_t.nums b`); err != nil {
		t.Fatal(err)
	}
}

const bigScan = "SELECT n, pad FROM dbview_t.big"

func TestStreamsAHundredThousandRows(t *testing.T) {
	cfg := cfgFromEnv(t)
	seedBig(t, cfg)
	s := open(t, cfg)
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT n, MD5(n) FROM dbview_t.big LIMIT 100000"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	total := 0
	for {
		rows, done, err := cur.Next(1000)
		if err != nil {
			t.Fatal(err)
		}
		total += len(rows)
		if done {
			break
		}
	}
	if total != 100000 {
		t.Fatalf("read %d rows", total)
	}
	if again, done, err := cur.Next(10); len(again) != 0 || !done || err != nil {
		t.Fatalf("a finished cursor must stay finished: %v %v %v", again, done, err)
	}
}

func TestAbandoningAHugeResultIsFastAndKeepsTheSession(t *testing.T) {
	cfg := cfgFromEnv(t)
	seedBig(t, cfg)
	s := open(t, cfg)
	start := time.Now()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: bigScan})
	if err != nil {
		t.Fatal(err)
	}
	if rows, done, err := cur.Next(10); err != nil || done || len(rows) != 10 {
		t.Fatalf("%v %v %v", len(rows), done, err)
	}
	_ = cur.Close()
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("abandoning took %v: the rest of the result was probably read", d)
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after abandoning a statement")
	}
}

func TestCancellingMidStreamReportsCancelledAndKeepsTheSession(t *testing.T) {
	cfg := cfgFromEnv(t)
	seedBig(t, cfg)
	s := open(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: bigScan})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cur.Next(10); err != nil {
		t.Fatal(err)
	}
	cancel()
	var last error
	for i := 0; i < 2000; i++ {
		_, done, err := cur.Next(1000)
		if err != nil {
			last = err
			break
		}
		if done {
			break
		}
	}
	_ = cur.Close()
	if errs.CodeOf(last) != errs.Cancelled {
		t.Fatalf("want CANCELLED, got %v", last)
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after a cancel")
	}
}

func TestTimeoutStopsALongStatementEvenWhenItEndsNormallyWhenKilled(t *testing.T) {
	// SLEEP returns 1 instead of failing when it is killed: the statement "succeeds".
	// The driver must still report the timeout.
	s := open(t, cfgFromEnv(t))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT SLEEP(30)"})
	if err == nil {
		_, _, err = cur.Next(10)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.Timeout {
		t.Fatalf("want TIMEOUT, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the timeout did not stop the statement promptly")
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after a timeout")
	}
}

func TestAKillNeverHitsTheNextStatement(t *testing.T) {
	// Cancel many statements in a row and run a slow-ish one right after each: none may be killed by a stray KILL.
	cfg := cfgFromEnv(t)
	s := open(t, cfg)
	for i := 0; i < 20; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT 1"})
		if err != nil {
			t.Fatal(err)
		}
		cancel() // races with the end of the statement on purpose
		_, _, _ = cur.Next(10)
		_ = cur.Close()
		if _, rows := fetch(t, s, "SELECT SLEEP(0.05) AS s, 'ok' AS v"); rows[0][1].Text != "ok" || rows[0][0].Int != 0 {
			t.Fatalf("round %d: the next statement was killed: %+v", i, rows[0])
		}
	}
}

func TestOnlyOneStatementRunsAtATime(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 2"}); errs.CodeOf(err) != errs.SessionBusy {
		t.Fatalf("want SESSION_BUSY, got %v", err)
	}
	_ = cur.Close()
	next, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 2"})
	if err != nil {
		t.Fatalf("after Close the session must be free: %v", err)
	}
	_ = next.Close()
}

func TestReadOnlySessionRefusesWritesEvenWhenTheGuardIsBypassed(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	cfg.ReadOnly = true
	s := open(t, cfg)
	for _, sql := range []string{
		"INSERT INTO dbview_t.nums VALUES (5000)",
		"CREATE TABLE dbview_t.ro_probe (a int)",
		"UPDATE dbview_t.nums SET n = n",
	} {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
		if err == nil {
			_, _, err = cur.Next(1)
			_ = cur.Close()
		}
		if errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Errorf("%s: want READONLY_BLOCKED from the server, got %v", sql, err)
		}
	}
	if _, rows := fetch(t, s, "SELECT @@SESSION.transaction_read_only"); rows[0][0].Int != 1 {
		t.Fatalf("session is not read-only: %v", rows[0][0])
	}
	// Reads still work.
	if _, rows := fetch(t, s, "SELECT COUNT(*) FROM dbview_t.nums"); rows[0][0].Int != 1000 {
		t.Fatalf("%+v", rows[0][0])
	}
}

func TestPagingWrapperRunsAndNumbersRowsCorrectly(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	p, ok := s.(driver.Pager)
	if !ok {
		t.Fatal("the mysql session must implement Pager")
	}
	for _, inner := range []string{"SELECT n FROM dbview_t.nums WHERE n <= 25 ORDER BY n", "SELECT n FROM dbview_t.nums WHERE n <= 25 ORDER BY n;"} {
		_, rows := fetch(t, s, p.WrapPage(inner, 11, 10))
		if len(rows) != 11 || rows[0][0].Int != 11 || rows[10][0].Int != 21 {
			t.Fatalf("%q: %d rows, first %v", inner, len(rows), rows[0][0])
		}
	}
}

func TestServerErrorsAreMapped(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	cases := map[string]errs.Code{
		"SELECT CAST('x' AS JSON)":             errs.DatabaseError, // 1/0 is NULL with a warning in MySQL, not an error
		"SELEC 1":                              errs.SyntaxError,
		"SELECT * FROM dbview_t.no_such":       errs.NotFound,
		"SELECT nope FROM dbview_t.nums":       errs.SyntaxError,
		"INSERT INTO dbview_t.nums VALUES (1)": errs.ConstraintViolation,
		"USE no_such_db":                       errs.NotFound,
	}
	for sql, want := range cases {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
		if err == nil {
			_, _, err = cur.Next(10)
			_ = cur.Close()
		}
		if errs.CodeOf(err) != want {
			t.Errorf("%s: got %v, want %s", sql, err, want)
		}
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after errors")
	}
}

func TestRowsAffected(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	s := open(t, cfg)
	run := func(sql string) (int64, bool) {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		defer func() { _ = cur.Close() }()
		if _, done, err := cur.Next(10); err != nil || !done {
			t.Fatalf("%s: %v %v", sql, done, err)
		}
		return cur.RowsAffected()
	}
	if n, ok := run("INSERT INTO dbview_t.items (a, b) VALUES (1, 'p'), (2, 'p'), (3, 'p')"); !ok || n != 3 {
		t.Fatalf("insert: %d %v", n, ok)
	}
	if n, ok := run("UPDATE dbview_t.items SET c = 1 WHERE b = 'p' AND a < 3"); !ok || n != 2 {
		t.Fatalf("update: %d %v", n, ok)
	}
	if n, ok := run("DELETE FROM dbview_t.items WHERE b = 'p'"); !ok || n != 3 {
		t.Fatalf("delete: %d %v", n, ok)
	}
	if _, ok := run("CREATE TABLE dbview_t.aff (a int)"); ok {
		t.Fatal("DDL has no rows-affected count")
	}
	if _, ok := run("SELECT 1"); ok {
		t.Fatal("a SELECT has no rows-affected count")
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
