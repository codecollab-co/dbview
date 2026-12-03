package dataedit_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func TestResolveSourceTable(t *testing.T) {
	pg, my := domain.DialectPostgres, domain.DialectMySQL
	ok := []struct {
		d    domain.Dialect
		sql  string
		want domain.ObjectRef
	}{
		{pg, "select * from Orders", domain.ObjectRef{Name: "orders", Kind: domain.KindTable}},
		{pg, `SELECT id, name FROM "Sales"."Odd ""Name""" o WHERE o.id > 3 ORDER BY id LIMIT 10;`, domain.ObjectRef{Schema: "Sales", Name: `Odd "Name"`, Kind: domain.KindTable}},
		{my, "select * from `my db`.t as x where a = 'from y' -- from z", domain.ObjectRef{Schema: "my db", Name: "t", Kind: domain.KindTable}},
		{pg, "/* from nothing */ SELECT (SELECT 1) AS x, t.a FROM public.t", domain.ObjectRef{Schema: "public", Name: "t", Kind: domain.KindTable}},
		{domain.DialectSQLite, "SELECT * FROM t FOR UPDATE", domain.ObjectRef{Name: "t", Kind: domain.KindTable}},
	}
	for _, c := range ok {
		got, err := dataedit.ResolveSourceTable(c.d, c.sql)
		if err != nil || got != c.want {
			t.Errorf("%q: %+v %v", c.sql, got, err)
		}
	}
	for _, sql := range []string{
		"select * from a join b on a.id = b.id", "select * from a, b", "select count(*) from a", "select a from t group by a",
		"select distinct a from t", "select * from a union select * from b", "select * from (select 1) x", "update t set a = 1",
		"with x as (select 1) select * from t", "select 1", "select * from t; select * from u", "", "select * from t t2 t3",
		"select * from a.b.c", "select max(a) from t",
	} {
		if _, err := dataedit.ResolveSourceTable(pg, sql); errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("%q should be refused, got %v", sql, err)
		}
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestCoerceByColumnType(t *testing.T) {
	pg, my, lite := domain.DialectPostgres, domain.DialectMySQL, domain.DialectSQLite
	good := []struct {
		d    domain.Dialect
		typ  string
		in   string
		kind domain.CellKind
		text string
	}{
		{pg, "bigint", `9007199254740993`, domain.CellInt, "9007199254740993"},
		{pg, "bigint", `"-5"`, domain.CellInt, "-5"},
		{my, "bigint unsigned", `18446744073709551615`, domain.CellDecimal, "18446744073709551615"},
		{my, "tinyint(1)", `true`, domain.CellInt, "1"},
		{pg, "numeric(12,2)", `12.50`, domain.CellDecimal, "12.50"},
		{pg, "numeric", `"NaN"`, domain.CellDecimal, "NaN"},
		{pg, "boolean", `"yes"`, domain.CellBool, "true"},
		{pg, "double precision", `"-Infinity"`, domain.CellFloat, "-Inf"},
		{pg, "jsonb", `{"a": 1}`, domain.CellJSON, `{"a":1}`},
		{pg, "json", `"[1, 2]"`, domain.CellJSON, `[1, 2]`},
		{pg, "bytea", `"\\x00FF"`, domain.CellBytes, `\x00ff`},
		{pg, "text[]", `["a b", null, "q\"x", ["n"]]`, domain.CellOther, `{"a b",NULL,"q\"x",{"n"}}`},
		{pg, "integer[]", `"{1,2}"`, domain.CellOther, `{1,2}`},
		{pg, "timestamp with time zone", `"2024-01-05 10:30:00+05:30"`, domain.CellTime, "2024-01-05 10:30:00+05:30"},
		{pg, "text", `""`, domain.CellText, ""},
		{pg, "text", `12`, domain.CellText, "12"},
		{pg, "point", `"(1,2)"`, domain.CellText, "(1,2)"},
		{pg, "int4range", `"[1,5)"`, domain.CellText, "[1,5)"},
		{my, "enum('print','x')", `"print"`, domain.CellText, "print"},
		{lite, "INTEGER", `7`, domain.CellInt, "7"},
		{lite, "NUMERIC", `"not a number"`, domain.CellText, "not a number"},
		{lite, "", `"anything"`, domain.CellDecimal, "anything"},
	}
	for _, c := range good {
		got, _, err := dataedit.Coerce(c.d, "c", c.typ, raw(c.in))
		if c.typ == "" || c.d == lite && c.typ == "" {
			continue // an untyped SQLite column keeps whatever is given; covered by the live tests
		}
		if err != nil || got.Kind != c.kind || (c.kind == domain.CellFloat && !math.IsInf(got.Float, -1)) || (c.kind != domain.CellFloat && got.String() != c.text) {
			t.Errorf("%s %s %s: %+v %v", c.d, c.typ, c.in, got, err)
		}
	}
	if got, _, _ := dataedit.Coerce(pg, "c", "text", raw(`null`)); got.Kind != domain.CellNull {
		t.Errorf("null is NULL, not an empty string: %+v", got)
	}
	if _, dflt, err := dataedit.Coerce(pg, "c", "text", raw(`{"$default": true}`)); err != nil || !dflt {
		t.Errorf("default: %v %v", dflt, err)
	}
	for _, c := range []struct{ typ, in string }{
		{"integer", `1.5`}, {"integer", `"1e3"`}, {"integer", `"x"`}, {"integer", `[1]`}, {"boolean", `"maybe"`}, {"numeric", `"1,5"`},
		{"double precision", `"abc"`}, {"jsonb", `"{bad"`}, {"bytea", `"ff"`}, {"bytea", `"\\xZZ"`}, {"timestamp", `5`}, {"integer[]", `[{}]`}, {"integer[]", `5`},
	} {
		if _, _, err := dataedit.Coerce(pg, "c", c.typ, raw(c.in)); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s %s should be refused: %v", c.typ, c.in, err)
		}
	}
	if _, _, err := dataedit.Coerce(pg, "c", "integer", raw(`{nope`)); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("not JSON: %v", err)
	}
}
