package guard_test

import (
	"reflect"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
)

const tsql = domain.DialectMSSQL

func tsqlKind(t *testing.T, sql string) guard.Kind {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, tsql, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	if len(d.Statements) != 1 {
		t.Fatalf("Check(%q): %d statements %+v, want 1", sql, len(d.Statements), d.Statements)
	}
	return d.Statements[0].Kind
}

func TestTSQLClassification(t *testing.T) {
	R, W, D, A, U := guard.KindRead, guard.KindWrite, guard.KindDDL, guard.KindAdmin, guard.KindUnknown
	cases := []struct {
		kind guard.Kind
		sql  string
	}{
		// reads
		{R, "SELECT 1"}, {R, "select top 10 * from [my table] where a = 1"}, {R, "(SELECT 1) UNION (SELECT 2)"},
		{R, "WITH x AS (SELECT 1 a) SELECT * FROM x"}, {R, "SELECT * FROM t WITH (NOLOCK)"}, {R, "SELECT * FROM t FOR JSON AUTO"},
		{R, "SELECT @@VERSION"}, {R, "SELECT SERVERPROPERTY('ProductVersion')"}, {R, "SELECT * FROM sys.tables"}, {R, "SELECT 1 OPTION (RECOMPILE)"},
		{R, "SELECT * FROM t OPTION (USE HINT('DISABLE_OPTIMIZER_ROWGOAL'))"},
		{R, "DECLARE @x INT = 1"}, {R, "PRINT 'hi'"}, {R, "RAISERROR('x', 10, 1)"}, {R, "WAITFOR DELAY '00:00:05'"}, {R, "WAITFOR TIME '10:00'"},
		{R, "BEGIN TRAN"}, {R, "BEGIN TRANSACTION t1"}, {R, "COMMIT"}, {R, "COMMIT TRAN"}, {R, "ROLLBACK"}, {R, "ROLLBACK TRANSACTION t1"}, {R, "SAVE TRAN s1"},
		{R, "SET NOCOUNT ON"}, {R, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED"}, {R, "SET ROWCOUNT 10"}, {R, "SET STATISTICS IO ON"}, {R, "SET @x = 1"},
		{R, "EXEC sp_help 't'"}, {R, "EXECUTE sp_columns 't'"}, {R, "EXEC SP_HELPTEXT 'proc'"},

		// strings, comments and quoted names hide nothing
		{R, "SELECT 'x; DROP TABLE t'"}, {R, "SELECT 'it''s; DELETE FROM t'"}, {R, "SELECT 1 -- ; DROP TABLE t"}, {R, "SELECT /* DROP TABLE t */ 1"},
		{R, "SELECT /* a /* nested */ DROP TABLE t */ 1"}, {R, `SELECT "drop", "delete" FROM "insert"`}, {R, "SELECT [drop], [delete] FROM [insert into]"},
		{R, "SELECT [a]]; DROP TABLE t; --] FROM t"}, {R, "SELECT N'x; DELETE FROM t'"}, {R, `SELECT 'a\'`},

		// writes: also when a second statement follows with no semicolon
		{W, "INSERT INTO t VALUES (1)"}, {W, "UPDATE t SET a = 1"}, {W, "DELETE FROM t"}, {W, "MERGE t USING s ON 1=1 WHEN MATCHED THEN DELETE"},
		{W, "WITH x AS (SELECT 1 a) DELETE FROM t"}, {W, "WITH x AS (SELECT 1 a) INSERT INTO t SELECT * FROM x"},
		{W, "SELECT * INTO #t FROM t"}, {W, "SELECT 1 DELETE FROM t"}, {W, "SELECT 1 INSERT INTO t VALUES (1)"}, {W, "SELECT * FROM t WITH (UPDLOCK)"},
		{W, "SELECT * FROM t WITH (XLOCK, ROWLOCK)"}, {W, "SELECT NEXT VALUE FOR seq"}, {W, "EXEC dbo.my_proc"}, {W, "EXECUTE dbo.do_it 1"},
		{W, "DECLARE @x INT = 1 UPDATE t SET a = @x"}, {W, "SET @x = (SELECT 1) DELETE FROM t"}, {W, "EXEC sp_help 't' DELETE FROM t"},

		// structure
		{D, "CREATE TABLE t (a int)"}, {D, "ALTER TABLE t ADD b int"}, {D, "DROP TABLE t"}, {D, "TRUNCATE TABLE t"}, {D, "SELECT 1 DROP TABLE t"},
		{D, "DISABLE TRIGGER x ON t"}, {D, "CREATE LOGIN x WITH PASSWORD = 'y'"},

		// server and accounts
		{A, "GRANT SELECT ON t TO u"}, {A, "REVOKE SELECT ON t FROM u"}, {A, "DENY SELECT ON t TO u"}, {A, "BACKUP DATABASE d TO DISK = 'x'"},
		{A, "RESTORE DATABASE d FROM DISK = 'x'"}, {A, "DBCC CHECKDB"}, {A, "KILL 55"}, {A, "SHUTDOWN"}, {A, "RECONFIGURE"}, {A, "BULK INSERT t FROM 'x'"},
		{A, "USE master"}, {A, "SELECT * FROM OPENROWSET(BULK 'x', SINGLE_BLOB) AS r"}, {A, "SELECT * FROM OPENQUERY(srv, 'select 1')"},
		{A, "SELECT * FROM OPENDATASOURCE('SQLNCLI', 'Data Source=x').db.dbo.t"}, {A, "EXEC('select 1')"}, {A, "EXEC sp_executesql N'select 1'"},
		{A, "EXEC AS USER = 'x'"}, {A, "EXECUTE AS LOGIN = 'sa'"}, {A, "REVERT"}, {A, "SET IDENTITY_INSERT t ON"}, {A, "SET IMPLICIT_TRANSACTIONS ON"},
		{A, "SET XACT_ABORT ON"}, {A, "SET"}, {A, "EXEC master..xp_cmdshell 'dir'"}, {A, "SELECT 1 GRANT SELECT ON t TO u"}, {A, "CHECKPOINT"},

		// unknown: default deny
		{U, "SELEC 1"}, {U, "garbage"}, {U, "1"}, {U, "'x'"}, {U, "("}, {U, "SELECT 'open"}, {U, "SELECT [open"}, {U, "SELECT 1 /* open"}, {U, "ѕelect 1"},
		{U, "IF 1=1 SELECT 1"}, {U, "BEGIN SELECT 1 END"}, {U, "BEGIN TRY SELECT 1 END TRY"}, {U, "WHILE 1=1 BREAK"}, {U, "GOTO x"}, {U, "GO"},
		{U, "WAITFOR (RECEIVE * FROM q)"}, {U, "SAVE x"}, {U, "COMMIT DELAYED_DURABILITY"}, {U, "BEGIN DISTRIBUTED TRAN"}, {U, "OPEN c"}, {U, "FETCH NEXT FROM c"},
		{U, "EXEC"}, {U, "CALL p()"}, {U, "SHOW TABLES"}, {U, "DESCRIBE t"}, {U, "EXPLAIN SELECT 1"}, {U, "VALUES (1)"},
	}
	for _, tc := range cases {
		t.Run(tc.sql, func(t *testing.T) {
			if got := tsqlKind(t, tc.sql); got != tc.kind {
				t.Errorf("classified as %s, want %s", got, tc.kind)
			}
		})
	}
	t.Logf("%d T-SQL classification cases", len(cases))
}

func TestTSQLSplit(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"two", "SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"dash dash needs no space", "SELECT 1 --;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"bracket identifier", "SELECT [a;b]; SELECT 2", []string{"SELECT [a;b]", "SELECT 2"}},
		{"bracket escape", "SELECT [a]];b]; SELECT 2", []string{"SELECT [a]];b]", "SELECT 2"}},
		{"double quote identifier", `SELECT "a;b"; SELECT 2`, []string{`SELECT "a;b"`, "SELECT 2"}},
		{"doubled quote", "SELECT 'a'';b'; SELECT 2", []string{"SELECT 'a'';b'", "SELECT 2"}},
		{"backslash is not an escape", `SELECT 'a\'; SELECT 2`, []string{`SELECT 'a\'`, "SELECT 2"}},
		{"comments nest", "SELECT /* a /* b */ ; */ 1; SELECT 2", []string{"SELECT /* a /* b */ ; */ 1", "SELECT 2"}},
		{"hash is not a comment", "SELECT 1 # ; SELECT 2", []string{"SELECT 1 #", "SELECT 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeFull, tsql, tc.sql)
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

func TestTSQLReadOnlyBlocksHiddenWrites(t *testing.T) {
	hidden := []string{
		"SELECT 1; DELETE FROM t", "SELECT 1 DELETE FROM t", "SELECT 1 /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t",
		"SELECT [a]]; DROP TABLE t; --]; DROP TABLE t", "EXEC('DROP TABLE t')", "SELECT * INTO #x FROM t", "S\u200bELECT 1",
		"SELECT 1;\u2028DROP TABLE t", "BEGIN TRAN; DELETE FROM t", "EXEC xp_cmdshell 'dir'", "SELECT * FROM t WITH (UPDLOCK)",
	}
	for _, sql := range hidden {
		d, err := guard.Check(ui, domain.ModeReadOnly, tsql, sql)
		if err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
		if d.Verdict != guard.Block {
			t.Errorf("%q: verdict %s, want block", sql, d.Verdict)
		}
	}
}
