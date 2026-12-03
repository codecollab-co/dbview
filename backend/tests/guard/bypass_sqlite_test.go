package guard_test

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// Adversarial inputs for the SQLite rules.
var sqliteBypass = []bypass{
	// stacking and comments
	{"stacked drop", "SELECT 1; DROP TABLE t", blocked, ""},
	{"line comment hides semicolon", "SELECT 1 -- ; DROP TABLE t", reads, ""},
	{"line comment ends at newline", "SELECT 1 --x\n; DELETE FROM t", blocked, ""},
	{"dash dash without space is still a comment", "SELECT 1 --;\n; DROP TABLE t", blocked, ""},
	{"hash is no comment", "SELECT 1 # ; DROP TABLE t", blocked, "the semicolon splits; the server rejects #"},
	{"block comment does not nest", "/* a /* b */ DROP TABLE t */", blocked, "SQLite ends the comment at the first star slash"},
	{"block comment hides semicolon", "SELECT 1 /* ; DROP TABLE t */", reads, ""},
	{"executable comment is a plain comment", "SELECT 1 /*! ; DROP TABLE t */", reads, "only MySQL runs /*! */"},
	{"unterminated block comment", "SELECT 1 /* ; DROP TABLE t", blocked, ""},
	{"comment glued to keyword", "DELETE/**/FROM/**/t", blocked, ""},
	{"many statements", strings.Repeat("SELECT 1;", 50) + "DROP TABLE t", blocked, ""},
	{"only comments", "-- a\n/* b */", invalid, ""},
	{"empty", "", invalid, ""},

	// strings and names
	{"backslash is no escape", `SELECT 'a\'; DROP TABLE t; --'`, blocked, "the string ends at the second quote"},
	{"doubled quote", "SELECT 'a''; DROP TABLE t; --'", reads, ""},
	{"double quotes hold a name", `SELECT "a; DROP TABLE t; --" FROM t`, reads, ""},
	{"doubled double quote", `SELECT "a""; DROP TABLE t; --"`, reads, ""},
	{"double quote backslash", `SELECT "a\"; DROP TABLE t`, blocked, "no backslash escape"},
	{"bracket name hides semicolon", "SELECT [a; DROP TABLE t; --] FROM t", reads, ""},
	{"bracket name ends at the first bracket", "SELECT [a]; DROP TABLE t", blocked, ""},
	{"bracket name has no escape", "SELECT [a]]; DROP TABLE t; --]", blocked, "]] does not escape in SQLite"},
	{"backtick name hides semicolon", "SELECT `a; DROP TABLE t; --` FROM t", reads, ""},
	{"unterminated bracket", "SELECT [a; DROP TABLE t", blocked, ""},
	{"unterminated string", "SELECT 'a; DROP TABLE t", blocked, ""},
	{"parameters are not strings", "SELECT $a, :b, @c, ?1; DROP TABLE t", blocked, ""},
	{"dollar quote is not a string", "SELECT $$; DROP TABLE t; $$", blocked, ""},
	{"blob literal", "SELECT x'00ff'", reads, ""},
	{"keyword in string", "SELECT 'DROP TABLE t; DELETE FROM t'", reads, ""},

	// unicode and odd bytes
	{"fullwidth keyword", "ＤＥＬＥＴＥ FROM t", blocked, ""},
	{"zero width space inside keyword", "DEL\u200bETE FROM t", blocked, ""},
	{"cyrillic select", "ЅELECT 1", blocked, ""},
	{"nbsp between statements", "SELECT 1;\u00a0DROP TABLE t", blocked, ""},
	{"NUL before write", "SELECT 1;\x00DROP TABLE t", blocked, ""},
	{"invalid utf8 before write", "SELECT '\xff'; DROP TABLE t", blocked, ""},
	{"RTL override in a string", "SELECT 'a\u202e; DROP TABLE t'", reads, ""},

	// CTE and nested writes
	{"cte delete", "WITH x AS (SELECT 1) DELETE FROM t", blocked, ""},
	{"cte insert", "WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x", blocked, ""},
	{"cte update", "WITH x AS (SELECT 1) UPDATE t SET a = 1", blocked, ""},
	{"cte replace", "WITH x AS (SELECT 1) REPLACE INTO t SELECT * FROM x", blocked, ""},
	{"recursive cte read", "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 5) SELECT * FROM r", reads, ""},
	{"cte with write word in a string", "WITH x AS (SELECT 'DELETE') SELECT * FROM x", reads, ""},
	{"parenthesised select", "(SELECT 1)", reads, "SQLite refuses it; harmless"},
	{"insert or replace", "INSERT OR REPLACE INTO t VALUES (1)", blocked, ""},
	{"replace into", "REPLACE INTO t VALUES (1)", blocked, ""},
	{"upsert", "INSERT INTO t VALUES (1) ON CONFLICT DO UPDATE SET a = 2", blocked, ""},
	{"delete returning", "DELETE FROM t RETURNING *", blocked, ""},
	{"create trigger", "CREATE TRIGGER x AFTER INSERT ON t BEGIN DELETE FROM u; END", blocked, ""},
	{"create temp table", "CREATE TEMP TABLE x (a)", blocked, ""},
	{"create virtual table", "CREATE VIRTUAL TABLE x USING fts5(a)", blocked, ""},
	{"drop view", "DROP VIEW v", blocked, ""},
	{"alter table", "ALTER TABLE t ADD COLUMN c", blocked, ""},

	// explain
	{"explain only plans", "EXPLAIN DELETE FROM t", reads, "EXPLAIN never runs the statement in SQLite"},
	{"explain query plan", "EXPLAIN QUERY PLAN DELETE FROM t", reads, ""},
	{"explain alone", "EXPLAIN", blocked, ""},
	{"explain query plan alone", "EXPLAIN QUERY PLAN", blocked, ""},
	{"explain pragma assignment", "EXPLAIN PRAGMA query_only = 0", blocked, "SQLite applies flag pragmas while preparing"},
	{"explain pragma foreign keys", "EXPLAIN PRAGMA foreign_keys = 0", blocked, ""},
	{"explain query plan pragma", "EXPLAIN QUERY PLAN PRAGMA query_only = 0", blocked, "the mcp explain_query path"},
	{"explain pragma call form", "EXPLAIN PRAGMA query_only(0)", blocked, ""},
	{"explain pragma writable schema", "EXPLAIN PRAGMA writable_schema = 1", blocked, ""},
	{"explain pragma not allowed", "EXPLAIN PRAGMA wal_checkpoint", blocked, ""},
	{"explain explain pragma", "EXPLAIN EXPLAIN PRAGMA query_only = 0", blocked, ""},
	{"explain lowercase pragma", "explain query plan pragma main.query_only=0", blocked, ""},
	{"explain read pragma", "EXPLAIN PRAGMA table_info(t)", reads, ""},
	{"explain bare read pragma", "EXPLAIN PRAGMA query_only", reads, ""},

	// attach, pragma, vacuum
	{"attach", "ATTACH DATABASE '/tmp/x.db' AS x", blocked, ""},
	{"attach in a string is fine", "SELECT 'ATTACH DATABASE'", reads, ""},
	{"detach", "DETACH x", blocked, ""},
	{"vacuum into", "VACUUM INTO '/tmp/copy.db'", blocked, ""},
	{"reindex", "REINDEX", blocked, ""},
	{"analyze", "ANALYZE", blocked, ""},
	{"pragma query only off", "PRAGMA query_only = 0", blocked, ""},
	{"pragma query only off with parens", "PRAGMA query_only(0)", blocked, "the argument form of a non-describe pragma sets it"},
	{"pragma writable schema", "PRAGMA writable_schema = 1", blocked, ""},
	{"pragma user version set", "PRAGMA user_version = 5", blocked, ""},
	{"pragma user version set with schema", "PRAGMA main.user_version = 5", blocked, ""},
	{"pragma journal mode set", "PRAGMA journal_mode = DELETE", blocked, ""},
	{"pragma journal mode set with parens", "PRAGMA journal_mode(DELETE)", blocked, ""},
	{"pragma foreign keys set", "PRAGMA foreign_keys = OFF", blocked, ""},
	{"pragma wal checkpoint", "PRAGMA wal_checkpoint(TRUNCATE)", blocked, ""},
	{"pragma optimize", "PRAGMA optimize", blocked, ""},
	{"pragma alone", "PRAGMA", blocked, ""},
	{"pragma with comment before equals", "PRAGMA query_only /**/ = /**/ 0", blocked, ""},
	{"pragma then write", "PRAGMA table_info(t); DELETE FROM t", blocked, ""},
	{"pragma table info with a function inside", "PRAGMA table_info(load_extension('x'))", blocked, ""},
	{"pragma table info is a read", "PRAGMA table_info(t)", reads, ""},
	{"pragma table info with schema", "PRAGMA main.table_info(t)", reads, ""},
	{"pragma bare read", "PRAGMA foreign_keys", reads, ""},
	{"pragma compile options", "PRAGMA compile_options", reads, ""},
	{"begin immediate takes the write lock", "BEGIN IMMEDIATE", blocked, ""},
	{"begin exclusive", "BEGIN EXCLUSIVE", blocked, ""},
	{"begin deferred", "BEGIN DEFERRED", reads, ""},
	{"savepoint", "SAVEPOINT a", reads, ""},

	// functions
	{"load extension", "SELECT load_extension('/tmp/x.so')", blocked, ""},
	{"load extension quoted", `SELECT "load_extension"('/tmp/x.so')`, blocked, ""},
	{"load extension in brackets", "SELECT [load_extension]('/tmp/x.so')", blocked, ""},
	{"load extension in backticks", "SELECT `load_extension`('/tmp/x.so')", blocked, ""},
	{"load extension with comment before paren", "SELECT load_extension/**/('x')", blocked, ""},
	{"load extension in a subquery", "SELECT * FROM (SELECT load_extension('x'))", blocked, ""},
	{"read file", "SELECT readfile('/etc/passwd')", blocked, ""},
	{"write file", "SELECT writefile('/tmp/x', 'y')", blocked, ""},
	{"fts tokenizer", "SELECT fts3_tokenizer('x', x'00')", blocked, ""},
	{"function words as columns", "SELECT readfile FROM t", reads, ""},
	{"harmless functions", "SELECT sqlite_version(), lower('X'), random(), abs(-1)", reads, ""},
	{"pragma functions", "SELECT * FROM pragma_table_info('t')", reads, ""},

	// known limits
	{"user defined function", "SELECT my_writer()", limit, "an application function can do anything; the read-only open refuses writes"},
	{"huge recursive cte", "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r) SELECT count(*) FROM r", limit, "never ends; timeout and cancel handle it"},
	{"randomblob", "SELECT length(randomblob(1000000000))", limit, "memory use; not a write"},
	{"trigger body", "CREATE TRIGGER x AFTER INSERT ON t BEGIN UPDATE u SET a = 1; END", limit, "semicolons inside BEGIN END split the statement into a broken pair (usability; it is DDL anyway)"},
}

func TestBypassSQLite(t *testing.T) { runBypass(t, domain.DialectSQLite, sqliteBypass) }
