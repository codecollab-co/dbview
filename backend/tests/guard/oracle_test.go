package guard_test

import (
	"reflect"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
)

const ora = domain.DialectOracle

func oraKind(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, ora, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements %+v, want 1", sql, len(d.Statements), d.Statements)
	}
	return d.Statements[0].Kind
}

func TestOracleClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// reads
		{R, "SELECT 1 FROM dual"}, {R, "select * from emp where a = 1 order by 1"}, {R, "(SELECT 1 FROM dual) UNION (SELECT 2 FROM dual)"},
		{R, "WITH x AS (SELECT 1 a FROM dual) SELECT * FROM x"}, {R, "SELECT /*+ PARALLEL(4) */ * FROM t"}, {R, "SELECT * FROM t AS OF TIMESTAMP SYSDATE - 1"},
		{R, "SELECT * FROM t FETCH FIRST 10 ROWS ONLY"}, {R, "SELECT * FROM v$session"}, {R, "SELECT * FROM t@remote"}, {R, "SELECT seq.CURRVAL FROM dual"},
		{R, "EXPLAIN PLAN FOR SELECT 1 FROM dual"}, {R, "EXPLAIN PLAN FOR DELETE FROM t"}, {R, "COMMIT"}, {R, "COMMIT WORK"}, {R, "ROLLBACK"},
		{R, "ROLLBACK TO SAVEPOINT a"}, {R, "SAVEPOINT a"}, {R, "BEGIN"}, {R, "END"}, {R, "SET TRANSACTION READ ONLY"},
		{R, "ALTER SESSION SET NLS_DATE_FORMAT = 'YYYY-MM-DD'"}, {R, "ALTER SESSION SET CURRENT_SCHEMA = hr"}, {R, "ALTER SESSION SET TIME_ZONE = 'UTC'"},

		// strings, comments and quoted names hide nothing
		{R, "SELECT 'x; DROP TABLE t' FROM dual"}, {R, "SELECT 'it''s; DELETE FROM t' FROM dual"}, {R, "SELECT 1 FROM dual -- ; DROP TABLE t"},
		{R, "SELECT /* DROP TABLE t */ 1 FROM dual"}, {R, `SELECT "drop", "delete" FROM "insert"`}, {R, "SELECT q'[x; DROP TABLE t]' FROM dual"},
		{R, "SELECT q'[it's; DROP TABLE t]' FROM dual"}, {R, "SELECT q'!a'b; DROP TABLE t!' FROM dual"}, {R, "SELECT nq'{a'b; DROP}' FROM dual"},
		{R, "SELECT q'(x)' || q'<y>' FROM dual"}, {R, `SELECT 'a\' FROM dual`},

		// writes
		{W, "INSERT INTO t VALUES (1)"}, {W, "UPDATE t SET a = 1"}, {W, "DELETE FROM t"}, {W, "MERGE INTO t USING s ON (1=1) WHEN MATCHED THEN DELETE"},
		{W, "INSERT ALL INTO t VALUES (1) SELECT 1 FROM dual"}, {W, "CALL my_proc()"}, {W, "LOCK TABLE t IN EXCLUSIVE MODE"},
		{W, "SELECT * FROM t FOR UPDATE"}, {W, "SELECT * FROM t FOR UPDATE NOWAIT"}, {W, "SELECT seq.NEXTVAL FROM dual"},
		{W, "WITH x AS (SELECT 1 a FROM dual) DELETE FROM t"}, {W, "WITH x AS (SELECT 1 a FROM dual) INSERT INTO t SELECT * FROM x"},
		{W, "BEGIN DELETE FROM t"}, {W, "BEGIN my_proc"}, {W, "DECLARE x NUMBER"},

		// structure
		{D, "CREATE TABLE t (a number)"}, {D, "ALTER TABLE t ADD (b number)"}, {D, "DROP TABLE t"}, {D, "TRUNCATE TABLE t"}, {D, "CREATE OR REPLACE VIEW v AS SELECT 1 FROM dual"},
		{D, "RENAME t TO u"}, {D, "COMMENT ON TABLE t IS 'x'"}, {D, "CREATE INDEX i ON t (a)"}, {D, "CREATE SEQUENCE s"}, {D, "DROP TABLE t PURGE"},

		// server and accounts
		{A, "GRANT SELECT ON t TO u"}, {A, "REVOKE SELECT ON t FROM u"}, {A, "CREATE USER u IDENTIFIED BY p"}, {A, "DROP USER u CASCADE"}, {A, "ALTER USER u ACCOUNT LOCK"},
		{A, "CREATE ROLE r"}, {A, "ALTER SYSTEM KILL SESSION '1,2'"}, {A, "ALTER SYSTEM SET x = 1"}, {A, "CREATE DATABASE LINK l CONNECT TO u IDENTIFIED BY p USING 'x'"},
		{A, "CREATE PUBLIC SYNONYM s FOR t"}, {A, "CREATE DIRECTORY d AS '/tmp'"}, {A, "ALTER DATABASE OPEN"}, {A, "CREATE TABLESPACE ts"}, {A, "ALTER PLUGGABLE DATABASE x CLOSE"},
		{A, "ALTER SESSION SET EVENTS '10046 trace name context forever'"}, {A, "ALTER SESSION SET SQL_TRACE = TRUE"}, {A, "ALTER SESSION SET NLS_DATE_FORMAT = 'x' SQL_TRACE = TRUE"},
		{A, "ALTER SESSION SET"}, {A, "ALTER SESSION ENABLE PARALLEL DML"}, {A, "SET TRANSACTION READ WRITE"}, {A, "SET"}, {A, "SET ROLE ALL"}, {A, "SET CONSTRAINTS ALL DEFERRED"}, {A, "ANALYZE TABLE t COMPUTE STATISTICS"},
		{A, "AUDIT ALL"}, {A, "FLASHBACK TABLE t TO BEFORE DROP"}, {A, "PURGE RECYCLEBIN"},
		{A, "SELECT DBMS_RANDOM.VALUE FROM dual"}, {A, "SELECT UTL_HTTP.REQUEST('http://x') FROM dual"}, {A, "SELECT dbms_lock.sleep(5) FROM dual"},
		{A, "BEGIN DBMS_LOCK.SLEEP(5)"}, {A, "SELECT * FROM TABLE(DBMS_XPLAN.DISPLAY)"},

		// unknown: default deny
		{U, "SELEC 1"}, {U, "garbage"}, {U, "1"}, {U, "'x'"}, {U, "("}, {U, "SELECT 'open"}, {U, `SELECT "open`}, {U, "SELECT 1 /* open"}, {U, "SELECT q'[open"}, {U, "ѕelect 1"},
		{U, "WITH FUNCTION f RETURN NUMBER IS BEGIN RETURN 1 END SELECT f FROM dual"}, {U, "EXPLAIN SELECT 1"}, {U, "EXPLAIN PLAN"}, {U, "DESCRIBE t"},
		{U, "SHOW TABLES"}, {U, "USE db"}, {U, "VALUES (1)"}, {U, "CONNECT u/p"}, {U, "/"}, {U, "SPOOL x"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := oraKind(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d Oracle classification cases", len(cases))
}

func TestOracleSplit(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"two", "SELECT 1 FROM dual; SELECT 2 FROM dual", []string{"SELECT 1 FROM dual", "SELECT 2 FROM dual"}},
		{"q quote hides a semicolon", "SELECT q'[a;b]' FROM dual; SELECT 2 FROM dual", []string{"SELECT q'[a;b]' FROM dual", "SELECT 2 FROM dual"}},
		{"q quote may hold a single quote", "SELECT q'[it's;]' FROM dual; SELECT 2", []string{"SELECT q'[it's;]' FROM dual", "SELECT 2"}},
		{"q quote with other delimiters", "SELECT q'!a;b!', q'{c;d}', q'<e;f>', q'(g;h)' FROM dual; SELECT 2", []string{"SELECT q'!a;b!', q'{c;d}', q'<e;f>', q'(g;h)' FROM dual", "SELECT 2"}},
		{"nq quote", "SELECT nq'[a;b]' FROM dual; SELECT 2", []string{"SELECT nq'[a;b]' FROM dual", "SELECT 2"}},
		{"q followed by plain string", "SELECT q, 'a;b' FROM t; SELECT 2", []string{"SELECT q, 'a;b' FROM t", "SELECT 2"}},
		{"comments do not nest", "SELECT /* a /* b */ 1 FROM dual; SELECT 2", []string{"SELECT /* a /* b */ 1 FROM dual", "SELECT 2"}},
		{"doubled quote", "SELECT 'a'';b' FROM dual; SELECT 2", []string{"SELECT 'a'';b' FROM dual", "SELECT 2"}},
		{"backslash is not an escape", `SELECT 'a\' FROM dual; SELECT 2`, []string{`SELECT 'a\' FROM dual`, "SELECT 2"}},
		{"double quote identifier", `SELECT "a;b" FROM dual; SELECT 2`, []string{`SELECT "a;b" FROM dual`, "SELECT 2"}},
		{"plsql block splits at its inner semicolon (known limit)", "BEGIN DELETE FROM t; END;", []string{"BEGIN DELETE FROM t", "END"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeFull, ora, tc.sql)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, len(d.Statements))
			for i, s := range d.Statements {
				got[i] = s.SQL
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// A comment that does not nest in Oracle would hide a DROP if it were read as nesting.
func TestOracleCommentsDoNotNest(t *testing.T) {
	d, _ := guard.Check(ui, domain.ModeFull, ora, "SELECT 1 FROM dual /* /* */; DROP TABLE t; /* */")
	if len(d.Statements) != 2 || d.Statements[1].Kind != guard.KindDDL {
		t.Fatalf("the DROP must be seen: %+v", d.Statements)
	}
}

func TestOracleReadOnlyBlocksHiddenWrites(t *testing.T) {
	hidden := []string{
		"SELECT 1 FROM dual; DELETE FROM t", "SELECT 1 FROM dual /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t",
		"SELECT q'[ ' ]' FROM dual; DROP TABLE t; SELECT '", "SELECT * FROM t FOR UPDATE", "SELECT seq.NEXTVAL FROM dual",
		"SELECT UTL_HTTP.REQUEST('x') FROM dual", "BEGIN DELETE FROM t", "S\u200bELECT 1 FROM dual", "SELECT 1 FROM dual;\u2028DROP TABLE t",
		"CALL p()", "SET TRANSACTION READ WRITE", "ALTER SESSION SET SQL_TRACE = TRUE",
	}
	for _, sql := range hidden {
		d, err := guard.Check(ui, domain.ModeReadOnly, ora, sql)
		if err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
		if d.Verdict != guard.Block {
			t.Errorf("%q: verdict %s, want block", sql, d.Verdict)
		}
	}
}
