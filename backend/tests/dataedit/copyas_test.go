package dataedit_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

var (
	pgT     = domain.ObjectRef{Schema: "public", Name: "orders", Kind: domain.KindTable}
	copyCol = []string{"id", "name", "note", "raw"}
	copyRow = func() []domain.Row {
		return []domain.Row{
			{domain.Int(1), domain.Text("it's"), domain.Null(), domain.Cell{Kind: domain.CellBytes, Text: `\x00ff`}},
			{domain.Int(2), domain.Text(""), domain.Text(`a\b`), domain.Null()},
		}
	}
)

func copyOf(t *testing.T, f dataedit.Format, d domain.Dialect, key ...string) string {
	t.Helper()
	out, err := dataedit.CopyAs(dataedit.CopyRequest{Format: f, Dialect: d, Table: pgT, Columns: copyCol, Rows: copyRow(), KeyColumns: key})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCopyAsInsertPerDialect(t *testing.T) {
	got := copyOf(t, dataedit.FormatInsert, domain.DialectPostgres)
	want := `INSERT INTO "public"."orders" ("id", "name", "note", "raw") VALUES (1, 'it''s', NULL, '\x00ff'::bytea);` + "\n" +
		`INSERT INTO "public"."orders" ("id", "name", "note", "raw") VALUES (2, '', E'a\\b', NULL);`
	if got != want {
		t.Errorf("postgres:\n%s", got)
	}
	got = copyOf(t, dataedit.FormatInsert, domain.DialectMySQL)
	want = "INSERT INTO `public`.`orders` (`id`, `name`, `note`, `raw`) VALUES (1, 'it''s', NULL, X'00ff');\n" +
		"INSERT INTO `public`.`orders` (`id`, `name`, `note`, `raw`) VALUES (2, '', 'a\\\\b', NULL);"
	if got != want {
		t.Errorf("mysql (a backslash is doubled):\n%s", got)
	}
	got = copyOf(t, dataedit.FormatInsert, domain.DialectSQLite)
	if !strings.Contains(got, `VALUES (2, '', 'a\b', NULL);`) || !strings.Contains(got, "X'00ff'") {
		t.Errorf("sqlite:\n%s", got)
	}
}

func TestCopyAsUpdateDeleteInAndValues(t *testing.T) {
	pg := domain.DialectPostgres
	if got := copyOf(t, dataedit.FormatUpdate, pg, "id"); !strings.HasPrefix(got, `UPDATE "public"."orders" SET "name" = 'it''s', "note" = NULL, "raw" = '\x00ff'::bytea WHERE "id" = 1;`) {
		t.Errorf("update:\n%s", got)
	}
	if got := copyOf(t, dataedit.FormatDelete, pg, "id", "note"); !strings.Contains(got, `WHERE "id" = 1 AND "note" IS NULL;`) {
		t.Errorf("delete treats NULL with IS NULL:\n%s", got)
	}
	if got := copyOf(t, dataedit.FormatIn, pg, "name"); got != `"name" IN ('it''s', '')` {
		t.Errorf("in: %s", got)
	}
	if got := copyOf(t, dataedit.FormatValues, pg); !strings.HasPrefix(got, "VALUES\n  (1, 'it''s', NULL, ") {
		t.Errorf("values: %s", got)
	}
	if got := copyOf(t, dataedit.FormatValues, domain.DialectMySQL); !strings.Contains(got, "  ROW(1,") {
		t.Errorf("mysql values need ROW: %s", got)
	}
	_, err := dataedit.CopyAs(dataedit.CopyRequest{Format: dataedit.FormatUpdate, Dialect: pg, Table: pgT, Columns: copyCol, Rows: copyRow()})
	if errs.CodeOf(err) != errs.NoPrimaryKey {
		t.Errorf("update without key: %v", err)
	}
}

func TestCopyAsTextFormatsKeepNullApartFromEmpty(t *testing.T) {
	pg := domain.DialectPostgres
	csv := copyOf(t, dataedit.FormatCSV, pg)
	if csv != "id,name,note,raw\n1,it's,,\\x00ff\n2,\"\",a\\b," {
		t.Errorf("csv:\n%q", csv)
	}
	if tsv := copyOf(t, dataedit.FormatTSV, pg); tsv != "id\tname\tnote\traw\n1\tit's\t\\N\t\\\\x00ff\n2\t\ta\\\\b\t\\N" {
		t.Errorf("tsv:\n%q", tsv)
	}
	if md := copyOf(t, dataedit.FormatMarkdown, pg); !strings.HasPrefix(md, "| id | name | note | raw |\n| --- | --- | --- | --- |\n| 1 | it's | NULL |") {
		t.Errorf("markdown:\n%s", md)
	}
	js := copyOf(t, dataedit.FormatJSON, pg)
	if !strings.Contains(js, `{"id": 1, "name": "it's", "note": null, "raw": "\\x00ff"}`) || !strings.Contains(js, `"name": ""`) {
		t.Errorf("json:\n%s", js)
	}
	big, _ := dataedit.CopyAs(dataedit.CopyRequest{Format: dataedit.FormatJSON, Dialect: pg, Columns: []string{"n", "f", "j"},
		Rows: []domain.Row{{domain.Int(9007199254740993), domain.Float(math.NaN()), {Kind: domain.CellJSON, Text: `{"a":[1]}`}}}})
	if !strings.Contains(big, `"n": "9007199254740993"`) || !strings.Contains(big, `"f": "NaN"`) || !strings.Contains(big, `"j": {"a":[1]}`) {
		t.Errorf("exact numbers stay exact, JSON stays JSON:\n%s", big)
	}
	md, _ := dataedit.CopyAs(dataedit.CopyRequest{Format: dataedit.FormatMarkdown, Dialect: pg, Columns: []string{"a|b"}, Rows: []domain.Row{{domain.Text("x|y\nz")}}})
	if md != "| a\\|b |\n| --- |\n| x\\|y<br>z |" {
		t.Errorf("markdown escapes pipes and newlines: %q", md)
	}
}

func TestCopyAsRefusesBadInput(t *testing.T) {
	pg := domain.DialectPostgres
	cut := domain.Text("x")
	cut.Truncated = true
	for name, req := range map[string]dataedit.CopyRequest{
		"truncated":    {Format: dataedit.FormatCSV, Dialect: pg, Columns: []string{"a"}, Rows: []domain.Row{{cut}}},
		"ragged":       {Format: dataedit.FormatCSV, Dialect: pg, Columns: []string{"a", "b"}, Rows: []domain.Row{{domain.Int(1)}}},
		"no columns":   {Format: dataedit.FormatCSV, Dialect: pg},
		"unknown":      {Format: "xml", Dialect: pg, Columns: []string{"a"}},
		"no table":     {Format: dataedit.FormatInsert, Dialect: pg, Columns: []string{"a"}},
		"unknown key":  {Format: dataedit.FormatDelete, Dialect: pg, Table: pgT, Columns: []string{"a"}, KeyColumns: []string{"zz"}},
		"only NULL in": {Format: dataedit.FormatIn, Dialect: pg, Columns: []string{"a"}, Rows: []domain.Row{{domain.Null()}}},
	} {
		if _, err := dataedit.CopyAs(req); errs.CodeOf(err) != errs.InvalidArgument && errs.CodeOf(err) != errs.NoPrimaryKey {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The text copy as INSERT must store exactly what the grid showed, on every database.
func TestCopiedInsertStoresTheSameValuesLive(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		src := b.items(t, "de_copy_src")
		dst := b.items(t, "de_copy_dst")
		nasty := "it's \"q\" \\ back\\slash 😀 \u202eevil\u202c\nline2\ttab"
		set := vals("id", 1, "name", nasty, "note", "", "qty", 5, "big", "9007199254740993", "dbl", 0.1, "data", `\x00ff10`, "doc", `{"k": "it's"}`)
		set2 := vals("id", 2, "name", "two", "note", nil)
		info := open(t, b, domain.ModeFull, src)
		mustStage(t, info.ID, dataedit.Change{Op: dataedit.OpInsert, Set: set}, dataedit.Change{Op: dataedit.OpInsert, Set: set2})
		commit(t, info.ID)

		cols := []string{"id", "name", "note", "qty", "big", "dbl", "data", "doc"}
		read := func(tbl string) []domain.Row {
			return b.q(t, "SELECT "+strings.Join(quoteAll(b, cols), ", ")+" FROM "+b.id(tbl)+" ORDER BY id")
		}
		rows := read(src)
		text, err := dataedit.CopyAs(dataedit.CopyRequest{Format: dataedit.FormatInsert, Dialect: b.dialect, Table: domain.ObjectRef{Name: dst}, Columns: cols, Rows: rows})
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range strings.Split(text, ";\n") {
			b.exec(t, strings.TrimSuffix(stmt, ";"))
		}
		got := read(dst)
		for i := range rows {
			for j := range cols {
				if rows[i][j].Kind != got[i][j].Kind || rows[i][j].String() != got[i][j].String() {
					t.Errorf("row %d column %s: %+v became %+v", i+1, cols[j], rows[i][j], got[i][j])
				}
			}
		}
		_ = context.Background
	})
}

func quoteAll(b *backend, names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = b.id(n)
	}
	return out
}
