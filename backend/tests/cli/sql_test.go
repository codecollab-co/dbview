package cli_test

import (
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

func sqlWorld(t *testing.T) *cli.Services {
	t.Helper()
	cols := []domain.Column{
		{Position: 1, Name: "id", TypeName: "int8", Kind: domain.CellInt},
		{Position: 2, Name: "name", TypeName: "text", Kind: domain.CellText},
	}
	rows := make([]domain.Row, 25)
	for i := range rows {
		rows[i] = domain.Row{domain.Int(int64(i + 1)), domain.Text("n" + string(rune('a'+i%26)))}
	}
	rows[1][1] = domain.Null()
	rows[2][1] = domain.Text("line1\nline2, \"quoted\"")
	n := int64(2)
	drv := &testkit.Driver{Results: map[string]testkit.Result{
		"SELECT * FROM t":  {Columns: cols, Rows: rows},
		"SELECT 1":         {Columns: cols[:1], Rows: []domain.Row{{domain.Int(1)}}},
		"UPDATE t SET a=1": {Affected: &n, WritesData: true},
		"CREATE TABLE x()": {WritesData: true},
	}}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, drv)
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), 7*time.Millisecond)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, ids, clock)
	for name, mode := range map[string]domain.AccessMode{"ro": domain.ModeReadOnly, "rw": domain.ModeAsk} {
		if _, err := conns.Save(t.Context(), conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "postgres", Host: "h", Mode: mode}}); err != nil {
			t.Fatal(err)
		}
	}
	return &cli.Services{Connections: conns, Query: query.New(conns, &testkit.History{}, ids, clock)}
}

func (w *sqlRun) do(t *testing.T, wantCode int, args ...string) string {
	t.Helper()
	stdout, stderr, code := runWith(t, w.svc, w.stdin, args...)
	if code != wantCode {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, stdout, stderr)
	}
	if code != 0 && !strings.Contains(strings.Join(args, " "), "--json") {
		return stderr
	}
	return stdout
}

type sqlRun struct {
	svc   *cli.Services
	stdin string
}

func TestSQLQueryOutputs(t *testing.T) {
	w := &sqlRun{svc: sqlWorld(t)}
	golden(t, "sql_table_human", w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT * FROM t", "--limit", "4"))
	golden(t, "sql_table_no_rownum", w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT * FROM t", "--limit", "3", "--no-row-number"))
	golden(t, "sql_page_human", w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT * FROM t", "--page-no", "3", "--page-size", "10"))
	golden(t, "sql_csv", w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT * FROM t", "--limit", "3", "--format", "csv"))
	golden(t, "sql_json", w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT 1", "--json"))
	golden(t, "sql_dry_run", w.do(t, 0, "sql", "query", "rw", "--sql", "SELECT 1; UPDATE t SET a=1; VACUUM", "--dry-run"))
	golden(t, "sql_write_approved", w.do(t, 0, "sql", "query", "rw", "--sql", "UPDATE t SET a=1; SELECT 1", "--allow-write", "--yes", "--no-row-number"))
	golden(t, "sql_write_approved_json", w.do(t, 0, "sql", "query", "rw", "--sql", "UPDATE t SET a=1; SELECT 1", "--allow-write", "--yes", "--json"))
}

func TestSQLQueryRefusals(t *testing.T) {
	w := &sqlRun{svc: sqlWorld(t)}
	golden(t, "sql_readonly_blocked", w.do(t, 4, "sql", "query", "ro", "--sql", "UPDATE t SET a=1"))
	golden(t, "sql_needs_approval_json", w.do(t, 4, "sql", "query", "rw", "--sql", "UPDATE t SET a=1", "--json"))
	golden(t, "sql_yes_alone_is_not_enough", w.do(t, 4, "sql", "query", "rw", "--sql", "UPDATE t SET a=1", "--yes"))
	w.do(t, 2, "sql", "query", "ro")                                           // no SQL
	w.do(t, 2, "sql", "query", "ro", "--sql", "SELECT 1", "--file", "x.sql")   // both
	w.do(t, 2, "sql", "query", "ro", "--sql", "SELECT 1", "--format", "xml")   // bad format
	w.do(t, 2, "sql", "query", "ro", "--sql", "SELECT 1", "--limit", "0x")     // not a number: cobra rejects it
	w.do(t, 2, "sql", "query", "ro", "--sql", "SELECT 1", "--result-set", "5") // no such result
	w.do(t, 5, "sql", "query", "ghost", "--sql", "SELECT 1")                   // unknown connection
	w.do(t, 2, "sql", "query", "ro", "--sql", "SELECT 1; SELECT 1", "--page-no", "1")
}

func TestSQLFromStandardInput(t *testing.T) {
	w := &sqlRun{svc: sqlWorld(t), stdin: "SELECT 1;\n"}
	if out := w.do(t, 0, "sql", "query", "ro", "--file", "-"); !strings.Contains(out, "(1 row(s))") {
		t.Fatalf("%s", out)
	}
}

func TestHistoryCommand(t *testing.T) {
	w := &sqlRun{svc: sqlWorld(t)}
	if out := w.do(t, 0, "history", "list"); strings.TrimSpace(out) != "No history yet." {
		t.Fatalf("%q", out)
	}
	w.do(t, 0, "sql", "query", "ro", "--sql", "SELECT 1")
	w.do(t, 4, "sql", "query", "ro", "--sql", "UPDATE t SET a=1")
	golden(t, "history_human", w.do(t, 0, "history", "list"))
}
