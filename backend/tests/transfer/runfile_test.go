package transfer_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
)

func (r *rig) runFile(body string, mod func(*transfer.RunFileSpec)) (task.Task, error) {
	spec := transfer.RunFileSpec{Connection: r.conn.ID, Path: writeFile(r.t, "s.sql", body), Caller: guard.CallerCLI, Approved: true}
	if mod != nil {
		mod(&spec)
	}
	tk, err := r.a.Transfer.StartRunFile(r.ctx, spec)
	if err != nil {
		return tk, err
	}
	return r.wait(tk, nil), nil
}

func TestRunFileCommonScript(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.drop("rf")
		tbl := r.q("rf")
		script := fmt.Sprintf(`-- a comment; with a semicolon
/* block; comment */
CREATE TABLE %[1]s (id integer PRIMARY KEY, v varchar(100));
INSERT INTO %[1]s VALUES (1, 'a;b'), (2, 'it''s -- not a comment');
INSERT INTO %[1]s VALUES (3, 'multi
line');   -- trailing
UPDATE %[1]s SET v = 'x' WHERE id = 1;
`, tbl)
		d, err := r.runFile(script, nil)
		if err != nil || d.State != task.Succeeded {
			t.Fatalf("%v %+v", err, d.Error)
		}
		res := result[transfer.RunFileResult](t, d)
		if res.Statements != 4 || res.Failed != 0 || res.RowsAffected != 4 {
			t.Errorf("%+v", res)
		}
		got := r.sql(fmt.Sprintf("SELECT id, v FROM %s ORDER BY id", tbl))
		if len(got) != 3 || got[0][1] != "x" || got[1][1] != "it's -- not a comment" || got[2][1] != "multi\nline" {
			t.Errorf("%q", got)
		}
	})
}

func TestRunFileStopOnErrorAndContinue(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.drop("re")
		tbl := r.q("re")
		script := fmt.Sprintf("CREATE TABLE %[1]s (id integer PRIMARY KEY);\nINSERT INTO %[1]s VALUES (1);\nINSERT INTO %[1]s VALUES (1);\nINSERT INTO %[1]s VALUES (2);\nSELEC nonsense;\nINSERT INTO %[1]s VALUES (3);\n", tbl)
		d, _ := r.runFile(script, nil)
		if d.State != task.Failed || d.Error.Code != errs.ConstraintViolation || !strings.Contains(d.Error.Message, "Statement 3 (line 3)") {
			t.Fatalf("stop: %+v", d.Error)
		}
		if n := r.sql("SELECT count(*) FROM " + tbl)[0][0]; n != "1" {
			t.Errorf("rows after stop: %s", n)
		}
		r.drop("re")
		d, _ = r.runFile(script, func(s *transfer.RunFileSpec) { s.OnError = "continue" })
		res := result[transfer.RunFileResult](t, d)
		if d.State != task.Failed || res.Failed != 2 || res.Statements != 4 || len(res.Errors) != 2 || res.Errors[0].Line != 3 || res.Errors[1].Line != 5 {
			t.Errorf("continue: state %s %+v", d.State, res)
		}
		if n := r.sql("SELECT count(*) FROM " + tbl)[0][0]; n != "3" {
			t.Errorf("rows after continue: %s", n)
		}
		if _, err := r.a.Transfer.StartRunFile(r.ctx, transfer.RunFileSpec{Connection: r.conn.ID, Path: writeFile(t, "x.sql", "select 1"), OnError: "continue", Transaction: true, Caller: guard.CallerCLI}); codeOf(err) != errs.InvalidArgument {
			t.Errorf("transaction with continue: %v", err)
		}
	})
}

func TestRunFileTransactionRollsBackOnFailure(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		if r.dialect == domain.DialectMySQL || r.dialect == domain.DialectMariaDB {
			t.Skip("MySQL commits CREATE TABLE by itself; the test uses an existing table below") // see the INSERT-only script
		}
		r.drop("rt")
		r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY)", r.q("rt")))
		d, _ := r.runFile(fmt.Sprintf("INSERT INTO %[1]s VALUES (1);\nINSERT INTO %[1]s VALUES (2);\nINSERT INTO %[1]s VALUES (1);\n", r.q("rt")), func(s *transfer.RunFileSpec) { s.Transaction = true })
		if d.State != task.Failed {
			t.Fatalf("state %s", d.State)
		}
		if n := r.sql("SELECT count(*) FROM " + r.q("rt"))[0][0]; n != "0" {
			t.Errorf("rows after rollback: %s", n)
		}
	})
}

func TestRunFileTransactionOnMySQLWithInnoDBTable(t *testing.T) {
	for _, tg := range allTargets()[2:] {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeFull)
			r.drop("rt")
			r.sql("CREATE TABLE `rt` (id integer PRIMARY KEY) ENGINE=InnoDB")
			d, _ := r.runFile("INSERT INTO `rt` VALUES (1);\nINSERT INTO `rt` VALUES (2);\nINSERT INTO `rt` VALUES (1);\n", func(s *transfer.RunFileSpec) { s.Transaction = true })
			if d.State != task.Failed {
				t.Fatalf("state %s", d.State)
			}
			if n := r.sql("SELECT count(*) FROM `rt`")[0][0]; n != "0" {
				t.Errorf("rows after rollback: %s", n)
			}
		})
	}
}

func TestRunFileGuardCheckedPerStatement(t *testing.T) {
	// read-only: writes are refused statement by statement, reads run.
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeReadOnly)
			d, _ := r.runFile("SELECT 1;\nDROP TABLE nothing_here;\nSELECT 2;", nil)
			if d.State != task.Failed || d.Error.Code != errs.ReadonlyBlocked || !strings.Contains(d.Error.Message, "Statement 2") {
				t.Errorf("read-only: %+v", d.Error)
			}
			res := result[transfer.RunFileResult](t, d)
			if res.Statements != 1 {
				t.Errorf("statements before the refusal: %+v", res)
			}
		})
	}
	// ask mode: a write without approval stops the file at that statement.
	r := sqliteTarget().rig(t, domain.ModeAsk)
	d, _ := r.runFile("SELECT 1; CREATE TABLE z (a int);", func(s *transfer.RunFileSpec) { s.Approved = false })
	if d.State != task.Failed || d.Error.Code != errs.NeedsApproval {
		t.Errorf("ask: %+v", d.Error)
	}
	d, _ = r.runFile("CREATE TABLE z (a int);", nil)
	if d.State != task.Succeeded {
		t.Errorf("approved: %+v", d.Error)
	}
}

func TestRunFileMySQLDelimiterAndConditionalComments(t *testing.T) {
	for _, tg := range allTargets()[2:] {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeFull)
			r.drop("dl", "dl_log")
			_, _ = r.a.Query.Run(r.ctx, queryRun(r, "DROP PROCEDURE IF EXISTS add_dl"))
			script := "CREATE TABLE `dl` (id int PRIMARY KEY, n int);\nCREATE TABLE `dl_log` (n int);\n" +
				"/*!40101 SET @x = 1 */;\nDELIMITER $$\nCREATE PROCEDURE add_dl(IN a int)\nBEGIN\n  INSERT INTO `dl` VALUES (a, a * 2);\n  INSERT INTO `dl_log` VALUES (a);\nEND$$\nDELIMITER ;\nCALL add_dl(5);\nCALL add_dl(6);\n"
			d, _ := r.runFile(script, nil)
			if d.State != task.Succeeded {
				t.Fatalf("%+v", d.Error)
			}
			t.Cleanup(func() { _, _ = r.a.Query.Run(r.ctx, queryRun(r, "DROP PROCEDURE IF EXISTS add_dl")) })
			if got := r.sql("SELECT id, n FROM `dl` ORDER BY id"); len(got) != 2 || got[1][1] != "12" {
				t.Errorf("%v", got)
			}
			res := result[transfer.RunFileResult](t, d)
			if res.Statements != 5 || len(res.Warnings) == 0 {
				t.Errorf("%+v", res)
			}
		})
	}
}

func TestRunFilePostgresDollarQuotesAndCopyBlocks(t *testing.T) {
	r := allTargetsByName(t, "postgres").rig(t, domain.ModeFull)
	r.drop("pc")
	script := `CREATE TABLE "pc" (id integer PRIMARY KEY, v text);
CREATE OR REPLACE FUNCTION pc_f() RETURNS integer AS $body$
BEGIN
  -- a semicolon; inside
  RETURN 1;
END;
$body$ LANGUAGE plpgsql;
COPY "pc" (id, v) FROM STDIN;
1	first; line
2	tab\there
3	\N
\.
INSERT INTO "pc" VALUES (4, $q$it's $$ fine; ok$q$);
SELECT pc_f();
`
	d, _ := r.runFile(script, nil)
	if d.State != task.Succeeded {
		t.Fatalf("%+v", d.Error)
	}
	got := r.sql(`SELECT id, v FROM "pc" ORDER BY id`)
	if len(got) != 4 || got[0][1] != "first; line" || got[1][1] != "tab\there" || got[2][1] != "<NULL>" || got[3][1] != "it's $$ fine; ok" {
		t.Errorf("%q", got)
	}
	_, _ = r.a.Query.Run(r.ctx, queryRun(r, "DROP FUNCTION IF EXISTS pc_f()"))
}

func TestRunFileSQLiteTriggerBody(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	script := `CREATE TABLE a (id INTEGER PRIMARY KEY, n INT);
CREATE TABLE log (n INT);
CREATE TRIGGER a_ins AFTER INSERT ON a BEGIN
  INSERT INTO log VALUES (new.n);
  INSERT INTO log VALUES (new.n * 2);
END;
INSERT INTO a (n) VALUES (7);
`
	d, _ := r.runFile(script, nil)
	if d.State != task.Succeeded {
		t.Fatalf("%+v", d.Error)
	}
	if got := r.sql(`SELECT group_concat(n) FROM log`); got[0][0] != "7,14" {
		t.Errorf("%v", got)
	}
}

func TestSplitScriptRules(t *testing.T) {
	cases := []struct {
		name string
		d    domain.Dialect
		in   string
		want []string
	}{
		{"semicolon in string and comments", domain.DialectPostgres, "SELECT ';' -- x;\n; /* ; */ SELECT 2;", []string{"SELECT ';'", "SELECT 2"}},
		{"doubled quotes", domain.DialectSQLite, "SELECT 'a''b;c'; SELECT \"x;\";", []string{"SELECT 'a''b;c'", `SELECT "x;"`}},
		{"no final semicolon", domain.DialectSQLite, "SELECT 1", []string{"SELECT 1"}},
		{"empty statements dropped", domain.DialectPostgres, ";;\n;SELECT 1;;", []string{"SELECT 1"}},
		{"pg dollar tag", domain.DialectPostgres, "DO $a$ BEGIN PERFORM $b$;$b$; END $a$; SELECT 1;", []string{"DO $a$ BEGIN PERFORM $b$;$b$; END $a$", "SELECT 1"}},
		{"pg $1 is not a tag", domain.DialectPostgres, "SELECT $1; SELECT 2;", []string{"SELECT $1", "SELECT 2"}},
		{"pg backslash is plain", domain.DialectPostgres, `SELECT 'a\'; SELECT 2;`, []string{`SELECT 'a\'`, "SELECT 2"}},
		{"mysql backslash escapes", domain.DialectMySQL, `SELECT 'a\'; b'; SELECT 2;`, []string{`SELECT 'a\'; b'`, "SELECT 2"}},
		{"mysql delimiter", domain.DialectMySQL, "DELIMITER //\nCREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END//\nDELIMITER ;\nSELECT 3;", []string{"CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END", "SELECT 3"}},
		{"mysql hash comment", domain.DialectMySQL, "SELECT 1; # a ; b\nSELECT 2;", []string{"SELECT 1", "SELECT 2"}},
		{"mysql backtick", domain.DialectMySQL, "SELECT `a;b`; SELECT 2;", []string{"SELECT `a;b`", "SELECT 2"}},
		{"sqlite trigger", domain.DialectSQLite, "CREATE TRIGGER t AFTER INSERT ON a BEGIN SELECT 1; SELECT 2; END; SELECT 3;", []string{"CREATE TRIGGER t AFTER INSERT ON a BEGIN SELECT 1; SELECT 2; END", "SELECT 3"}},
		{"sqlite begin transaction is not a trigger", domain.DialectSQLite, "BEGIN; SELECT 1; COMMIT;", []string{"BEGIN", "SELECT 1", "COMMIT"}},
		{"crlf", domain.DialectPostgres, "SELECT 1;\r\nSELECT 2;\r\n", []string{"SELECT 1", "SELECT 2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := transfer.SplitScript(strings.NewReader(c.in), c.d)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				got[i] = strings.TrimSpace(got[i])
			}
			if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
				t.Errorf("got %q\nwant %q", got, c.want)
			}
		})
	}
}
