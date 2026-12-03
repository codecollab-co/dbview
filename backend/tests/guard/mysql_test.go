package guard_test

import (
	"reflect"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

const my = domain.DialectMySQL

func myKind(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, my, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements %+v, want 1", sql, len(d.Statements), d.Statements)
	}
	return d.Statements[0].Kind
}

func TestMySQLClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// reads
		{R, "SELECT 1"}, {R, "select * from `t` where a = 1"}, {R, "(SELECT 1) UNION (SELECT 2)"}, {R, "VALUES ROW(1), ROW(2)"},
		{R, "TABLE t"}, {R, "SHOW TABLES"}, {R, "SHOW CREATE TABLE t"}, {R, "SHOW VARIABLES LIKE 'x%'"}, {R, "DESCRIBE t"},
		{R, "DESC t"}, {R, "EXPLAIN SELECT 1"}, {R, "EXPLAIN DELETE FROM t"}, {R, "EXPLAIN FORMAT=JSON DELETE FROM t"},
		{R, "EXPLAIN FORMAT = TREE SELECT 1"}, {R, "EXPLAIN FOR CONNECTION 5"}, {R, "EXPLAIN ANALYZE SELECT 1"},
		{R, "USE db"}, {R, "HELP 'x'"}, {R, "WITH x AS (SELECT 1) SELECT * FROM x"},
		{R, "SELECT SLEEP(1)"}, {R, "SELECT LAST_INSERT_ID()"}, {R, "SELECT VERSION()"},
		{R, "BEGIN"}, {R, "BEGIN WORK"}, {R, "START TRANSACTION"}, {R, "START TRANSACTION READ ONLY"},
		{R, "START TRANSACTION WITH CONSISTENT SNAPSHOT"}, {R, "COMMIT"}, {R, "ROLLBACK"}, {R, "ROLLBACK TO SAVEPOINT a"},
		{R, "SAVEPOINT a"}, {R, "RELEASE SAVEPOINT a"},
		{R, "SET NAMES utf8mb4"}, {R, "SET CHARACTER SET utf8"}, {R, "SET CHARSET utf8"}, {R, "SET time_zone = '+00:00'"},
		{R, "SET SESSION time_zone = 'UTC'"}, {R, "SET @a = 1"}, {R, "SET @name := 'x'"},

		// keywords hidden in comments, strings and identifiers are not keywords
		{R, "SELECT 'x; DROP TABLE t'"}, {R, `SELECT "x; DROP TABLE t"`}, {R, "SELECT 'it''s; DELETE FROM t'"},
		{R, `SELECT 'a\'; DROP TABLE t'`}, {R, `SELECT "a\"; DROP TABLE t"`}, {R, "SELECT `drop`, `delete` FROM `insert`"},
		{R, "SELECT 1 -- ; DROP TABLE t"}, {R, "SELECT 1 # ; DROP TABLE t"}, {R, "SELECT /* DROP TABLE t */ 1"},
		{R, "SELECT /*+ INDEX(t i) */ 1"}, {R, "SELECT `a``b` FROM t"}, {R, "SELECT 1 --\nFROM t"},
		{R, "# comment\nSELECT 1"}, {R, "-- comment\nSELECT 1"}, {R, "SELECT x'4142', b'101', 0x41"}, {R, "SELECT $a FROM t"},

		// writes
		{W, "INSERT INTO t VALUES (1)"}, {W, "INSERT t SET a = 1"}, {W, "UPDATE t SET a = 1"}, {W, "DELETE FROM t"},
		{W, "REPLACE INTO t VALUES (1)"}, {W, "INSERT INTO t VALUES (1) ON DUPLICATE KEY UPDATE a = 2"},
		{W, "CALL p()"}, {W, "DO SLEEP(1)"}, {W, "LOCK TABLES t WRITE"}, {W, "UNLOCK TABLES"},
		{W, "SELECT * FROM t FOR UPDATE"}, {W, "SELECT * FROM t FOR SHARE"}, {W, "SELECT * FROM t LOCK IN SHARE MODE"},
		{W, "SELECT 1 INTO @x"}, {W, "SELECT GET_LOCK('a', 1)"}, {W, "SELECT RELEASE_LOCK('a')"},
		{W, "WITH x AS (SELECT 1) DELETE FROM t"}, {W, "WITH x AS (SELECT 1) UPDATE t SET a = 1"},
		{W, "EXPLAIN ANALYZE DELETE FROM t"}, {W, "EXPLAIN ANALYZE FORMAT=TREE DELETE FROM t"},
		{W, "EXPLAIN FORMAT=TREE ANALYZE DELETE FROM t"},

		// structure
		{D, "CREATE TABLE t (a int)"}, {D, "DROP TABLE t"}, {D, "ALTER TABLE t ADD c int"}, {D, "TRUNCATE TABLE t"},
		{D, "RENAME TABLE a TO b"}, {D, "CREATE INDEX i ON t (a)"}, {D, "CREATE VIEW v AS SELECT 1"},
		{D, "CREATE TEMPORARY TABLE t (a int)"}, {D, "CREATE DEFINER=`a`@`b` PROCEDURE p() BEGIN END"},
		{D, "DROP INDEX i ON t"}, {D, "CREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW SET NEW.a = 1"},

		// accounts and server
		{A, "GRANT ALL ON *.* TO u"}, {A, "REVOKE ALL ON *.* FROM u"}, {A, "FLUSH PRIVILEGES"}, {A, "RESET MASTER"},
		{A, "PURGE BINARY LOGS TO 'x'"}, {A, "KILL 5"}, {A, "KILL QUERY 5"}, {A, "SHUTDOWN"}, {A, "RESTART"},
		{A, "INSTALL PLUGIN x SONAME 'y'"}, {A, "ANALYZE TABLE t"}, {A, "OPTIMIZE TABLE t"}, {A, "REPAIR TABLE t"},
		{A, "CHECK TABLE t"}, {A, "CHANGE REPLICATION SOURCE TO SOURCE_HOST='x'"}, {A, "START REPLICA"}, {A, "START SLAVE"},
		{A, "STOP REPLICA"}, {A, "LOAD DATA INFILE '/etc/passwd' INTO TABLE t"}, {A, "LOAD DATA LOCAL INFILE 'x' INTO TABLE t"},
		{A, "CREATE USER u"}, {A, "ALTER USER u IDENTIFIED BY 'x'"}, {A, "DROP USER u"}, {A, "RENAME USER a TO b"},
		{A, "CREATE ROLE r"}, {A, "CREATE DATABASE d"}, {A, "DROP DATABASE d"}, {A, "DROP SCHEMA d"},
		{A, "ALTER DATABASE d CHARACTER SET utf8"}, {A, "CREATE EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1"},
		{A, "CREATE SERVER s FOREIGN DATA WRAPPER mysql OPTIONS (HOST 'x')"}, {A, "CREATE TABLESPACE ts"},
		{A, "ALTER INSTANCE ROTATE INNODB MASTER KEY"}, {A, "CREATE UNDO TABLESPACE u ADD DATAFILE 'x'"},
		{A, "SET GLOBAL read_only = 0"}, {A, "SET PERSIST x = 1"}, {A, "SET SESSION sql_mode = ''"}, {A, "SET sql_mode = ''"},
		{A, "SET @@session.sql_mode = ''"}, {A, "SET @@global.x = 1"}, {A, "SET TRANSACTION READ WRITE"},
		{A, "SET SESSION TRANSACTION READ WRITE"}, {A, "SET PASSWORD = 'x'"}, {A, "SET ROLE r"}, {A, "SET autocommit = 1"},
		{A, "SET NAMES utf8, sql_mode = ''"}, {A, "SET @a = 1, @@global.x = 2"}, {A, "SET time_zone = 'x', @@session.sql_mode = ''"},
		{A, "SET"}, {A, "START TRANSACTION READ WRITE"},
		{A, "SELECT LOAD_FILE('/etc/passwd')"}, {A, "SELECT BENCHMARK(1000000, MD5('x'))"}, {A, "SELECT sys_exec('id')"},
		{A, "SELECT * FROM t INTO OUTFILE '/tmp/x'"}, {A, "SELECT 1 INTO DUMPFILE '/tmp/x'"},
		{A, "WITH x AS (SELECT LOAD_FILE('/x')) SELECT * FROM x"}, {A, "EXPLAIN ANALYZE SELECT LOAD_FILE('/x')"},
		{A, "SET @a = LOAD_FILE('/etc/passwd')"}, {A, "SELECT `load_file`('/etc/passwd')"},

		// unknown
		{U, "PREPARE s FROM 'DELETE FROM t'"}, {U, "EXECUTE s"}, {U, "DEALLOCATE PREPARE s"}, {U, "XA START 'x'"},
		{U, "HANDLER t OPEN"}, {U, "SELEC 1"}, {U, "garbage"}, {U, "1"}, {U, "'x'"}, {U, "("}, {U, "EXPLAIN ANALYZE"},
		{U, "EXPLAIN FORMAT"}, {U, "SELECT 'open"}, {U, `SELECT "open`}, {U, "SELECT `open"}, {U, "SELECT 1 /* open"},
		{U, "ѕelect 1"},

		// executable comments run as SQL, so a statement holding one is not readable as a comment
		{U, "SELECT 1 /*! , 2 */"}, {U, "/*!50000 DROP TABLE t */"}, {U, "SELECT /*!32302 1 */"}, {U, "SELECT 1 /*M! , 2 */"},
		{U, "SELECT 1 /*!"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := myKind(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d MySQL classification cases", len(cases))
}

func TestMySQLSplit(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"two", "SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"hash comment hides semicolon", "SELECT 1 # ;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash space is a comment", "SELECT 1 -- ;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash tab is a comment", "SELECT 1 --\t;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash with text after it at the end is a comment", "SELECT 1; -- done", []string{"SELECT 1"}},
		{"a bare dash dash at the very end is two minus signs (conservative)", "SELECT 1; --", []string{"SELECT 1", "--"}},
		{"dash dash without space is not a comment", "SELECT 1--1; SELECT 2", []string{"SELECT 1--1", "SELECT 2"}},
		{"backslash escapes the quote", `SELECT 'a\';b'; SELECT 2`, []string{`SELECT 'a\';b'`, "SELECT 2"}},
		{"backslash in double quotes", `SELECT "a\";b"; SELECT 2`, []string{`SELECT "a\";b"`, "SELECT 2"}},
		{"doubled quote", "SELECT 'a'';b'; SELECT 2", []string{"SELECT 'a'';b'", "SELECT 2"}},
		{"backticks", "SELECT `a;b`; SELECT 2", []string{"SELECT `a;b`", "SELECT 2"}},
		{"doubled backtick", "SELECT `a``;b`; SELECT 2", []string{"SELECT `a``;b`", "SELECT 2"}},
		{"comments do not nest", "SELECT /* a /* b */ 1; SELECT 2", []string{"SELECT /* a /* b */ 1", "SELECT 2"}},
		{"dollar signs are plain", "SELECT $$; SELECT 2", []string{"SELECT $$", "SELECT 2"}},
		{"hint comment kept", "SELECT /*+ x */ 1", []string{"SELECT /*+ x */ 1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeFull, my, tc.sql)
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

// The same text means different things in the two dialects. Each must be read with its own
// rules, so a statement that is one SELECT in one dialect may hide a write in the other.
func TestDialectsDisagreeOnPurpose(t *testing.T) {
	cases := []struct {
		name, sql        string
		pgKind, myKind   guard.Kind
		pgCount, myCount int
	}{
		// MySQL: a backslash escapes the quote, so the DROP is inside the string. Postgres: the string ends at the quote.
		{"backslash quote", `SELECT 'a\'; DROP TABLE t; -- '`, guard.KindDDL, guard.KindRead, 2, 1},
		// MySQL: # starts a comment that hides the rest of the line. Postgres: # is not a comment, so the DROP runs.
		{"hash comment", "SELECT 1 # ; DROP TABLE t", guard.KindDDL, guard.KindRead, 2, 1},
		// Postgres: dollar quotes hide the DROP. MySQL: $$ is not a quote, so the semicolons split.
		{"dollar quote", "SELECT $$ ; DROP TABLE t; $$", guard.KindRead, guard.KindUnknown, 1, 3},
	}
	worst := func(d guard.Decision) guard.Kind {
		var k guard.Kind
		for _, s := range d.Statements {
			k = max(k, s.Kind)
		}
		return k
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, tc.sql)
			if err != nil {
				t.Fatal(err)
			}
			m, err := guard.Check(ui, domain.ModeFull, my, tc.sql)
			if err != nil {
				t.Fatal(err)
			}
			if worst(p) != tc.pgKind || len(p.Statements) != tc.pgCount {
				t.Errorf("postgres: %d statements, worst %s; want %d, %s", len(p.Statements), worst(p), tc.pgCount, tc.pgKind)
			}
			if worst(m) != tc.myKind || len(m.Statements) != tc.myCount {
				t.Errorf("mysql: %d statements, worst %s; want %d, %s", len(m.Statements), worst(m), tc.myCount, tc.myKind)
			}
		})
	}
}

func TestMySQLReadOnlyBlocksHiddenWrites(t *testing.T) {
	hidden := []string{
		"SELECT 1; DELETE FROM t", "SELECT 1 /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t", "# c\nDELETE FROM t",
		"SELECT 1 /*! ; DELETE FROM t */", "SELECT 1 /*!50000 INTO OUTFILE '/x' */", "SELECT * INTO OUTFILE '/tmp/x' FROM t",
		"SET @@session.transaction_read_only = 0; DELETE FROM t", "SET SESSION TRANSACTION READ WRITE; DELETE FROM t",
		"START TRANSACTION READ WRITE; DELETE FROM t", "SELECT LOAD_FILE('/etc/passwd')", "LOAD DATA LOCAL INFILE 'x' INTO TABLE t",
		"WITH x AS (SELECT 1) DELETE FROM t", "SELECT GET_LOCK('a', 1)", "SELECT * FROM t FOR UPDATE",
		"PREPARE s FROM 'DELETE FROM t'; EXECUTE s", "CALL p()", "DO RELEASE_LOCK('x')", "S\u200bELECT 1",
		"SELECT 1;\u2028DROP TABLE t",
	}
	for _, sql := range hidden {
		d, err := guard.Check(ui, domain.ModeReadOnly, my, sql)
		if err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
		if d.Verdict != guard.Block || d.BlockCode != errs.ReadonlyBlocked {
			t.Errorf("%q: %s %s", sql, d.Verdict, d.BlockCode)
		}
	}
}

func TestUnknownDialectIsRejected(t *testing.T) {
	for _, d := range []domain.Dialect{"", "db2"} {
		if _, err := guard.Check(ui, domain.ModeFull, d, "SELECT 1"); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("dialect %q: %v", d, err)
		}
	}
}

func FuzzCheckMySQL(f *testing.F) {
	for _, s := range []string{
		"SELECT 1", "SELECT 1; DROP TABLE t", `SELECT 'a\'; DROP TABLE t`, "SELECT 1 # x\n; DELETE FROM t", "SELECT /*! 1 */",
		"SET @a = 1", "EXPLAIN ANALYZE DELETE FROM t", "SELECT `a``b`", "-- x\nSELECT 1", "SELECT 1--1", "\xff\xfe",
		"SELECT \"x\\\"; DROP TABLE t\"", "SELECT 1 /* a /* b */ ; DROP TABLE t",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, mode := range []domain.AccessMode{domain.ModeReadOnly, domain.ModeAsk, domain.ModeFull} {
			if _, err := guard.Check(ui, mode, my, sql); err != nil && errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("unexpected error %v", err)
			}
		}
		d, err := guard.Check(ui, domain.ModeReadOnly, my, sql)
		if err != nil {
			return
		}
		for _, st := range d.Statements {
			if st.SQL == "" {
				t.Fatalf("empty statement from %q", sql)
			}
			again, err := guard.Check(ui, domain.ModeReadOnly, my, st.SQL)
			if err != nil || len(again.Statements) != 1 || again.Statements[0].Kind != st.Kind || again.Statements[0].SQL != st.SQL {
				t.Fatalf("statement %q (from %q) does not re-check as itself: %+v %v", st.SQL, sql, again.Statements, err)
			}
			if d.Verdict == guard.Allow && st.Kind != guard.KindRead {
				t.Fatalf("read-only allowed a %s statement %q in %q", st.Kind, st.SQL, sql)
			}
		}
	})
}
