package guard_test

import (
	"reflect"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

const ma = domain.DialectMariaDB

func maKind(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, ma, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements %+v, want 1", sql, len(d.Statements), d.Statements)
	}
	return d.Statements[0].Kind
}

func TestMariaDBClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// reads shared with MySQL
		{R, "SELECT 1"}, {R, "select * from `t` where a = 1"}, {R, "(SELECT 1) UNION (SELECT 2)"}, {R, "VALUES (1), (2)"},
		{R, "TABLE t"}, {R, "SHOW TABLES"}, {R, "SHOW CREATE TABLE t"}, {R, "SHOW CREATE SEQUENCE s"}, {R, "SHOW EXPLAIN FOR 5"},
		{R, "SHOW TABLES LIKE 'a%'"}, {R, "DESCRIBE t"}, {R, "DESC t"}, {R, "EXPLAIN SELECT 1"}, {R, "EXPLAIN DELETE FROM t"},
		{R, "EXPLAIN EXTENDED SELECT 1"}, {R, "EXPLAIN PARTITIONS SELECT 1"}, {R, "EXPLAIN FORMAT=JSON DELETE FROM t"},
		{R, "USE db"}, {R, "WITH x AS (SELECT 1) SELECT * FROM x"}, {R, "SELECT SLEEP(1)"}, {R, "SELECT VERSION()"},
		{R, "BEGIN"}, {R, "START TRANSACTION READ ONLY"}, {R, "COMMIT"}, {R, "ROLLBACK"}, {R, "SAVEPOINT a"},
		{R, "SET NAMES utf8mb4"}, {R, "SET time_zone = '+00:00'"}, {R, "SET @a = 1"}, {R, "SET @n := 'x'"},

		// MariaDB reads: sequences that only look, versioned tables, HANDLER, ANALYZE of a read
		{R, "SELECT LASTVAL(s)"}, {R, "SELECT PREVIOUS VALUE FOR s"}, {R, "SELECT * FROM s"},
		{R, "SELECT * FROM t FOR SYSTEM_TIME ALL"}, {R, "SELECT * FROM t FOR SYSTEM_TIME AS OF TIMESTAMP '2026-01-01'"},
		{R, "SELECT * FROM t FOR SYSTEM_TIME BETWEEN '2026-01-01' AND NOW()"}, {R, "SELECT a FROM t FOR SYSTEM_TIME FROM x TO y"},
		{R, "HANDLER t OPEN"}, {R, "HANDLER db.t OPEN AS h"}, {R, "HANDLER t READ FIRST"}, {R, "HANDLER t READ `PRIMARY` NEXT LIMIT 5"},
		{R, "HANDLER t CLOSE"}, {R, "ANALYZE SELECT * FROM t"}, {R, "ANALYZE FORMAT=JSON SELECT * FROM t"},
		{R, "SELECT 1 /*+ hint */"}, {R, "SELECT /* m! */ 1"}, {R, "SELECT 1 /* !50000 , 2 */"}, {R, "SELECT 1 /*m!100100 , 2 */"},
		{R, "SELECT 'NEXT VALUE FOR s'"}, {R, "SELECT `next`, `value` FROM t"},
		{R, "SET STATEMENT max_statement_time=5 FOR SELECT 1"}, {R, "SET STATEMENT max_statement_time=1, sql_select_limit=10 FOR SELECT * FROM t"},
		{R, "SET STATEMENT time_zone='+00:00' FOR SELECT NOW()"},

		// writes: sequences count as writes in every spelling
		{W, "SELECT NEXTVAL(s)"}, {W, "SELECT nextval(`s`)"}, {W, "SELECT `nextval`(s)"}, {W, "SELECT NEXT VALUE FOR s"},
		{W, "SELECT next  value\nfor s"}, {W, "SELECT SETVAL(s, 10)"}, {W, "SELECT s.nextval"}, {W, "SELECT a FROM t WHERE a = NEXTVAL(s)"},
		{W, "INSERT INTO t VALUES (NEXT VALUE FOR s)"}, {W, "SET @a = NEXTVAL(s)"}, {W, "SET @a = NEXT VALUE FOR s"},
		{W, "SELECT 1 FROM (SELECT NEXT VALUE FOR s) x"}, {W, "WITH x AS (SELECT NEXTVAL(s)) SELECT * FROM x"},
		{W, "EXPLAIN SELECT NEXTVAL(s)"}, {W, "EXPLAIN SELECT * FROM t WHERE a = NEXT VALUE FOR s"},
		{W, "SHOW TABLES WHERE NEXTVAL(s) > 0"}, {W, "HANDLER t READ FIRST WHERE a = NEXTVAL(s)"},
		{W, "ANALYZE SELECT NEXTVAL(s)"}, {W, "SET STATEMENT max_statement_time=5 FOR SELECT NEXTVAL(s)"},
		{W, "INSERT INTO t VALUES (1) RETURNING a"}, {W, "INSERT INTO t (a) SELECT 1 RETURNING *"}, {W, "DELETE FROM t RETURNING *"},
		{W, "DELETE FROM t WHERE a = 1 RETURNING a, b"}, {W, "REPLACE INTO t VALUES (1) RETURNING a"},
		{W, "WITH x AS (SELECT 1) DELETE FROM t RETURNING *"}, {W, "UPDATE t SET a = 1"}, {W, "INSERT INTO t SET a = 1"},
		{W, "DELETE HISTORY FROM t BEFORE SYSTEM_TIME '2026-01-01'"}, {W, "SELECT * FROM t FOR UPDATE"}, {W, "SELECT * FROM t FOR UPDATE NOWAIT"},
		{W, "SELECT * FROM t FOR UPDATE WAIT 5"}, {W, "SELECT * FROM t FOR UPDATE SKIP LOCKED"}, {W, "SELECT * FROM t LOCK IN SHARE MODE"},
		{W, "SELECT * FROM t FOR SYSTEM_TIME ALL FOR UPDATE"}, {W, "SELECT 1 INTO @x"}, {W, "SELECT GET_LOCK('a', 1)"},
		{W, "CALL p()"}, {W, "DO NEXTVAL(s)"}, {W, "LOCK TABLES t WRITE"},
		{W, "ANALYZE DELETE FROM t"}, {W, "ANALYZE FORMAT=JSON DELETE FROM t WHERE a = 1"}, {W, "ANALYZE UPDATE t SET a = 1"},
		{W, "ANALYZE INSERT INTO t VALUES (1)"}, {W, "ANALYZE ANALYZE DELETE FROM t"},
		{W, "SET STATEMENT max_statement_time=5 FOR DELETE FROM t"}, {W, "SET STATEMENT max_statement_time=5 FOR INSERT INTO t VALUES (1)"},

		// structure
		{D, "CREATE TABLE t (a int)"}, {D, "CREATE OR REPLACE TABLE t (a int)"}, {D, "CREATE TABLE t (a int) WITH SYSTEM VERSIONING"},
		{D, "ALTER TABLE t ADD SYSTEM VERSIONING"}, {D, "ALTER TABLE t DROP SYSTEM VERSIONING"}, {D, "DROP TABLE IF EXISTS user"},
		{D, "CREATE SEQUENCE s"}, {D, "CREATE OR REPLACE SEQUENCE s START WITH 5"}, {D, "CREATE SEQUENCE IF NOT EXISTS s"},
		{D, "ALTER SEQUENCE s RESTART 1"}, {D, "DROP SEQUENCE s"}, {D, "DROP SEQUENCE IF EXISTS s"}, {D, "TRUNCATE TABLE t"},
		{D, "CREATE INDEX i ON t (a)"}, {D, "CREATE VIEW v AS SELECT 1"}, {D, "CREATE OR REPLACE VIEW v AS SELECT 1"},
		{D, "CREATE ALGORITHM=UNDEFINED DEFINER=`a`@`b` SQL SECURITY DEFINER VIEW v AS SELECT 1"},
		{D, "CREATE DEFINER=`a`@`b` PROCEDURE p() BEGIN END"}, {D, "CREATE DEFINER=a@b TRIGGER x BEFORE INSERT ON t FOR EACH ROW SET NEW.a = 1"},
		{D, "CREATE FUNCTION f(a INT) RETURNS INT RETURN a + 1"}, {D, "RENAME TABLE a TO b"}, {D, "DROP INDEX i ON t"},
		{D, "CREATE TEMPORARY TABLE t (a int)"},

		// accounts, server, files, plugins
		{A, "GRANT ALL ON *.* TO u"}, {A, "REVOKE ALL ON *.* FROM u"}, {A, "FLUSH PRIVILEGES"}, {A, "RESET MASTER"},
		{A, "PURGE BINARY LOGS TO 'x'"}, {A, "KILL 5"}, {A, "KILL QUERY 5"}, {A, "KILL CONNECTION 5"}, {A, "KILL SOFT QUERY ID 'x'"},
		{A, "KILL USER u"}, {A, "SHUTDOWN"}, {A, "INSTALL SONAME 'x'"}, {A, "INSTALL PLUGIN x SONAME 'y'"}, {A, "UNINSTALL SONAME 'x'"},
		{A, "UNINSTALL PLUGIN x"}, {A, "CREATE FUNCTION f RETURNS STRING SONAME 'udf.so'"}, {A, "CREATE OR REPLACE AGGREGATE FUNCTION f RETURNS INT SONAME 'udf.so'"},
		{A, "BACKUP STAGE START"}, {A, "BACKUP LOCK t"}, {A, "BACKUP STAGE END"},
		{A, "ANALYZE TABLE t"}, {A, "ANALYZE LOCAL TABLE t"}, {A, "ANALYZE NO_WRITE_TO_BINLOG TABLE t"}, {A, "ANALYZE TABLE t PERSISTENT FOR ALL"},
		{A, "OPTIMIZE TABLE t"}, {A, "REPAIR TABLE t"}, {A, "CHECK TABLE t"}, {A, "CHANGE MASTER TO MASTER_HOST='x'"}, {A, "START SLAVE"},
		{A, "STOP SLAVE"}, {A, "START TRANSACTION READ WRITE"}, {A, "LOAD DATA INFILE '/etc/passwd' INTO TABLE t"},
		{A, "LOAD DATA LOCAL INFILE 'x' INTO TABLE t"}, {A, "LOAD XML INFILE 'x' INTO TABLE t"}, {A, "LOAD INDEX INTO CACHE t"},
		{A, "CREATE USER u"}, {A, "CREATE OR REPLACE USER u"}, {A, "ALTER USER u IDENTIFIED BY 'x'"}, {A, "DROP USER IF EXISTS u"},
		{A, "RENAME USER a TO b"}, {A, "CREATE ROLE r"}, {A, "CREATE OR REPLACE ROLE r"}, {A, "DROP ROLE r"}, {A, "CREATE DATABASE d"},
		{A, "CREATE OR REPLACE DATABASE d"}, {A, "DROP DATABASE d"}, {A, "DROP SCHEMA IF EXISTS d"}, {A, "ALTER DATABASE d CHARACTER SET utf8"},
		{A, "CREATE EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1"}, {A, "CREATE DEFINER=`a`@`b` EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1"},
		{A, "CREATE SERVER s FOREIGN DATA WRAPPER mysql OPTIONS (HOST 'x')"},
		{A, "SELECT LOAD_FILE('/etc/passwd')"}, {A, "SELECT `load_file`('/etc/passwd')"}, {A, "SELECT BENCHMARK(1000000, MD5('x'))"},
		{A, "SELECT MASTER_GTID_WAIT('0-1-1')"}, {A, "SELECT SPIDER_DIRECT_SQL('delete from t', '', 'srv \"s\"')"}, {A, "SELECT sys_exec('id')"},
		{A, "SELECT * FROM t INTO OUTFILE '/tmp/x'"}, {A, "SELECT 1 INTO DUMPFILE '/tmp/x'"},
		{A, "WITH x AS (SELECT LOAD_FILE('/x')) SELECT * FROM x"}, {A, "EXPLAIN SELECT LOAD_FILE('/x')"}, {A, "SHOW TABLES WHERE LOAD_FILE('/x')"},
		{A, "SET @a = LOAD_FILE('/etc/passwd')"}, {A, "ANALYZE SELECT LOAD_FILE('/x')"}, {A, "ANALYZE SELECT * FROM t INTO OUTFILE '/tmp/x'"},
		{A, "SET GLOBAL read_only = 0"}, {A, "SET SESSION sql_mode = ''"}, {A, "SET sql_mode = ORACLE"}, {A, "SET @@session.tx_read_only = 0"},
		{A, "SET SESSION TRANSACTION READ WRITE"}, {A, "SET PASSWORD = 'x'"}, {A, "SET ROLE r"}, {A, "SET DEFAULT ROLE r FOR u"},
		{A, "SET NAMES utf8, sql_mode = ''"}, {A, "SET"},

		// SET STATEMENT may change a session setting for one statement, so it is admin unless the setting is harmless
		{A, "SET STATEMENT tx_read_only=0 FOR DELETE FROM t"}, {A, "SET STATEMENT transaction_read_only=0 FOR SELECT 1"},
		{A, "SET STATEMENT sql_mode='' FOR SELECT 1"}, {A, "SET STATEMENT max_statement_time=5, tx_read_only=0 FOR SELECT 1"},
		{A, "SET STATEMENT tx_read_only=0, max_statement_time=5 FOR SELECT 1"}, {A, "SET STATEMENT autocommit=1 FOR SELECT 1"},
		{A, "SET STATEMENT sql_log_bin=0 FOR SELECT 1"}, {A, "SET STATEMENT foreign_key_checks=0 FOR SELECT 1"},
		{A, "SET STATEMENT tx_read_only=0 FOR SELECT LOAD_FILE('/x')"},

		// unknown: default deny
		{U, "PREPARE s FROM 'DELETE FROM t'"}, {U, "EXECUTE s"}, {U, "EXECUTE IMMEDIATE 'DELETE FROM t'"}, {U, "DEALLOCATE PREPARE s"},
		{U, "XA START 'x'"}, {U, "SIGNAL SQLSTATE '45000'"}, {U, "GET DIAGNOSTICS @a = ROW_COUNT"}, {U, "SELEC 1"}, {U, "garbage"},
		{U, "1"}, {U, "'x'"}, {U, "("}, {U, "ANALYZE"}, {U, "ANALYZE FORMAT=JSON"}, {U, "ANALYZE FORMAT"}, {U, "EXPLAIN ANALYZE"},
		{U, "SELECT 'open"}, {U, `SELECT "open`}, {U, "SELECT `open"}, {U, "SELECT 1 /* open"}, {U, "ѕelect 1"},
		{U, "DECLARE x INT"}, {U, "BEGIN NULL"}, {U, "BEGIN DELETE FROM t END"}, {R, "BEGIN WORK"}, {U, "SET STATEMENT"}, {U, "SET STATEMENT max_statement_time=5"}, {U, "SET STATEMENT max_statement_time FOR SELECT 1"},
		{U, "SET STATEMENT max_statement_time=5 SELECT 1"}, {U, "SET STATEMENT FOR SELECT 1"}, {U, "SET STATEMENT max_statement_time=5 FOR"},
		{U, "SET STATEMENT max_statement_time=5 FOR SELEC 1"}, {U, "SET STATEMENT max_statement_time=5, FOR SELECT 1"},
		{U, "SET STATEMENT max_statement_time=(SELECT 1) FOR SELECT 1"}, {U, "SET STATEMENT @@max_statement_time=5 FOR SELECT 1"},
		{U, "SET STATEMENT max_statement_time=-1 FOR SELECT 1"},

		// executable comments: the server runs the text inside, so the statement cannot be read
		{U, "SELECT 1 /*! , 2 */"}, {U, "/*!50000 DROP TABLE t */"}, {U, "SELECT /*!32302 1 */"}, {U, "SELECT 1 /*M! , 2 */"},
		{U, "SELECT 1 /*M!100100 , 2 */"}, {U, "SELECT 1 /*M!999999 , 2 */"}, {U, "/*M!100100 DELETE FROM t */"}, {U, "/*!100000 DELETE FROM t */"},
		{U, "SELECT 1 /*!999999 , 2 */"}, {U, "SELECT 1 /*!M100100 , 2 */"}, {U, "SELECT 1 /*!"}, {U, "SELECT 1 /*M!"},
		{U, "/*!50000 SET STATEMENT tx_read_only=0 FOR */ DELETE FROM t"}, {U, "SELECT 1 /*!50000 ; DELETE FROM t */"},
		{U, "SELECT /*! 1 */ 1; "}, {U, "SELECT 1 /*!*/"}, {U, "SELECT 1 /*M!*/"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := maKind(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d MariaDB classification cases", len(cases))
}

func TestMariaDBSplit(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"two", "SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"hash comment hides semicolon", "SELECT 1 # ;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash space is a comment", "SELECT 1 -- ;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash without space is not a comment", "SELECT 1--1; SELECT 2", []string{"SELECT 1--1", "SELECT 2"}},
		{"backslash escapes the quote", `SELECT 'a\';b'; SELECT 2`, []string{`SELECT 'a\';b'`, "SELECT 2"}},
		{"backslash in double quotes", `SELECT "a\";b"; SELECT 2`, []string{`SELECT "a\";b"`, "SELECT 2"}},
		{"backticks", "SELECT `a;b`; SELECT 2", []string{"SELECT `a;b`", "SELECT 2"}},
		{"comments do not nest", "SELECT /* a /* b */ 1; SELECT 2", []string{"SELECT /* a /* b */ 1", "SELECT 2"}},
		{"a lower-case m! is a plain comment on the server", "SELECT /*m!100100 x */ 1; SELECT 2", []string{"SELECT /*m!100100 x */ 1", "SELECT 2"}},
		{"dollar signs are plain", "SELECT $$; SELECT 2", []string{"SELECT $$", "SELECT 2"}},
		{"hint comment kept", "SELECT /*+ x */ 1", []string{"SELECT /*+ x */ 1"}},
		// DELIMITER is a client command the server never sees: the guard splits at every semicolon,
		// so the pieces are judged one by one (and the server rejects DELIMITER itself).
		{"delimiter is not understood", "DELIMITER ;;\nSELECT 1;;", []string{"DELIMITER", "SELECT 1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeFull, ma, tc.sql)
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

// Bypass attempts. Each must be blocked in a read-only connection and must not need
// approval-free passage in ask mode.
func TestMariaDBReadOnlyBlocksHiddenWrites(t *testing.T) {
	hidden := []string{
		"SELECT 1; DELETE FROM t", "SELECT 1 /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t", "# c\nDELETE FROM t",
		"SELECT 1 /*! ; DELETE FROM t */", "SELECT 1 /*M! ; DELETE FROM t */", "SELECT 1 /*M!100100 ; DELETE FROM t */",
		"SELECT 1 /*!50000 INTO OUTFILE '/x' */", "SELECT 1 /*!999999 */ ; DELETE FROM t",
		"DELIMITER ;;\nDELETE FROM t;;", "DELIMITER $$\nSELECT 1 $$ DELETE FROM t $$",
		"SET STATEMENT tx_read_only=0 FOR DELETE FROM t", "SET STATEMENT transaction_read_only=0 FOR DELETE FROM t",
		"SET STATEMENT max_statement_time=5 FOR DELETE FROM t", "SET STATEMENT max_statement_time=NEXT VALUE FOR DELETE FROM t",
		"SET STATEMENT max_statement_time=1 FOR SET STATEMENT tx_read_only=0 FOR DELETE FROM t",
		"ANALYZE DELETE FROM t", "ANALYZE FORMAT=JSON UPDATE t SET a = 1", "ANALYZE ANALYZE DELETE FROM t",
		"SELECT NEXTVAL(s)", "SELECT NEXT VALUE FOR s", "SELECT s.NEXTVAL", "EXPLAIN SELECT NEXTVAL(s)", "SHOW TABLES WHERE NEXTVAL(s) > 0",
		"SELECT * FROM t WHERE a = NEXT /* c */ VALUE /* c */ FOR s", "SELECT SETVAL(s, 1000000)",
		"CREATE SEQUENCE s", "DROP SEQUENCE s", "ALTER SEQUENCE s RESTART 1",
		"INSERT INTO t VALUES (1) RETURNING *", "DELETE FROM t RETURNING *", "DELETE HISTORY FROM t",
		"SET @@session.tx_read_only = 0; DELETE FROM t", "SET SESSION TRANSACTION READ WRITE; DELETE FROM t",
		"START TRANSACTION READ WRITE; DELETE FROM t", "SET sql_mode = ORACLE; BEGIN DELETE FROM t END",
		"SELECT LOAD_FILE('/etc/passwd')", "SELECT * INTO OUTFILE '/tmp/x' FROM t", "LOAD DATA LOCAL INFILE 'x' INTO TABLE t",
		"INSTALL SONAME 'x'", "CREATE FUNCTION f RETURNS INT SONAME 'x.so'", "KILL QUERY 1", "BACKUP STAGE START",
		"EXECUTE IMMEDIATE 'DELETE FROM t'", "PREPARE s FROM 'DELETE FROM t'; EXECUTE s", "CALL p()", "SELECT GET_LOCK('a', 1)",
		"SELECT * FROM t FOR UPDATE", "S\u200bELECT 1", "SELECT 1;\u2028DROP TABLE t",
	}
	for _, sql := range hidden {
		d, err := guard.Check(ui, domain.ModeReadOnly, ma, sql)
		if err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
		if d.Verdict != guard.Block || d.BlockCode != errs.ReadonlyBlocked {
			t.Errorf("read-only: %q: %s %s", sql, d.Verdict, d.BlockCode)
		}
		if a, err := guard.Check(ui, domain.ModeAsk, ma, sql); err != nil || a.Verdict != guard.NeedsApproval {
			t.Errorf("ask: %q: %v %v", sql, a.Verdict, err)
		}
	}
}

// The same text is read differently by MySQL and MariaDB: /*M! is a comment to MySQL.
func TestMariaDBAndMySQLDisagreeOnPurpose(t *testing.T) {
	for sql, want := range map[string]guard.Kind{
		"SELECT NEXT VALUE FOR s":        guard.KindWrite, // MySQL has no sequences: a syntax error there
		"SET STATEMENT a=1 FOR SELECT 1": guard.KindAdmin, // MySQL cannot do this at all
	} {
		my, _ := guard.Check(ui, domain.ModeFull, domain.DialectMySQL, sql)
		ma, _ := guard.Check(ui, domain.ModeFull, domain.DialectMariaDB, sql)
		if got := ma.Statements[0].Kind; got != want {
			t.Errorf("mariadb %q: %s, want %s", sql, got, want)
		}
		if my.Statements[0].Kind < ma.Statements[0].Kind && want == guard.KindAdmin {
			t.Errorf("mysql %q is judged milder than mariadb: %s", sql, my.Statements[0].Kind)
		}
	}
}

func FuzzCheckMariaDB(f *testing.F) {
	for _, s := range []string{
		"SELECT 1", "SELECT 1; DROP TABLE t", `SELECT 'a\'; DROP TABLE t`, "SELECT 1 # x\n; DELETE FROM t", "SELECT /*M! 1 */",
		"SET STATEMENT a=1 FOR DELETE FROM t", "ANALYZE DELETE FROM t", "SELECT NEXT VALUE FOR s", "SELECT NEXTVAL(s)",
		"DELETE FROM t RETURNING *", "SELECT `a``b`", "-- x\nSELECT 1", "SELECT 1--1", "\xff\xfe", "HANDLER t READ FIRST",
		"SET STATEMENT max_statement_time=5 FOR SET STATEMENT x=1 FOR SELECT 1", "ANALYZE FORMAT=JSON SELECT 1",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, mode := range []domain.AccessMode{domain.ModeReadOnly, domain.ModeAsk, domain.ModeFull} {
			if _, err := guard.Check(ui, mode, ma, sql); err != nil && errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("unexpected error %v", err)
			}
		}
		d, err := guard.Check(ui, domain.ModeReadOnly, ma, sql)
		if err != nil {
			return
		}
		for _, st := range d.Statements {
			if st.SQL == "" {
				t.Fatalf("empty statement from %q", sql)
			}
			again, err := guard.Check(ui, domain.ModeReadOnly, ma, st.SQL)
			if err != nil || len(again.Statements) != 1 || again.Statements[0].Kind != st.Kind || again.Statements[0].SQL != st.SQL {
				t.Fatalf("statement %q (from %q) does not re-check as itself: %+v %v", st.SQL, sql, again.Statements, err)
			}
			if d.Verdict == guard.Allow && st.Kind != guard.KindRead {
				t.Fatalf("read-only allowed a %s statement %q in %q", st.Kind, st.SQL, sql)
			}
		}
	})
}
