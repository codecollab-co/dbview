package jdbc_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

// The real-server suites run only when the environment names a server, like the other drivers' suites:
//
//	DBVIEW_TEST_MSSQL=sqlserver://sa:<password>@127.0.0.1:55436/master
//	DBVIEW_TEST_ORACLE=oracle://dbview:<password>@127.0.0.1:55437/FREEPDB1
//
// `make mssql-up` and `make oracle-up` style commands are in _plan_docs/agents/bridge.md.

// serverConfig reads the environment variable and returns the connection settings, or skips.
func serverConfig(t *testing.T, env string, defaultPort int) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv(env)
	if raw == "" {
		t.Skipf("%s is not set", env)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s: %v", env, err)
	}
	port := defaultPort
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	pw, _ := u.User.Password()
	return driver.OpenConfig{
		Host: u.Hostname(), Port: port, User: u.User.Username(), Secret: domain.Secret(pw),
		Database: strings.TrimPrefix(u.Path, "/"), TLS: domain.TLSDisable,
	}
}

func execAll(t *testing.T, d driver.Driver, cfg driver.OpenConfig, stmts ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := d.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	for _, q := range stmts {
		cur, err := s.Query(ctx, driver.Statement{SQL: q})
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		for done := false; !done; {
			if _, done, err = cur.Next(1000); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		_ = cur.Close()
	}
}

func install(t *testing.T, spec jdbc.Spec) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := bridge.InstallDriver(ctx, spec); err != nil {
		t.Fatalf("the %s driver: %v", spec.Type.Name, err)
	}
}

func runServerContract(t *testing.T, spec jdbc.Spec, cfg driver.OpenConfig, h contract.Harness) {
	t.Helper()
	d := bridge.Driver(spec)
	h.Open = func(t *testing.T, readOnly bool) driver.Session {
		c := cfg
		c.ReadOnly = readOnly
		s, err := d.Open(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	h.WrongPassword = func(t *testing.T) error {
		c := cfg
		c.Secret = "wrong-password-1"
		s, err := d.Open(context.Background(), c)
		if err == nil {
			_ = s.Close()
		}
		return err
	}
	h.OpenMissing = func(t *testing.T) error {
		c := cfg
		c.Database, c.ReadOnly = "dbview_no_such_db", true
		s, err := d.Open(context.Background(), c)
		if err == nil {
			_ = s.Close()
		}
		return err
	}
	contract.Run(t, h)
}

func TestSQLServerContract(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_MSSQL", 1433)
	install(t, jdbc.SQLServer)
	d := bridge.Driver(jdbc.SQLServer)
	master := cfg
	master.Database = "master"
	execAll(t, d, master,
		"IF DB_ID('dbview_contract') IS NULL CREATE DATABASE dbview_contract",
		// Without row versioning a reader waits for a writer's open transaction, which the isolation test would hit.
		"ALTER DATABASE dbview_contract SET READ_COMMITTED_SNAPSHOT ON WITH ROLLBACK IMMEDIATE")
	cfg.Database = "dbview_contract"
	execAll(t, d, cfg,
		"IF OBJECT_ID('contract_items') IS NOT NULL DROP TABLE contract_items",
		"CREATE TABLE contract_items (a INT NOT NULL, b VARCHAR(20) NOT NULL, PRIMARY KEY (b, a))",
		"INSERT INTO contract_items VALUES (1, 'one'), (2, 'two')",
		"IF OBJECT_ID('contract_big') IS NOT NULL DROP TABLE contract_big",
		"SELECT TOP (1000000) CAST(ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS INT) AS n, CAST(REPLICATE('x', 200) AS VARCHAR(250)) AS pad "+
			"INTO contract_big FROM sys.all_objects a CROSS JOIN sys.all_objects b CROSS JOIN sys.all_objects c")
	runServerContract(t, jdbc.SQLServer, cfg, contract.Harness{
		Stream100k: "SELECT TOP 100000 n, pad FROM contract_big",
		Huge:       "SELECT n, pad FROM contract_big",
		Slow:       "WAITFOR DELAY '00:00:30'",
		Product:    "Microsoft SQL Server",
		Unsupported: map[contract.Feature]string{
			contract.Paging:   "SQL Server has no LIMIT and OFFSET; the driver offers no Pager",
			contract.Comments: "SQL Server keeps comments as extended properties, which JDBC metadata does not report",
			contract.DDL:      "SQL Server has no call that scripts a table; views, functions, procedures and triggers do work",
		},
		Meta: &contract.MetaFixture{
			Drop: []string{"IF OBJECT_ID('contract_meta_child') IS NOT NULL DROP TABLE contract_meta_child", "IF OBJECT_ID('contract_meta_parent') IS NOT NULL DROP TABLE contract_meta_parent"},
			Create: []string{
				"CREATE TABLE contract_meta_parent (id INT IDENTITY(1,1) PRIMARY KEY, name VARCHAR(50) NOT NULL)",
				"CREATE TABLE contract_meta_child (id INT PRIMARY KEY, parent_id INT NOT NULL, label VARCHAR(50), " +
					"CONSTRAINT contract_meta_fk FOREIGN KEY (parent_id) REFERENCES contract_meta_parent (id) ON DELETE CASCADE)",
				"CREATE INDEX contract_meta_label_idx ON contract_meta_child (label)",
			},
		},
	})
}

// TestOracleContract declares Oracle's own rules (names fold to upper case, ” is NULL) through the harness.
func TestOracleContract(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_ORACLE", 1521)
	install(t, jdbc.Oracle)
	d := bridge.Driver(jdbc.Oracle)
	execAll(t, d, cfg,
		"BEGIN EXECUTE IMMEDIATE 'DROP TABLE contract_items'; EXCEPTION WHEN OTHERS THEN NULL; END;",
		"CREATE TABLE contract_items (a NUMBER(10) NOT NULL, b VARCHAR2(20) NOT NULL, PRIMARY KEY (b, a))",
		"INSERT INTO contract_items VALUES (1, 'one')",
		"INSERT INTO contract_items VALUES (2, 'two')")
	const gen = "(SELECT level FROM dual CONNECT BY level <= 3000)"
	runServerContract(t, jdbc.Oracle, cfg, contract.Harness{
		Stream100k: "SELECT level, RPAD('x', 50, 'x') FROM dual CONNECT BY level <= 150000",
		Huge:       "SELECT level, RPAD('x', 200, 'x') FROM dual CONNECT BY level <= 1000000000",
		Slow:       "SELECT COUNT(*) FROM " + gen + " a, " + gen + " b, " + gen + " c",
		Product:    "Oracle",
		NameCase:   strings.ToUpper,
		Unsupported: map[contract.Feature]string{
			contract.EmptyString: "Oracle stores an empty string as NULL",
			contract.DDLRerun:    "DBMS_METADATA writes the table without its comments and gives system names to unnamed constraints",
		},
		Meta: oracleMeta(),
	})
}

// printTypes runs one statement and returns each cell as "column kind text".
func typesOf(t *testing.T, d driver.Driver, cfg driver.OpenConfig, sql string) []string {
	t.Helper()
	s, err := d.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer func() { _ = cur.Close() }()
	rows, _, err := cur.Next(2)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	var out []string
	for i, c := range rows[0] {
		out = append(out, cur.Columns()[i].Name+" "+c.Kind.String()+" "+c.String())
	}
	return out
}

func TestOracleTypes(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_ORACLE", 1521)
	install(t, jdbc.Oracle)
	got := typesOf(t, bridge.Driver(jdbc.Oracle), cfg, `SELECT CAST(42 AS NUMBER(10)) i, CAST(1.50 AS NUMBER(10,2)) d, 123456789012345678 big,
		TO_BINARY_DOUBLE(0.1) f, TO_BINARY_FLOAT(0.1) r, DATE '2026-12-02' dt, TIMESTAMP '2026-12-02 10:11:12.5' ts,
		TIMESTAMP '2026-12-02 10:11:12 +05:30' tz, TO_CLOB('clob') c, HEXTORAW('00FF') b, TO_NCHAR('héllo') n, NULL x, 'it''s' s FROM dual`)
	want := []string{"I int 42", "D decimal 1.5", "BIG int 123456789012345678", "F float 0.1", "R float 0.1", "DT time 2026-12-02 00:00:00",
		"TS time 2026-12-02 10:11:12.5", "TZ time", "C text clob", `B bytes \x00ff`, "N text héllo", "X null NULL", "S text it's"}
	for i, w := range want {
		if i >= len(got) || !strings.HasPrefix(got[i], w) {
			t.Errorf("cell %d: got %q, want prefix %q", i, got[i], w)
		}
	}
}

func TestSQLServerTypes(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_MSSQL", 1433)
	install(t, jdbc.SQLServer)
	got := typesOf(t, bridge.Driver(jdbc.SQLServer), cfg, `SELECT CAST(42 AS INT) i, CAST(9007199254740993 AS BIGINT) big, CAST(1.50 AS DECIMAL(10,2)) d,
		CAST(0.1 AS FLOAT) f, CAST(0.1 AS REAL) r, CAST(1 AS BIT) bit, CAST('2026-12-02' AS DATE) dt, CAST('2026-12-02 10:11:12.5' AS DATETIME2) ts,
		CAST('2026-12-02 10:11:12 +05:30' AS DATETIMEOFFSET) tz, CAST('clob' AS VARCHAR(MAX)) c, 0x00FF b, N'héllo' n, NULL x,
		CAST('00000000-0000-0000-0000-000000000001' AS UNIQUEIDENTIFIER) u, CAST('<a/>' AS XML) xm, CAST(12.5 AS MONEY) m`)
	want := []string{"i int 42", "big int 9007199254740993", "d decimal 1.50", "f float 0.1", "r float 0.1", "bit bool true", "dt time 2026-12-02",
		"ts time 2026-12-02 10:11:12.5", "tz time 2026-12-02 10:11:12", "c text clob", `b bytes \x00ff`, "n text héllo", "x null NULL",
		"u ", "xm text <a/>", "m decimal 12.50"}
	for i, w := range want {
		if i >= len(got) || !strings.HasPrefix(got[i], w) {
			t.Errorf("cell %d: got %q, want prefix %q", i, got[i], w)
		}
	}
	t.Logf("%q", got)
}

// oracleMeta is the metadata fixture for Oracle: identity column, COMMENT ON, and a PL/SQL block to drop without IF EXISTS.
func oracleMeta() *contract.MetaFixture {
	fx := metaFixture("NUMBER GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY", "VARCHAR2(50)", "")
	fx.Drop = []string{
		"BEGIN EXECUTE IMMEDIATE 'DROP TABLE contract_meta_child'; EXCEPTION WHEN OTHERS THEN NULL; END;",
		"BEGIN EXECUTE IMMEDIATE 'DROP TABLE contract_meta_parent'; EXCEPTION WHEN OTHERS THEN NULL; END;",
	}
	return fx
}
