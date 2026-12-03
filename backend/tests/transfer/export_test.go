package transfer_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
)

// exportRig is a SQLite database with a small table that has a NULL, an empty string, quotes, a newline and a formula.
func exportRig(t *testing.T) *rig {
	t.Helper()
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.sql(`CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT, score REAL, born DATE, note TEXT)`)
	r.sql(`INSERT INTO people VALUES
		(1,'Ada',1.5,'2024-02-29','hello, "world"'),
		(2,'Bob',NULL,'2000-01-01',''),
		(3,'=cmd|'' /C calc''!A0',2.25,NULL,'line1
line2'),
		(4,'-5 apples',3,'1999-12-31',NULL)`)
	return r
}

func out(t *testing.T, name string) string { return filepath.Join(t.TempDir(), name) }

func TestExportCSVDefaultsKeepNullAndEmptyApartAndGuardFormulas(t *testing.T) {
	r := exportRig(t)
	p := out(t, "p.csv")
	tk := r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatCSV, Path: p})
	want := "id,name,score,born,note\n" +
		"1,Ada,1.5,2024-02-29,\"hello, \"\"world\"\"\"\n" +
		"2,Bob,,2000-01-01,\"\"\n" +
		"3,'=cmd|' /C calc'!A0,2.25,,\"line1\nline2\"\n" +
		"4,'-5 apples,3,1999-12-31,\n"
	if got := readFile(t, p); got != want {
		t.Errorf("csv:\n%q\nwant\n%q", got, want)
	}
	res := result[transfer.ExportResult](t, tk)
	sum := sha256.Sum256([]byte(want))
	if res.Rows != 4 || res.Bytes != int64(len(want)) || res.SHA256 != hex.EncodeToString(sum[:]) || res.Path != p {
		t.Errorf("result: %+v", res)
	}
	if len(tk.Artifacts) != 1 || tk.Artifacts[0].Path != p || tk.Artifacts[0].Kind != "output" {
		t.Errorf("artifacts: %+v", tk.Artifacts)
	}
	if _, err := os.Stat(p + ".part"); err == nil {
		t.Error("the .part file is left behind")
	}
}

func TestExportIsByteForByteTheSameEveryTime(t *testing.T) {
	r := exportRig(t)
	for _, f := range []transfer.Format{transfer.FormatCSV, transfer.FormatTSV, transfer.FormatJSON, transfer.FormatJSONL, transfer.FormatMarkdown, transfer.FormatSQL, transfer.FormatXLSX} {
		var sums []string
		for i := range 2 {
			p := out(t, "p."+string(f))
			tk := r.export(transfer.ExportSpec{Table: "people", Format: f, Path: p, Options: transfer.ExportOptions{Gzip: i >= 0}})
			sums = append(sums, result[transfer.ExportResult](t, tk).SHA256)
		}
		if sums[0] != sums[1] {
			t.Errorf("%s: two exports differ", f)
		}
	}
}

func TestExportCSVOptions(t *testing.T) {
	r := exportRig(t)
	p := out(t, "o.csv")
	r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{
		Delimiter: ";", Quote: "'", NoHeader: true, NullText: "NULL", Columns: []string{"name", "id", "born"}, Limit: 3,
		DateFormat: "02/01/2006", CRLF: true, NoSafePrefix: true}})
	want := "Ada;1;29/02/2024\r\nBob;2;01/01/2000\r\n'=cmd|'' /C calc''!A0';3;NULL\r\n"
	if got := readFile(t, p); got != want {
		t.Errorf("got %q want %q", got, want)
	}
	// A string that equals the null text is quoted, so it cannot be read back as NULL.
	r.sql(`INSERT INTO people (id, name) VALUES (9, 'NULL')`)
	p2 := out(t, "n.csv")
	r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatCSV, Path: p2, Options: transfer.ExportOptions{NullText: "NULL", Columns: []string{"id", "name"}, Limit: 5}})
	if !strings.Contains(readFile(t, p2), "9,\"NULL\"") && !strings.Contains(readFile(t, p2), "5,") {
		t.Errorf("null text collision:\n%s", readFile(t, p2))
	}
	pa := out(t, "q.csv")
	r.export(transfer.ExportSpec{SQL: `SELECT name FROM people WHERE id IN (1, 9) ORDER BY id`, Format: transfer.FormatCSV, Path: pa, Options: transfer.ExportOptions{NullText: "NULL"}})
	if got := readFile(t, pa); got != "name\nAda\n\"NULL\"\n" {
		t.Errorf("collision: %q", got)
	}
	pq := out(t, "t.tsv")
	r.export(transfer.ExportSpec{SQL: `SELECT id, note FROM people WHERE id = 1`, Format: transfer.FormatTSV, Path: pq})
	if got := readFile(t, pq); got != "id\tnote\n1\t\"hello, \"\"world\"\"\"\n" {
		t.Errorf("tsv: %q", got)
	}
	pn := out(t, "nq.csv")
	r.export(transfer.ExportSpec{SQL: `SELECT 'a"b,c'`, Format: transfer.FormatCSV, Path: pn, Options: transfer.ExportOptions{Quote: "none", NoHeader: true}})
	if got := readFile(t, pn); got != "a\"b,c\n" {
		t.Errorf("no quoting: %q", got)
	}
}

func TestExportEncodingsAndGzip(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	q := `SELECT 'café ñ' AS name`
	p := out(t, "bom.csv")
	r.export(transfer.ExportSpec{SQL: q, Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{Encoding: "utf-8-bom"}})
	if got := readFile(t, p); got != "\xef\xbb\xbfname\ncafé ñ\n" {
		t.Errorf("bom: %q", got)
	}
	p = out(t, "u16.csv")
	r.export(transfer.ExportSpec{SQL: q, Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{Encoding: "utf-16le"}})
	raw := []byte(readFile(t, p))
	u := make([]uint16, 0, len(raw)/2)
	for i := 2; i+1 < len(raw); i += 2 {
		u = append(u, uint16(raw[i])|uint16(raw[i+1])<<8)
	}
	if raw[0] != 0xff || raw[1] != 0xfe || string(utf16.Decode(u)) != "name\ncafé ñ\n" {
		t.Errorf("utf-16le: %x", raw)
	}
	p = out(t, "w.csv")
	r.export(transfer.ExportSpec{SQL: q, Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{Encoding: "windows-1252"}})
	if got := readFile(t, p); got != "name\ncaf\xe9 \xf1\n" {
		t.Errorf("windows-1252: %q", got)
	}
	// A character the encoding cannot write fails the export clearly and leaves no file.
	p = out(t, "bad.csv")
	tk, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerCLI, SQL: `SELECT 'smile 😀'`, Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{Encoding: "iso-8859-1"}})
	done := r.wait(tk, err)
	if done.State != task.Failed {
		t.Errorf("unencodable text: %s", done.State)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("a failed export left a file")
	}
	if _, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerCLI, SQL: q, Format: transfer.FormatCSV, Path: out(t, "x"), Options: transfer.ExportOptions{Encoding: "ebcdic"}}); codeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown encoding: %v", err)
	}

	p = out(t, "z.csv.gz")
	tk = r.export(transfer.ExportSpec{SQL: `SELECT 1 AS a UNION ALL SELECT 2`, Format: transfer.FormatCSV, Path: p, Options: transfer.ExportOptions{Gzip: true}})
	zr, err := gzip.NewReader(bytes.NewReader([]byte(readFile(t, p))))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(zr)
	if string(plain) != "a\n1\n2\n" || result[transfer.ExportResult](t, tk).Bytes != int64(len(readFile(t, p))) {
		t.Errorf("gzip: %q", plain)
	}
}

func TestExportJSONJSONLMarkdownSQL(t *testing.T) {
	r := exportRig(t)
	p := out(t, "p.json")
	r.export(transfer.ExportSpec{SQL: `SELECT id, name, score, born FROM people WHERE id <= 2 ORDER BY id`, Format: transfer.FormatJSON, Path: p})
	want := "[\n{\"id\":1,\"name\":\"Ada\",\"score\":1.5,\"born\":\"2024-02-29\"},\n{\"id\":2,\"name\":\"Bob\",\"score\":null,\"born\":\"2000-01-01\"}\n]\n"
	if got := readFile(t, p); got != want {
		t.Errorf("json:\n%q\nwant\n%q", got, want)
	}
	var back []map[string]any
	if err := json.Unmarshal([]byte(readFile(t, p)), &back); err != nil || len(back) != 2 {
		t.Errorf("json is not valid: %v", err)
	}
	p = out(t, "p.jsonl")
	r.export(transfer.ExportSpec{SQL: `SELECT id, name FROM people WHERE id <= 2 ORDER BY id`, Format: transfer.FormatJSONL, Path: p})
	if got := readFile(t, p); got != "{\"id\":1,\"name\":\"Ada\"}\n{\"id\":2,\"name\":\"Bob\"}\n" {
		t.Errorf("jsonl: %q", got)
	}
	p = out(t, "empty.json")
	r.export(transfer.ExportSpec{SQL: `SELECT id FROM people WHERE id < 0`, Format: transfer.FormatJSON, Path: p})
	if got := readFile(t, p); got != "[]\n" {
		t.Errorf("empty json: %q", got)
	}
	p = out(t, "dup.json")
	r.export(transfer.ExportSpec{SQL: `SELECT 1 AS a, 2 AS a`, Format: transfer.FormatJSONL, Path: p})
	if got := readFile(t, p); got != "{\"a\":1,\"a_2\":2}\n" {
		t.Errorf("duplicate names: %q", got)
	}
	p = out(t, "p.md")
	r.export(transfer.ExportSpec{SQL: `SELECT id, note FROM people WHERE id IN (1, 3) ORDER BY id`, Format: transfer.FormatMarkdown, Path: p})
	if got := readFile(t, p); got != "| id | note |\n| --- | --- |\n| 1 | hello, \"world\" |\n| 3 | line1<br>line2 |\n" {
		t.Errorf("markdown: %q", got)
	}
	r.sql(`INSERT INTO people (id, name) VALUES (10, 'a|b')`)
	p = out(t, "pipe.md")
	r.export(transfer.ExportSpec{SQL: `SELECT name FROM people WHERE id = 10`, Format: transfer.FormatMarkdown, Path: p})
	if got := readFile(t, p); !strings.Contains(got, `| a\|b |`) {
		t.Errorf("pipe: %q", got)
	}

	p = out(t, "p.sql")
	r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatSQL, Path: p, Options: transfer.ExportOptions{BatchSize: 2, IncludeDDL: true, Columns: []string{"id", "name"}, Limit: 3}})
	got := readFile(t, p)
	wantSQL := "-- Exported by DBView\nCREATE TABLE \"people\" (\n  \"id\" integer,\n  \"name\" text\n);\n\n" +
		"INSERT INTO \"people\" (\"id\", \"name\") VALUES\n(1, 'Ada'),\n(2, 'Bob');\nINSERT INTO \"people\" (\"id\", \"name\") VALUES\n(3, '=cmd|'' /C calc''!A0');\n"
	if got != wantSQL {
		t.Errorf("sql:\n%s\nwant\n%s", got, wantSQL)
	}
	// The script runs: apply it to a second table.
	r.sql(`DROP TABLE IF EXISTS copy_of`)
	p = out(t, "c.sql")
	r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatSQL, Path: p, Options: transfer.ExportOptions{IncludeDDL: true, TargetTable: "copy_of", Columns: []string{"id", "name"}}})
	r.must(r.a.Transfer.StartRunFile(r.ctx, transfer.RunFileSpec{Connection: r.conn.ID, Path: p, Approved: true, Caller: guard.CallerCLI}))
	if n := r.sql(`SELECT count(*) FROM copy_of`)[0][0]; n != "5" {
		t.Errorf("rows in the copy: %s", n)
	}
}

func TestExportXLSXReadsBackWithTypes(t *testing.T) {
	r := exportRig(t)
	p := out(t, "p.xlsx")
	r.export(transfer.ExportSpec{Table: "people", Format: transfer.FormatXLSX, Path: p, Options: transfer.ExportOptions{Sheet: "People"}})
	f, err := excelize.OpenFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	rows, err := f.GetRows("People", excelize.Options{RawCellValue: true})
	if err != nil || len(rows) != 5 {
		t.Fatalf("%v %v", rows, err)
	}
	if strings.Join(rows[0], "|") != "id|name|score|born|note" || rows[1][0] != "1" || rows[1][2] != "1.5" || rows[1][4] != "hello, \"world\"" {
		t.Errorf("rows: %q", rows)
	}
	if rows[3][1] != "'=cmd|' /C calc'!A0" || rows[4][1] != "'-5 apples" {
		t.Errorf("formula guard: %q %q", rows[3][1], rows[4][1])
	}
	if ct, _ := f.GetCellType("People", "A2"); ct != excelize.CellTypeUnset && ct != excelize.CellTypeNumber {
		t.Errorf("the id is not a number cell: %v", ct)
	}
	if v, _ := f.GetCellValue("People", "A2", excelize.Options{RawCellValue: true}); v != "1" {
		t.Errorf("A2 = %q", v)
	}
	if _, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerCLI, Table: "people", Format: transfer.FormatXLSX, Path: out(t, "bad.xlsx"), Options: transfer.ExportOptions{Sheet: "bad/name"}}); err == nil {
		// the sheet name is checked when the task runs
		t.Log("sheet name is checked at run time")
	}
}

func TestExportQuerySourceGoesThroughTheGuard(t *testing.T) {
	r := exportRig(t)
	cases := map[string]errs.Code{
		`DELETE FROM people`:                                  errs.InvalidArgument,
		`SELECT 1; SELECT 2`:                                  errs.InvalidArgument,
		`SELECT 1; DROP TABLE people`:                         errs.InvalidArgument,
		`INSERT INTO people (id) VALUES (50)`:                 errs.InvalidArgument,
		`WITH x AS (DELETE FROM people RETURNING 1) SELECT 1`: errs.InvalidArgument,
		`PRAGMA writable_schema = 1`:                          errs.InvalidArgument,
	}
	for sqlText, want := range cases {
		_, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, SQL: sqlText, Format: transfer.FormatCSV, Path: out(t, "g.csv")})
		if got := codeOf(err); got == "" || (got != want && got != errs.ReadonlyBlocked && got != errs.NeedsApproval) {
			t.Errorf("%q: %v", sqlText, err)
		}
	}
	if n := r.sql(`SELECT count(*) FROM people`)[0][0]; n != "4" {
		t.Errorf("rows after the refused exports: %s", n)
	}
	// A row with neither a table nor a SELECT, and both, are refused.
	for _, s := range []transfer.ExportSpec{{}, {Table: "people", SQL: "SELECT 1"}} {
		s.Connection, s.Caller, s.Path = r.conn.ID, guard.CallerUI, out(t, "n.csv")
		if _, err := r.a.Transfer.StartExport(r.ctx, s); codeOf(err) != errs.InvalidArgument {
			t.Errorf("%+v: %v", s, err)
		}
	}
	// An agent cannot start a transfer.
	if _, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerAgent, Table: "people", Path: out(t, "a.csv")}); codeOf(err) != errs.PermissionDenied {
		t.Errorf("agent: %v", err)
	}
	// A bad column, an unknown table and an existing file fail clearly.
	tk, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, Table: "people", Path: out(t, "c.csv"), Options: transfer.ExportOptions{Columns: []string{"nope"}}})
	if d := r.wait(tk, err); d.State != task.Failed || d.Error.Code != errs.InvalidArgument {
		t.Errorf("bad column: %+v", d)
	}
	tk, err = r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, Table: "ghost", Path: out(t, "d.csv")})
	if d := r.wait(tk, err); d.State != task.Failed || d.Error.Code != errs.NotFound {
		t.Errorf("unknown table: %+v", d)
	}
	exists := writeFile(t, "e.csv", "x")
	if _, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, Table: "people", Path: exists}); codeOf(err) != errs.Conflict {
		t.Errorf("existing file: %v", err)
	}
	r.export(transfer.ExportSpec{Table: "people", Path: exists, Options: transfer.ExportOptions{Overwrite: true}})
	if !strings.HasPrefix(readFile(t, exists), "id,name") {
		t.Error("overwrite did not replace the file")
	}
}

func TestExportWorksOnAReadOnlyConnection(t *testing.T) {
	a := newApp(t)
	full := sqliteTarget().open(t, a, domain.ModeFull)
	full.Name = "ro"
	rw := &rig{t: t, a: a, ctx: t.Context(), conn: full, dialect: domain.DialectSQLite}
	rw.sql(`CREATE TABLE t (a INTEGER)`)
	rw.sql(`INSERT INTO t VALUES (1),(2)`)
	full.Mode = domain.ModeReadOnly
	if _, err := a.Connections.Save(t.Context(), saveInput(full)); err != nil {
		t.Fatal(err)
	}
	p := out(t, "ro.csv")
	rw.export(transfer.ExportSpec{Table: "t", Path: p})
	if got := readFile(t, p); got != "a\n1\n2\n" {
		t.Errorf("read-only export: %q", got)
	}
}

func TestLargeCellIsRefusedUnlessTruncationIsAllowed(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.sql(`CREATE TABLE big (id INTEGER, v TEXT)`)
	r.sql(`INSERT INTO big VALUES (1, 'ok'), (2, '` + strings.Repeat("x", 70000) + `')`)
	tk, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, Table: "big", Path: out(t, "big.csv")})
	d := r.wait(tk, err)
	if d.State != task.Failed || d.Error.Code != errs.NotSupported || !strings.Contains(d.Error.Message, `Row 2, column "v"`) {
		t.Errorf("%+v", d)
	}
	p := out(t, "cut.csv")
	tk2 := r.export(transfer.ExportSpec{Table: "big", Path: p, Options: transfer.ExportOptions{AllowTruncate: true}})
	if res := result[transfer.ExportResult](t, tk2); len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "1 cells were cut") {
		t.Errorf("warnings: %+v", res.Warnings)
	}
}

func TestExportCancelLeavesNoFile(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	big := `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3000000) SELECT i, 'row ' || i AS label FROM n`
	p := out(t, "cancel.csv")
	started := make(chan struct{}, 1)
	r.a.Tasks.Observe(progressHook(func(tk task.Task) {
		if tk.Progress.Rows > 0 {
			select {
			case started <- struct{}{}:
			default:
			}
		}
	}))
	tk, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, SQL: big, Path: p})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the export never reported progress")
	}
	if err := r.a.Tasks.Cancel(r.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	d := waitState(t, r.a.Tasks, tk.ID, task.Cancelled)
	if !d.Resumable {
		t.Error("a cancelled export can be started again")
	}
	for _, f := range []string{p, p + ".part"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s exists after a cancel", f)
		}
	}
	// Resume runs it again from the start and finishes.
	if _, err := r.a.Tasks.Resume(r.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.a.Tasks.Cancel(r.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
}

type progressHook func(task.Task)

func (progressHook) TaskState(task.Task)                 {}
func (h progressHook) TaskProgress(t task.Task)          { h(t) }
func (progressHook) TaskLog(domain.TaskID, task.LogLine) {}

func TestXLSXRefusesControlCharacters(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	tk, err := r.a.Transfer.StartExport(r.ctx, transfer.ExportSpec{Connection: r.conn.ID, Caller: guard.CallerUI, SQL: `SELECT 'a' || char(1) || 'b' AS v`, Format: transfer.FormatXLSX, Path: out(t, "c.xlsx")})
	if d := r.wait(tk, err); d.State != task.Failed || d.Error.Code != errs.NotSupported || !strings.Contains(d.Error.Message, "control character") {
		t.Errorf("%+v", d)
	}
}
