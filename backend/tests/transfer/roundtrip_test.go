package transfer_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/transfer"
)

// typeCol is one column of the round-trip table: a type and the literal stored in it. The lists follow driver/contract/types.go.
type typeCol struct{ name, typ, lit string }

const (
	emoji = "😀 👍🏽 🏳️‍🌈 𝔘𝔫𝔦𝔠𝔬𝔡𝔢"
	rtl   = "שלום עולם مرحبا بالعالم"
	mixed = "a\u200fb\u202ec\u202c d é ñ 日本語 ß"
)

func pgCols() []typeCol {
	return []typeCol{
		{"c_small", "smallint", "-32768"}, {"c_int", "integer", "2147483647"}, {"c_big", "bigint", "9007199254740993"},
		{"c_bigmin", "bigint", "-9223372036854775808"}, {"c_num", "numeric(40,12)", "12345678901234567890123.123456789012"},
		{"c_numz", "numeric(10,4)", "1.5"}, {"c_real", "real", "1.5"}, {"c_dbl", "double precision", "3.141592653589793"},
		{"c_text", "text", "'héllo wörld ñ'"}, {"c_emoji", "text", "'" + emoji + "'"}, {"c_rtl", "text", "'" + rtl + "'"}, {"c_bidi", "text", "'" + mixed + "'"},
		{"c_quotes", "text", `E'it''s \\ "q" , ;'`}, {"c_nl", "text", `E'a\nb\tc\r\nd'`}, {"c_char", "char(5)", "'ab'"},
		{"c_bytes", "bytea", `'\x00ff10'::bytea`}, {"c_true", "boolean", "true"}, {"c_false", "boolean", "false"},
		{"c_date", "date", "'2024-02-29'"}, {"c_time", "time", "'23:59:59.123456'"}, {"c_ts", "timestamp", "'2024-01-05 10:30:00.5'"},
		{"c_tstz", "timestamptz", "'2024-01-05 10:30:00+05:30'"}, {"c_json", "json", `'{"a": [1, 2, {"b": null}], "é": "x"}'`},
		{"c_jsonb", "jsonb", `'{"b": 1, "a": [true]}'`}, {"c_uuid", "uuid", "'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'"},
		{"c_arr", "integer[]", "'{1,2,3}'"}, {"c_tarr", "text[]", `ARRAY['a b','c,d',NULL,'q"x']`}, {"c_range", "int4range", "'[1,5)'"},
		{"c_inet", "inet", "'192.168.0.1/24'"}, {"c_null", "text", "NULL"}, {"c_empty", "text", "''"}, {"c_nul", "text", "'a' || chr(1) || 'b'"},
	}
}

func mysqlCols() []typeCol {
	utf := "varchar(100) CHARACTER SET utf8mb4"
	return []typeCol{
		{"c_tiny", "tinyint", "-128"}, {"c_int", "int", "2147483647"}, {"c_big", "bigint", "9007199254740993"}, {"c_bigmin", "bigint", "-9223372036854775808"},
		{"c_bigu", "bigint unsigned", "18446744073709551615"}, {"c_dec", "decimal(40,12)", "12345678901234567890123.123456789012"},
		{"c_decz", "decimal(10,4)", "1.5"}, {"c_float", "float", "1.5"}, {"c_dbl", "double", "3.141592653589793"},
		{"c_text", utf, "'héllo wörld ñ'"}, {"c_emoji", utf, "'" + emoji + "'"}, {"c_rtl", utf, "'" + rtl + "'"}, {"c_bidi", utf, "'" + mixed + "'"},
		{"c_quotes", utf, `'it\'s \\ "q" , ;'`}, {"c_nl", "text CHARACTER SET utf8mb4", `'a\nb\tc\r\nd'`}, {"c_char", "char(5)", "'ab'"},
		{"c_bytes", "varbinary(16)", "x'00ff10'"}, {"c_date", "date", "'2024-02-29'"}, {"c_time", "time(6)", "'23:59:59.123456'"},
		{"c_dt", "datetime(6)", "'2024-01-05 10:30:00.5'"}, {"c_json", "json", `'{"a": [1, 2, {"b": null}], "é": "x"}'`},
		{"c_enum", "enum('sad','ok','happy')", "'ok'"}, {"c_set", "set('a','b','c')", "'a,c'"}, {"c_null", "text", "NULL"}, {"c_empty", "text", "''"},
		{"c_nul", utf, "CONCAT('a', CHAR(1 USING utf8mb4), 'b')"},
	}
}

func sqliteCols() []typeCol {
	return []typeCol{
		{"c_int", "INTEGER", "9007199254740993"}, {"c_min", "INTEGER", "-9223372036854775808"}, {"c_max", "INTEGER", "9223372036854775807"},
		{"c_real", "REAL", "3.141592653589793"}, {"c_text", "TEXT", "'héllo wörld ñ'"}, {"c_emoji", "TEXT", "'" + emoji + "'"},
		{"c_rtl", "TEXT", "'" + rtl + "'"}, {"c_bidi", "TEXT", "'" + mixed + "'"}, {"c_quotes", "TEXT", `'it''s \ "q" , ;'`},
		{"c_nl", "TEXT", "'a' || char(10) || 'b' || char(9) || 'c' || char(13) || char(10) || 'd'"}, {"c_bytes", "BLOB", "x'00ff10'"},
		{"c_date", "DATE", "'2024-02-29'"}, {"c_dt", "DATETIME", "'2024-01-05 10:30:00.5'"}, {"c_json", "JSON", `'{"a": [1, 2, {"b": null}]}'`},
		{"c_null", "TEXT", "NULL"}, {"c_empty", "TEXT", "''"},
	}
}

func colsFor(d domain.Dialect) []typeCol {
	switch d {
	case domain.DialectPostgres:
		return pgCols()
	case domain.DialectSQLite:
		return sqliteCols()
	}
	return mysqlCols()
}

func ddl(r *rig, table string, cols []typeCol) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (id integer PRIMARY KEY", r.q(table))
	for _, c := range cols {
		fmt.Fprintf(&b, ", %s %s", r.q(c.name), c.typ)
	}
	b.WriteString(")")
	return b.String()
}

func selectAll(r *rig, table string, cols []typeCol) [][]domain.Cell {
	names := []string{r.q("id")}
	for _, c := range cols {
		names = append(names, r.q(c.name))
	}
	return r.cells("SELECT " + strings.Join(names, ", ") + " FROM " + r.q(table) + " ORDER BY id")
}

// sameCells compares two result sets cell by cell (kind and text); it returns the first difference.
func sameCells(want, got [][]domain.Cell, names []string) string {
	if len(want) != len(got) {
		return fmt.Sprintf("%d rows, want %d", len(got), len(want))
	}
	for i := range want {
		for j := range want[i] {
			w, g := want[i][j], got[i][j]
			if w.Kind != g.Kind || (w.String() != g.String() && !sameJSON(w, g)) {
				return fmt.Sprintf("row %d column %s: got %v %q, want %v %q", i+1, names[j], g.Kind, g.String(), w.Kind, w.String())
			}
		}
	}
	return ""
}

func TestRoundTripEveryType(t *testing.T) {
	formats := []transfer.Format{transfer.FormatCSV, transfer.FormatTSV, transfer.FormatJSON, transfer.FormatJSONL, transfer.FormatXLSX}
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeFull)
			cols := colsFor(r.dialect)
			names := []string{"id"}
			for _, c := range cols {
				names = append(names, c.name)
			}
			r.drop("rt_src")
			r.sql(ddl(r, "rt_src", cols))
			var lits, cnames []string
			for _, c := range cols {
				lits = append(lits, c.lit)
				cnames = append(cnames, r.q(c.name))
			}
			r.sql(fmt.Sprintf("INSERT INTO %s (id, %s) VALUES (1, %s), %s", r.q("rt_src"), strings.Join(cnames, ", "), strings.Join(lits, ", "), "("+strings.Join(nullsOf(len(cols)), ", ")+")"))
			want := selectAll(r, "rt_src", cols)
			for _, f := range formats {
				t.Run(string(f), func(t *testing.T) {
					dst := "rt_dst_" + string(f)
					r.drop(dst)
					r.sql(ddl(r, dst, cols))
					p := out(t, "rt."+string(f))
					opts := transfer.ExportOptions{NoSafePrefix: true}
					if f == transfer.FormatXLSX { // a spreadsheet cannot hold control characters; see TestXLSXRefusesControlCharacters
						opts.Columns = without(names[1:], "c_nul")
						opts.Columns = append([]string{"id"}, opts.Columns...)
					}
					r.export(transfer.ExportSpec{Table: "rt_src", Format: f, Path: p, Options: opts})
					tk := r.imp(transfer.ImportSpec{Table: dst, Path: p})
					res := result[transfer.ImportResult](t, tk)
					if res.Rows != 2 || res.Written != 2 || res.Bad != 0 {
						t.Fatalf("import: %+v", res)
					}
					got := selectAll(r, dst, cols)
					diff := sameCells(want, got, names)
					if f == transfer.FormatXLSX && diff != "" {
						// A spreadsheet has no NULL: NULL and '' come back the same, so those two columns are compared apart.
						t.Logf("xlsx: %s", diff)
						diff = sameExcept(want, got, names, "c_null", "c_empty", "c_nul")
					}
					if diff != "" {
						t.Error(diff)
					}
				})
			}
			t.Run("sql script", func(t *testing.T) {
				dst := "rt_dst_sql"
				r.drop(dst)
				r.sql(ddl(r, dst, cols))
				p := out(t, "rt.sql")
				r.export(transfer.ExportSpec{Table: "rt_src", Format: transfer.FormatSQL, Path: p, Options: transfer.ExportOptions{TargetTable: dst, BatchSize: 1}})
				r.imp(transfer.ImportSpec{Table: "", Path: p, Format: transfer.FormatSQL})
				if d := sameCells(want, selectAll(r, dst, cols), names); d != "" {
					t.Error(d)
				}
			})
		})
	}
}

func nullsOf(n int) []string {
	out := make([]string, n+1)
	out[0] = "2"
	for i := 1; i <= n; i++ {
		out[i] = "NULL"
	}
	return out
}

func sameExcept(want, got [][]domain.Cell, names []string, skip ...string) string {
	drop := map[string]bool{}
	for _, s := range skip {
		drop[s] = true
	}
	var keepW, keepG [][]domain.Cell
	var keepN []string
	for j, n := range names {
		if !drop[n] {
			keepN = append(keepN, n)
		}
		_ = j
	}
	for i := range want {
		var w, g []domain.Cell
		for j, n := range names {
			if !drop[n] {
				w, g = append(w, want[i][j]), append(g, got[i][j])
			}
		}
		keepW, keepG = append(keepW, w), append(keepG, g)
	}
	return sameCells(keepW, keepG, keepN)
}

// sameJSON accepts JSON text that differs only in spacing (the JSON formats write it compact).
func sameJSON(a, b domain.Cell) bool {
	if a.Kind != domain.CellJSON {
		return false
	}
	var x, y any
	return json.Unmarshal([]byte(a.String()), &x) == nil && json.Unmarshal([]byte(b.String()), &y) == nil && reflect.DeepEqual(x, y)
}

func without(list []string, drop string) []string {
	var out []string
	for _, s := range list {
		if s != drop {
			out = append(out, s)
		}
	}
	return out
}
