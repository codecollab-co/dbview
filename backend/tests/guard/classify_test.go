package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
)

var ui = guard.Caller{Type: guard.CallerUI}

// kindOf classifies a single statement, failing the test if it is not one statement.
func kindOf(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements, want 1", sql, len(d.Statements))
	}
	return d.Statements[0].Kind
}

func TestClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// plain reads
		{R, "SELECT 1"}, {R, "select 1"}, {R, "  \n\tSELECT\n1  ;  "}, {R, "SELECT * FROM t WHERE a = 1"},
		{R, "VALUES (1), (2)"}, {R, "TABLE users"}, {R, "(SELECT 1) UNION (SELECT 2)"}, {R, "((SELECT 1))"},
		{R, "SHOW server_version"}, {R, "SHOW ALL"}, {R, "SELECT count(*) FROM pg_stat_activity"},
		{R, "SELECT current_setting('server_version')"}, {R, "SELECT substring('abc' FROM 1 FOR 2)"},
		{R, "SELECT é FROM café"}, {R, "WITH x AS (SELECT 1) SELECT * FROM x"},
		{R, "WITH RECURSIVE r AS (SELECT 1 UNION ALL SELECT n+1 FROM r WHERE n < 5) SELECT * FROM r"},
		{R, "EXPLAIN SELECT 1"}, {R, "EXPLAIN DELETE FROM t"}, {R, "EXPLAIN (FORMAT JSON) DELETE FROM t"},
		{R, "EXPLAIN VERBOSE DELETE FROM t"}, {R, "EXPLAIN ANALYZE SELECT 1"}, {R, "EXPLAIN (ANALYZE, BUFFERS) SELECT 1"},
		{R, "BEGIN"}, {R, "COMMIT"}, {R, "ROLLBACK"}, {R, "END"}, {R, "ABORT"}, {R, "SAVEPOINT a"}, {R, "RELEASE a"},
		{R, "START TRANSACTION ISOLATION LEVEL SERIALIZABLE"}, {R, "BEGIN READ ONLY"},
		{R, "SET search_path TO public"}, {R, "SET LOCAL search_path = a, b"}, {R, "SET SESSION timezone = 'UTC'"},
		{R, "SET TIME ZONE 'UTC'"}, {R, "SET datestyle = ISO"}, {R, "RESET search_path"},

		// keywords hidden in strings, identifiers and comments are not keywords
		{R, "SELECT 'x; DROP TABLE t'"}, {R, "SELECT 'it''s; DELETE FROM t'"}, {R, "SELECT 1 -- ; DROP TABLE t"},
		{R, "SELECT /* DROP TABLE t */ 1"}, {R, "SELECT /* a /* nested */ DROP TABLE t */ 1"},
		{R, `SELECT "drop", "delete" FROM "insert"`}, {R, `SELECT 1 AS "into"`}, {R, `SELECT 1 AS "for" `},
		{R, "SELECT $$ DROP TABLE x; DELETE FROM y $$"}, {R, "SELECT $tag$ ; DELETE FROM t $tag$"},
		{R, `SELECT E'it\'s; DROP TABLE t'`}, {R, `SELECT E'\\'`}, {R, "/* leading */ SELECT 1"}, {R, "-- leading\nSELECT 1"},
		{R, "SELECT $1, $2"}, {R, "SELECT a$b$c FROM t"}, {R, "SELECT U&'d\\0061t\\+000061'"},

		// writes
		{W, "INSERT INTO t VALUES (1)"}, {W, "insert into t values (1)"}, {W, "UPDATE t SET a = 1"}, {W, "DELETE FROM t"},
		{W, "MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE"},
		{W, "WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d"},
		{W, "WITH i AS (INSERT INTO t VALUES (1) RETURNING *) SELECT 1"},
		{W, "WITH u AS (UPDATE t SET a = 1 RETURNING *) SELECT 1"},
		{W, "SELECT * INTO t2 FROM t"}, {W, "SELECT * FROM t FOR UPDATE"}, {W, "SELECT * FROM t FOR NO KEY UPDATE"},
		{W, "SELECT * FROM t FOR SHARE"}, {W, "SELECT * FROM t FOR KEY SHARE"},
		{W, "SELECT nextval('s')"}, {W, "SELECT setval('s', 1)"}, {W, "SELECT pg_catalog.nextval('s')"}, {W, `SELECT "nextval"('s')`},
		{W, "CALL proc()"}, {W, "DO $$ BEGIN END $$"}, {W, "LOCK TABLE t"}, {W, "REFRESH MATERIALIZED VIEW m"},
		{W, "EXPLAIN ANALYZE DELETE FROM t"}, {W, "EXPLAIN ANALYSE DELETE FROM t"}, {W, "EXPLAIN (ANALYZE) INSERT INTO t VALUES (1)"},
		{W, "EXPLAIN (ANALYZE true, FORMAT json) UPDATE t SET a = 1"}, {W, "EXPLAIN ANALYZE VERBOSE DELETE FROM t"},
		{W, "EXPLAIN (ANALYZE false) DELETE FROM t"}, // conservative: any mention of ANALYZE counts

		// structure changes
		{D, "CREATE TABLE t (a int)"}, {D, "create table t (a int)"}, {D, "DROP TABLE t"}, {D, "ALTER TABLE t ADD COLUMN b int"},
		{D, "TRUNCATE t"}, {D, "COMMENT ON TABLE t IS 'x'"}, {D, "CREATE INDEX i ON t (a)"},
		{D, "CREATE OR REPLACE VIEW v AS SELECT 1"}, {D, "DROP SCHEMA x CASCADE"}, {D, "CREATE TABLE t2 AS SELECT 1"},
		{D, "CREATE SEQUENCE s"}, {D, "CREATE FUNCTION f() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql"},
		{D, "IMPORT FOREIGN SCHEMA s FROM SERVER x INTO y"},

		// accounts, server and session control
		{A, "GRANT SELECT ON t TO u"}, {A, "REVOKE ALL ON t FROM u"}, {A, "VACUUM"}, {A, "VACUUM FULL t"}, {A, "ANALYZE t"},
		{A, "CLUSTER t"}, {A, "REINDEX TABLE t"}, {A, "CHECKPOINT"}, {A, "LOAD 'x'"}, {A, "DISCARD ALL"},
		{A, "COPY t FROM STDIN"}, {A, "COPY (SELECT 1) TO STDOUT"}, {A, "COPY t TO PROGRAM 'cat'"},
		{A, "CREATE ROLE r"}, {A, "CREATE USER u"}, {A, "ALTER ROLE r SUPERUSER"}, {A, "DROP USER u"}, {A, "CREATE GROUP g"},
		{A, "CREATE EXTENSION dblink"}, {A, "DROP EXTENSION x"}, {A, "ALTER SYSTEM SET work_mem = 1"},
		{A, "CREATE DATABASE d"}, {A, "DROP DATABASE d"}, {A, "ALTER DATABASE d SET x = 1"},
		{A, "ALTER DEFAULT PRIVILEGES GRANT SELECT ON TABLES TO u"}, {A, "CREATE OR REPLACE LANGUAGE x"},
		{A, "CREATE SERVER s FOREIGN DATA WRAPPER w"}, {A, "CREATE FOREIGN DATA WRAPPER w"},
		{A, "SET default_transaction_read_only = off"}, {A, "SET SESSION default_transaction_read_only TO off"},
		{A, "SET ROLE r"}, {A, "SET SESSION AUTHORIZATION u"}, {A, "SET TRANSACTION READ WRITE"},
		{A, "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE"}, {A, "BEGIN READ WRITE"},
		{A, "START TRANSACTION READ WRITE"}, {A, "BEGIN ISOLATION LEVEL SERIALIZABLE, READ WRITE"},
		{A, "RESET ALL"}, {A, "RESET ROLE"}, {A, "RESET default_transaction_read_only"}, {A, "SET"}, {A, "SET statement_timeout = 0"},
		{A, "SELECT set_config('default_transaction_read_only', 'off', false)"},
		{A, "SELECT pg_catalog.set_config('x', 'y', true)"}, {A, "SELECT pg_terminate_backend(1)"},
		{A, "SELECT pg_cancel_backend(1)"}, {A, `SELECT "pg_terminate_backend"(1)`}, {A, "SELECT PG_CANCEL_BACKEND(1)"},
		{A, "SELECT pg_read_file('/etc/passwd')"}, {A, "SELECT pg_read_binary_file('/x')"}, {A, "SELECT pg_ls_dir('.')"},
		{A, "SELECT pg_stat_file('x')"}, {A, "SELECT lo_import('/x')"}, {A, "SELECT lo_export(1, '/x')"},
		{A, "SELECT * FROM dblink('x', 'y') AS t(a int)"}, {A, "SELECT dblink_exec('x', 'y')"},
		{A, "SELECT pg_reload_conf()"}, {A, "SELECT pg_rotate_logfile()"}, {A, "SELECT pg_create_restore_point('x')"},
		{A, "WITH x AS (SELECT pg_terminate_backend(1)) SELECT * FROM x"},
		{A, "EXPLAIN ANALYZE SELECT pg_terminate_backend(1)"},

		// unknown: not recognised, so treated as a write
		{U, "EXECUTE p"}, {U, "PREPARE p AS SELECT 1"}, {U, "DECLARE c CURSOR FOR SELECT 1"}, {U, "FETCH 10 FROM c"},
		{U, "LISTEN ch"}, {U, "NOTIFY ch"}, {U, "UNLISTEN *"}, {U, "COMMIT PREPARED 'x'"}, {U, "PREPARE TRANSACTION 'x'"},
		{U, "USE db"}, {U, "SELEC 1"}, {U, "garbage"}, {U, "1"}, {U, "'string'"}, {U, "("}, {U, ")"}, {U, "*"},
		{U, "EXPLAIN ANALYZE"}, {U, "EXPLAIN (ANALYZE"}, {U, "EXPLAIN (ANALYZE) "},
		{U, "ѕelect 1"}, // Cyrillic ѕ: looks like a letter s but is not one
		{U, "SELECT 'unterminated"}, {U, "SELECT 1 /* open comment"}, {U, "SELECT $$ open"}, {U, `SELECT "open`},
		{U, "SELECT $tag$ open $other$"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := kindOf(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d classification cases", len(cases))
}

// A backslash does not escape a quote in an ordinary string. With the server
// setting standard_conforming_strings off it would, and then the statement
// below is one SELECT; the guard instead sees a DROP and blocks it. That is the
// safe direction, and this test pins it.
func TestBackslashQuoteIsReadConservatively(t *testing.T) {
	d, err := guard.Check(ui, domain.ModeReadOnly, domain.DialectPostgres, `SELECT 'a\' ; DROP TABLE x; --'`)
	if err != nil {
		t.Fatal(err)
	}
	if d.Verdict != guard.Block {
		t.Fatalf("must block, got %v", d.Verdict)
	}
}
