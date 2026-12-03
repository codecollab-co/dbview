package guard_test

import (
	"reflect"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

const lite = domain.DialectSQLite

func liteKind(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, lite, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements %+v, want 1", sql, len(d.Statements), d.Statements)
	}
	return d.Statements[0].Kind
}

func TestSQLiteClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// reads
		{R, "SELECT 1"}, {R, "select * from [my table] where a = 1"}, {R, "(SELECT 1) UNION (SELECT 2)"}, {R, "VALUES (1), (2)"},
		{R, "WITH x AS (SELECT 1) SELECT * FROM x"}, {R, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 5) SELECT * FROM c"},
		{R, "EXPLAIN SELECT 1"}, {R, "EXPLAIN QUERY PLAN SELECT 1"}, {R, "EXPLAIN DELETE FROM t"}, {R, "EXPLAIN QUERY PLAN INSERT INTO t VALUES (1)"},
		{R, "SELECT * FROM pragma_table_info('t')"}, {R, "SELECT sqlite_version()"}, {R, "SELECT replace('a', 'b', 'c')"},
		{R, "SELECT json_insert('{}', '$.a', 1)"}, {R, "SELECT * FROM sqlite_master"}, {R, "SELECT last_insert_rowid(), changes()"},
		{R, "BEGIN"}, {R, "BEGIN DEFERRED"}, {R, "BEGIN TRANSACTION"}, {R, "COMMIT"}, {R, "END"}, {R, "ROLLBACK"},
		{R, "SAVEPOINT a"}, {R, "RELEASE a"}, {R, "ROLLBACK TO a"},
		{R, "PRAGMA table_info(t)"}, {R, "PRAGMA main.table_info('t')"}, {R, "PRAGMA table_xinfo(t)"}, {R, "PRAGMA index_list(t)"},
		{R, "PRAGMA index_info(i)"}, {R, "PRAGMA foreign_key_list(t)"}, {R, "PRAGMA database_list"}, {R, "PRAGMA table_list"},
		{R, "PRAGMA page_size"}, {R, "PRAGMA user_version"}, {R, "PRAGMA foreign_keys"}, {R, "PRAGMA journal_mode"}, {R, "PRAGMA query_only"},
		{R, "PRAGMA table_info(t);"}, {R, "PRAGMA integrity_check"}, {R, "PRAGMA integrity_check(10)"}, {R, "PRAGMA quick_check"}, {R, "PRAGMA compile_options"},

		// comments, strings and identifiers hide nothing
		{R, "SELECT 'x; DROP TABLE t'"}, {R, "SELECT 'it''s; DELETE FROM t'"}, {R, "SELECT 1 -- ; DROP TABLE t"}, {R, "SELECT 1 --;DROP TABLE t"},
		{R, "SELECT /* DROP TABLE t */ 1"}, {R, `SELECT "drop", "delete" FROM "insert"`}, {R, "SELECT [drop], `delete` FROM [insert into]"},
		{R, `SELECT 'a\'`}, {R, "SELECT x'4142', ?1, :name, @n, $v"}, {R, "SELECT [a;b] FROM t"}, {R, "SELECT 1 /* a /* b */"},

		// writes
		{W, "INSERT INTO t VALUES (1)"}, {W, "INSERT OR REPLACE INTO t VALUES (1)"}, {W, "REPLACE INTO t VALUES (1)"}, {W, "UPDATE t SET a = 1"},
		{W, "DELETE FROM t"}, {W, "DELETE FROM t RETURNING *"}, {W, "WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x"},
		{W, "WITH x AS (SELECT 1) DELETE FROM t"}, {W, "WITH x AS (SELECT 1) UPDATE t SET a = 1"},
		{W, "BEGIN IMMEDIATE"}, {W, "BEGIN EXCLUSIVE TRANSACTION"},

		// structure
		{D, "CREATE TABLE t (a int)"}, {D, "CREATE INDEX i ON t (a)"}, {D, "CREATE VIEW v AS SELECT 1"}, {D, "CREATE VIRTUAL TABLE t USING fts5(a)"},
		{D, "DROP TABLE t"}, {D, "ALTER TABLE t ADD COLUMN b int"},

		// reaching outside the data, or changing how the database behaves
		{A, "ATTACH DATABASE '/etc/x.db' AS x"}, {A, "DETACH DATABASE x"}, {A, "VACUUM"}, {A, "VACUUM INTO '/tmp/x.db'"}, {A, "REINDEX"}, {A, "ANALYZE"},
		{A, "PRAGMA query_only = 0"}, {A, "PRAGMA main.query_only = OFF"}, {A, "PRAGMA query_only(0)"}, {A, "PRAGMA writable_schema = 1"},
		{A, "PRAGMA user_version = 5"}, {A, "PRAGMA user_version(5)"}, {A, "PRAGMA foreign_keys(0)"}, {A, "PRAGMA journal_mode = WAL"},
		{A, "PRAGMA wal_checkpoint"}, {A, "PRAGMA wal_checkpoint(TRUNCATE)"}, {A, "PRAGMA optimize"}, {A, "PRAGMA shrink_memory"},
		{A, "PRAGMA"}, {A, "PRAGMA 1"}, {A, "PRAGMA table_info"}, {A, "PRAGMA table_info(t) = 1"},
		{A, "SELECT load_extension('x')"}, {A, "SELECT readfile('/etc/passwd')"}, {A, "SELECT writefile('/tmp/x', 'y')"}, {A, `SELECT "load_extension"('x')`},
		{A, "WITH x AS (SELECT readfile('/x')) SELECT * FROM x"},

		// unknown
		{U, "SELEC 1"}, {U, "garbage"}, {U, "1"}, {U, "'x'"}, {U, "("}, {U, "EXPLAIN"}, {U, "SELECT 'open"}, {U, `SELECT "open`},
		{U, "SELECT [open"}, {U, "SELECT 1 /* open"}, {U, "ѕelect 1"}, {U, "CALL p()"}, {U, "SET x = 1"}, {U, "SHOW TABLES"}, {U, "USE db"},
		{U, "DESCRIBE t"}, {U, "TABLE t"}, {U, "GRANT ALL"}, {U, "TRUNCATE t"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := liteKind(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d SQLite classification cases", len(cases))
}

func TestSQLiteSplit(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"two", "SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash needs no space", "SELECT 1 --;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"hash is not a comment", "SELECT 1 # ; SELECT 2", []string{"SELECT 1 #", "SELECT 2"}},
		{"backslash is not an escape", `SELECT 'a\'; SELECT 2`, []string{`SELECT 'a\'`, "SELECT 2"}},
		{"doubled quote", "SELECT 'a'';b'; SELECT 2", []string{"SELECT 'a'';b'", "SELECT 2"}},
		{"bracket identifier", "SELECT [a;b]; SELECT 2", []string{"SELECT [a;b]", "SELECT 2"}},
		{"backtick identifier", "SELECT `a;b`; SELECT 2", []string{"SELECT `a;b`", "SELECT 2"}},
		{"double quote identifier", `SELECT "a;b"; SELECT 2`, []string{`SELECT "a;b"`, "SELECT 2"}},
		{"comments do not nest", "SELECT /* a /* b */ 1; SELECT 2", []string{"SELECT /* a /* b */ 1", "SELECT 2"}},
		{"dollar signs are plain", "SELECT $$; SELECT 2", []string{"SELECT $$", "SELECT 2"}},
		{"trigger body splits at its inner semicolon (known limit)", "CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT 1; END", []string{"CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT 1", "END"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeFull, lite, tc.sql)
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

// A backslash escapes a quote in MySQL but not in SQLite, so the same text hides a DROP in one and shows it in the other.
func TestSQLiteDoesNotUseMySQLEscapes(t *testing.T) {
	sql := `SELECT 'a\'; DROP TABLE t; -- '`
	l, _ := guard.Check(ui, domain.ModeFull, lite, sql)
	m, _ := guard.Check(ui, domain.ModeFull, my, sql)
	if len(l.Statements) != 2 || l.Statements[1].Kind != guard.KindDDL {
		t.Fatalf("sqlite must see the DROP: %+v", l.Statements)
	}
	if len(m.Statements) != 1 {
		t.Fatalf("mysql sees one statement: %+v", m.Statements)
	}
}

func TestSQLiteReadOnlyBlocksHiddenWrites(t *testing.T) {
	hidden := []string{
		"SELECT 1; DELETE FROM t", "SELECT 1 /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t", "SELECT 1;PRAGMA query_only = 0; DELETE FROM t",
		"ATTACH DATABASE 'x' AS x", "VACUUM INTO '/tmp/x'", "PRAGMA writable_schema = 1", "SELECT load_extension('x')",
		"BEGIN IMMEDIATE; DELETE FROM t", "WITH x AS (SELECT 1) DELETE FROM t", "S\u200bELECT 1", "SELECT 1;\u2028DROP TABLE t",
		"SELECT [a]; DROP TABLE t", "SELECT 'a\\'; DROP TABLE t",
	}
	for _, sql := range hidden {
		d, err := guard.Check(ui, domain.ModeReadOnly, lite, sql)
		if err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
		if d.Verdict != guard.Block || d.BlockCode != errs.ReadonlyBlocked {
			t.Errorf("%q: %s %s", sql, d.Verdict, d.BlockCode)
		}
	}
}

func FuzzCheckSQLite(f *testing.F) {
	for _, s := range []string{
		"SELECT 1", "SELECT 1; DROP TABLE t", `SELECT 'a\'; DROP TABLE t`, "SELECT [a]; DELETE FROM t", "PRAGMA table_info(t)",
		"PRAGMA query_only = 0", "SELECT 1 --x\n; DELETE FROM t", "SELECT `a``b`", "ATTACH 'x' AS y", "\xff\xfe", "SELECT [a", "BEGIN IMMEDIATE",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, mode := range []domain.AccessMode{domain.ModeReadOnly, domain.ModeAsk, domain.ModeFull} {
			if _, err := guard.Check(ui, mode, lite, sql); err != nil && errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("unexpected error %v", err)
			}
		}
		d, err := guard.Check(ui, domain.ModeReadOnly, lite, sql)
		if err != nil {
			return
		}
		for _, st := range d.Statements {
			if st.SQL == "" {
				t.Fatalf("empty statement from %q", sql)
			}
			again, err := guard.Check(ui, domain.ModeReadOnly, lite, st.SQL)
			if err != nil || len(again.Statements) != 1 || again.Statements[0].Kind != st.Kind || again.Statements[0].SQL != st.SQL {
				t.Fatalf("statement %q (from %q) does not re-check as itself: %+v %v", st.SQL, sql, again.Statements, err)
			}
			if d.Verdict == guard.Allow && st.Kind != guard.KindRead {
				t.Fatalf("read-only allowed a %s statement %q in %q", st.Kind, st.SQL, sql)
			}
		}
	})
}
