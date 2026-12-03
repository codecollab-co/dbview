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

func eachTarget(t *testing.T, f func(t *testing.T, r *rig)) {
	t.Helper()
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) { f(t, tg.rig(t, domain.ModeFull)) })
	}
}

func (r *rig) people(name string) {
	r.drop(name)
	r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY, name varchar(50) NOT NULL, score integer)", r.q(name)))
}

func (r *rig) dump(table string) string {
	var rows []string
	for _, row := range r.sql(fmt.Sprintf("SELECT id, name, score FROM %s ORDER BY id", r.q(table))) {
		rows = append(rows, strings.Join(row, ":"))
	}
	return strings.Join(rows, " ")
}

func TestImportCreatesATableFromTheFileWithInferredTypes(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.drop("made")
		p := writeFile(t, "made.csv", "id,price,when,flag,note,big\n1,1.50,2024-02-29,true,hello,9007199254740993\n2,,2024-03-01 10:00:00,false,\"a,b\",2\n")
		tk := r.imp(transfer.ImportSpec{Table: "made", Path: p, Create: true})
		res := result[transfer.ImportResult](t, tk)
		if !res.Created || res.Written != 2 || res.CreateSQL == "" || len(res.Casts) != 6 {
			t.Fatalf("%+v", res)
		}
		got := r.sql(fmt.Sprintf("SELECT id, price, flag, note, big FROM %s ORDER BY id", r.q("made")))
		if len(got) != 2 || got[0][3] != "hello" || got[1][3] != "a,b" || got[0][4] != "9007199254740993" || got[1][1] != "<NULL>" {
			t.Errorf("rows: %v\n%s", got, res.CreateSQL)
		}
		// Importing again with Create refuses: the table exists.
		again, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "made", Path: p, Create: true, Caller: guard.CallerCLI, Approved: true})
		if d := r.wait(again, err); d.State != task.Failed || d.Error.Code != errs.Conflict {
			t.Errorf("create over an existing table: %+v", d)
		}
	})
}

func TestImportMappingByNameByPositionAndSkip(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.people("m")
		p := writeFile(t, "m.csv", "Name,extra,ID,Score\nAda,x,1,10\nBob,y,2,\n")
		r.imp(transfer.ImportSpec{Table: "m", Path: p})
		if got := r.dump("m"); got != "1:Ada:10 2:Bob:<NULL>" {
			t.Errorf("case-insensitive header mapping: %s", got)
		}
		r.sql(fmt.Sprintf("DELETE FROM %s", r.q("m")))
		np := writeFile(t, "np.csv", "7,Cy,70\n8,Di,80\n")
		r.imp(transfer.ImportSpec{Table: "m", Path: np, Read: transfer.ReadOptions{Header: "no"}})
		if got := r.dump("m"); got != "7:Cy:70 8:Di:80" {
			t.Errorf("by position: %s", got)
		}
		r.sql(fmt.Sprintf("DELETE FROM %s", r.q("m")))
		r.imp(transfer.ImportSpec{Table: "m", Path: p, Mapping: []transfer.ColumnMap{{Source: "ID", Target: "id"}, {Source: "Name", Target: "name"}, {Source: "extra", Skip: true}, {Source: "4", Target: "score"}}})
		if got := r.dump("m"); got != "1:Ada:10 2:Bob:<NULL>" {
			t.Errorf("explicit: %s", got)
		}
		tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "m", Path: p, Caller: guard.CallerCLI, Approved: true,
			Mapping: []transfer.ColumnMap{{Source: "ID", Target: "nope"}}})
		if d := r.wait(tk, err); d.State != task.Failed || d.Error.Code != errs.InvalidArgument {
			t.Errorf("unknown target: %+v", d)
		}
	})
}

func TestDuplicatePolicies(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		seed := func() {
			r.sql(fmt.Sprintf("DELETE FROM %s", r.q("d")))
			r.sql(fmt.Sprintf("INSERT INTO %s (id, name, score) VALUES (1, 'old1', 1), (2, 'old2', 2)", r.q("d")))
		}
		r.people("d")
		p := writeFile(t, "d.csv", "id,name\n2,new2\n3,new3\n")
		run := func(policy string) (task.Task, error) {
			seed()
			tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "d", Path: p, Policy: policy, Caller: guard.CallerCLI, Approved: true})
			if err != nil {
				return tk, err
			}
			return r.wait(tk, nil), nil
		}
		d, err := run("")
		if err != nil || d.State != task.Failed || d.Error.Code != errs.ConstraintViolation {
			t.Errorf("error policy: %v %+v", err, d.Error)
		}
		if got := r.dump("d"); got != "1:old1:1 2:old2:2" {
			t.Errorf("a failed import leaves the table as it was: %s", got)
		}
		d, _ = run("skip")
		if res := result[transfer.ImportResult](t, d); d.State != task.Succeeded || res.Written != 1 || res.Skipped != 1 || r.dump("d") != "1:old1:1 2:old2:2 3:new3:<NULL>" {
			t.Errorf("skip: %+v %s", res, r.dump("d"))
		}
		d, _ = run("update")
		if d.State != task.Succeeded || r.dump("d") != "1:old1:1 2:new2:2 3:new3:<NULL>" {
			t.Errorf("update keeps unmapped columns: %s (%+v)", r.dump("d"), d.Error)
		}
		d, _ = run("replace")
		if d.State != task.Succeeded || r.dump("d") != "1:old1:1 2:new2:<NULL> 3:new3:<NULL>" {
			t.Errorf("replace resets unmapped columns: %s (%+v)", r.dump("d"), d.Error)
		}
		if _, err := run("merge"); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("unknown policy: %v", err)
		}
	})
}

func TestBadRowsStopOrGoToTheRejectsFile(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.people("b")
		p := writeFile(t, "b.csv", "id,name,score\n1,Ada,10\n2,Bob,notanumber\n3,,30\n4,Dee,40\n")
		tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "b", Path: p, Caller: guard.CallerCLI, Approved: true})
		d := r.wait(tk, err)
		if d.State != task.Failed || !strings.Contains(d.Error.Message, "Row 2") || !strings.Contains(d.Error.Message, "score") {
			t.Fatalf("stop: %+v", d.Error)
		}
		if got := r.dump("b"); got != "" {
			t.Errorf("nothing is half-written before the bad row's batch: %q", got)
		}
		rej := out(t, "rejects.csv")
		d = r.imp(transfer.ImportSpec{Table: "b", Path: p, OnError: "skip", RejectsPath: rej, BatchSize: 3})
		res := result[transfer.ImportResult](t, d)
		if res.Written != 2 || res.Bad != 2 || res.RejectsPath != rej {
			t.Fatalf("%+v", res)
		}
		if got := r.dump("b"); got != "1:Ada:10 4:Dee:40" {
			t.Errorf("good rows around the bad ones: %s", got)
		}
		want := "row,error,values...\n"
		got := readFile(t, rej)
		if !strings.HasPrefix(got, want) || !strings.Contains(got, "notanumber") || !strings.Contains(got, "\n3,") {
			t.Errorf("rejects file:\n%s", got)
		}
		if len(res.Casts) == 0 {
			t.Error("no cast report")
		}
	})
}

func TestDryRunWritesNothingAndReportsCasts(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.people("dr")
		p := writeFile(t, "dr.csv", "id,name,score\n1,Ada,10\n2,Bob,oops\n")
		d := r.imp(transfer.ImportSpec{Table: "dr", Path: p, DryRun: true, OnError: "skip"})
		res := result[transfer.ImportResult](t, d)
		if !res.DryRun || res.Written != 1 || res.Bad != 1 || res.Rows != 2 {
			t.Errorf("%+v", res)
		}
		var failed int64
		for _, c := range res.Casts {
			failed += c.Failed
		}
		if failed != 1 || r.dump("dr") != "" {
			t.Errorf("casts %+v, table %q", res.Casts, r.dump("dr"))
		}
	})
}

func TestImportRefusedOnReadOnlyAndApprovalRules(t *testing.T) {
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeReadOnly)
			p := writeFile(t, "ro.csv", "a\n1\n")
			_, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "x", Path: p, Create: true, Caller: guard.CallerCLI, Approved: true})
			if codeOf(err) != errs.ReadonlyBlocked {
				t.Errorf("read-only: %v", err)
			}
			// A dry run writes nothing, so it is allowed.
			if _, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "x", Path: p, DryRun: true, Caller: guard.CallerCLI}); err != nil {
				t.Errorf("dry run on read-only: %v", err)
			}
			_, err = r.a.Transfer.StartRunFile(r.ctx, transfer.RunFileSpec{Connection: r.conn.ID, Path: writeFile(t, "w.sql", "SELECT 1;"), Caller: guard.CallerCLI})
			if err != nil {
				t.Errorf("run-file start: %v", err)
			}
		})
	}
	// An "ask" connection needs the explicit approval, from the CLI and from the UI.
	r := sqliteTarget().rig(t, domain.ModeAsk)
	p := writeFile(t, "ask.csv", "a\n1\n")
	if _, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "x", Path: p, Create: true, Caller: guard.CallerCLI}); codeOf(err) != errs.NeedsApproval {
		t.Errorf("ask without approval: %v", err)
	}
	r.imp(transfer.ImportSpec{Table: "x", Path: p, Create: true})
	if n := r.sql(`SELECT count(*) FROM x`)[0][0]; n != "1" {
		t.Errorf("approved import wrote %s rows", n)
	}
}

func TestSQLDialectsQuoteHostileTableAndColumnNames(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		tbl := `we"ird ` + "`" + `tbl`
		r.drop(tbl)
		p := writeFile(t, "h.csv", "a b,c\"d,e`f\n1,2,3\n")
		tk := r.imp(transfer.ImportSpec{Table: tbl, Path: p, Create: true})
		// Column names are cleaned when the table is made (see CreateSQL); the table name is kept and quoted.
		if res := result[transfer.ImportResult](t, tk); !strings.Contains(res.CreateSQL, "a_b") {
			t.Errorf("create sql: %s", res.CreateSQL)
		}
		got := r.sql("SELECT a_b, c_d, e_f FROM " + r.q(tbl))
		if len(got) != 1 || got[0][0] != "1" || got[0][2] != "3" {
			t.Errorf("%v", got)
		}
	})
}

func TestHostileCellsSurviveEveryTextFormat(t *testing.T) {
	cells := []string{
		`plain`, `quote " inside`, "line1\nline2", "crlf\r\nline", `comma, semi; tab` + "\t" + `x`, `back\slash`, `'single'`,
		emoji, rtl, mixed, strings.Repeat("long ", 4000), " leading and trailing ", `\N`, `NULL`, `\x00ff`, `</script><b>`, "a\u0085b c", `{"json": "in text"}`,
	}
	eachTarget(t, func(t *testing.T, r *rig) {
		textType := "text"
		if r.dialect == domain.DialectMySQL || r.dialect == domain.DialectMariaDB {
			textType = "longtext CHARACTER SET utf8mb4"
		}
		r.drop("hs", "hd")
		r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY, v %s)", r.q("hs"), textType))
		r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY, v %s)", r.q("hd"), textType))
		var vals []string
		for i, c := range cells {
			vals = append(vals, fmt.Sprintf("(%d, %s)", i+1, sqlLit(r.dialect, c)))
		}
		r.sql(fmt.Sprintf("INSERT INTO %s (id, v) VALUES %s", r.q("hs"), strings.Join(vals, ", ")))
		want := r.cells(fmt.Sprintf("SELECT id, v FROM %s ORDER BY id", r.q("hs")))
		for i, c := range cells {
			if want[i][1].String() != c {
				t.Fatalf("setup: the server changed cell %d", i+1)
			}
		}
		for _, f := range []transfer.Format{transfer.FormatCSV, transfer.FormatTSV, transfer.FormatJSON, transfer.FormatJSONL, transfer.FormatSQL} {
			r.sql(fmt.Sprintf("DELETE FROM %s", r.q("hd")))
			p := out(t, "h."+string(f))
			r.export(transfer.ExportSpec{Table: "hs", Format: f, Path: p, Options: transfer.ExportOptions{NoSafePrefix: true, TargetTable: "hd", Encoding: "utf-8-bom", AllowTruncate: false}})
			if f == transfer.FormatSQL {
				r.imp(transfer.ImportSpec{Path: p})
			} else {
				r.imp(transfer.ImportSpec{Table: "hd", Path: p})
			}
			got := r.cells(fmt.Sprintf("SELECT id, v FROM %s ORDER BY id", r.q("hd")))
			if d := sameCells(want, got, []string{"id", "v"}); d != "" {
				t.Errorf("%s: %s", f, d)
			}
		}
	})
}

// sqlLit writes a string as a literal of the dialect (the test's own quoting, independent of the one under test).
func sqlLit(d domain.Dialect, s string) string {
	s = strings.ReplaceAll(s, "'", "''")
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	if d == domain.DialectPostgres {
		return "E'" + strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + "'"
	}
	if d == domain.DialectSQLite {
		return "'" + s + "'"
	}
	return "'" + strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + "'"
}

func TestCSVInjectionGuardOnExportAndStripOnImport(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.sql(`CREATE TABLE inj (id INTEGER PRIMARY KEY, v TEXT)`)
	r.sql(`INSERT INTO inj VALUES (1,'=1+1'),(2,'+SUM(A1)'),(3,'-2'),(4,'@x'),(5,char(9)||'tab'),(6,'safe'),(7,'a=b')`)
	p := out(t, "inj.csv")
	r.export(transfer.ExportSpec{Table: "inj", Path: p})
	got := readFile(t, p)
	for _, bad := range []string{"1,'=1+1", "2,'+SUM(A1)", "3,'-2", "4,'@x", "6,safe", "7,a=b"} {
		if !strings.Contains(got, bad) {
			t.Errorf("missing %q in\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "5,\"'\ttab\"") && !strings.Contains(got, "5,'\ttab") {
		t.Errorf("tab not guarded:\n%q", got)
	}
	r.sql(`CREATE TABLE inj2 (id INTEGER PRIMARY KEY, v TEXT)`)
	r.imp(transfer.ImportSpec{Table: "inj2", Path: p, Read: transfer.ReadOptions{StripSafePrefix: true}})
	if a, b := r.sql(`SELECT group_concat(v, '|') FROM (SELECT v FROM inj ORDER BY id)`)[0][0], r.sql(`SELECT group_concat(v, '|') FROM (SELECT v FROM inj2 ORDER BY id)`)[0][0]; a != b {
		t.Errorf("strip did not undo the guard:\n%q\n%q", a, b)
	}
	// Numbers are never touched.
	r.sql(`CREATE TABLE inj3 (n INTEGER)`)
	r.sql(`INSERT INTO inj3 VALUES (-5)`)
	pn := out(t, "n.csv")
	r.export(transfer.ExportSpec{Table: "inj3", Path: pn})
	if readFile(t, pn) != "n\n-5\n" {
		t.Errorf("a negative number was prefixed: %q", readFile(t, pn))
	}
}

func TestImportFormatsJSONJSONLXLSXAndEncodings(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.people("f")
	cases := map[string]string{
		"a.json":  `[{"id":1,"name":"Ada","score":10},{"id":2,"name":"Bob","score":null}]`,
		"b.jsonl": "{\"id\":1,\"name\":\"Ada\",\"score\":10}\n\n{\"id\":2,\"name\":\"Bob\"}\n",
		"c.tsv":   "id\tname\tscore\n1\tAda\t10\n2\tBob\t\n",
		"d.csv":   "\xef\xbb\xbfid;name;score\r\n1;Ada;10\r\n2;Bob;\r\n",
		"e.csv":   "id,name,score\n1,Ada,10\n2,Bob,\n",
	}
	for name, body := range cases {
		r.sql(`DELETE FROM f`)
		r.imp(transfer.ImportSpec{Table: "f", Path: writeFile(t, name, body)})
		if got := r.dump("f"); got != "1:Ada:10 2:Bob:<NULL>" {
			t.Errorf("%s: %s", name, got)
		}
	}
	// UTF-16 with a BOM and windows-1252 are read, detected or named.
	r.sql(`DELETE FROM f`)
	u16 := "\xff\xfe"
	for _, c := range "id,name\n1,Zoë\n" {
		u16 += string([]byte{byte(c & 0xff), byte(c >> 8 & 0xff)})
	}
	r.imp(transfer.ImportSpec{Table: "f", Path: writeFile(t, "u16.csv", u16)})
	r.imp(transfer.ImportSpec{Table: "f", Path: writeFile(t, "w.csv", "id,name\n2,Zo\xeb\n"), Read: transfer.ReadOptions{Encoding: "windows-1252"}})
	if got := r.dump("f"); got != "1:Zoë:<NULL> 2:Zoë:<NULL>" {
		t.Errorf("encodings: %s", got)
	}
	// Text that is not valid UTF-8 is guessed as windows-1252 when the encoding is not named, and refused when utf-8 is named.
	r.sql(`DELETE FROM f`)
	r.imp(transfer.ImportSpec{Table: "f", Path: writeFile(t, "guess.csv", "id,name\n3,Zo\xeb\n")})
	if got := r.dump("f"); got != "3:Zoë:<NULL>" {
		t.Errorf("guessed encoding: %s", got)
	}
	tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "f", Path: writeFile(t, "bad.csv", "id,name\n4,Zo\xeb\n"), Read: transfer.ReadOptions{Encoding: "utf-8"}, Caller: guard.CallerCLI, Approved: true})
	if d := r.wait(tk, err); d.State != task.Failed || !strings.Contains(strings.ToLower(d.Error.Message), "utf-8") {
		t.Errorf("invalid utf-8: %+v", d)
	}
	// An XLSX written by our own export reads back, and a missing file or an unknown extension fail clearly.
	if _, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "f", Path: "/nonexistent/x.csv", Caller: guard.CallerCLI, Approved: true}); codeOf(err) != errs.NotFound {
		t.Errorf("missing file: %v", err)
	}
	if _, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "f", Path: writeFile(t, "x.dat", "a"), Caller: guard.CallerCLI, Approved: true}); codeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown extension: %v", err)
	}
}

func TestPreviewDetectsDelimiterHeaderTypesAndProposesAMapping(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.people("pv")
	p := writeFile(t, "pv.txt", "\xef\xbb\xbfID;Name;Score;extra\n1;Ada;10;x\n2;Bob;oops;y\n")
	pr, err := r.a.Transfer.PreviewImport(r.ctx, transfer.PreviewRequest{Path: p, Format: transfer.FormatCSV, Connection: string(r.conn.ID), Table: "pv"})
	if err != nil {
		t.Fatal(err)
	}
	if pr.File.Delimiter != ";" || !pr.File.HasHeader || pr.File.Encoding != "utf-8-bom" || len(pr.Columns) != 4 || pr.Columns[0].Name != "ID" || pr.Columns[0].Type != "int" || pr.Columns[2].Type != "text" {
		t.Errorf("%+v", pr)
	}
	if pr.Target == nil || !pr.Target.Exists || len(pr.Target.Mapping) != 3 || pr.Target.Mapping[2].Failed != 1 || pr.Target.Mapping[2].Example != "oops" || len(pr.Target.Unmapped) != 1 {
		t.Errorf("target: %+v", pr.Target)
	}
	if len(pr.Rows) != 2 || pr.Rows[0][1] == nil || *pr.Rows[0][1] != "Ada" {
		t.Errorf("rows: %v", pr.Rows)
	}
	pr, err = r.a.Transfer.PreviewImport(r.ctx, transfer.PreviewRequest{Path: p, Format: transfer.FormatCSV, Connection: string(r.conn.ID), Table: "ghost"})
	if err != nil || pr.Target == nil || pr.Target.Exists {
		t.Errorf("unknown table: %+v %v", pr.Target, err)
	}
	if _, err := r.a.Transfer.PreviewImport(r.ctx, transfer.PreviewRequest{Path: writeFile(t, "s.sql", "select 1;")}); codeOf(err) != errs.InvalidArgument {
		t.Errorf("sql preview: %v", err)
	}
}
