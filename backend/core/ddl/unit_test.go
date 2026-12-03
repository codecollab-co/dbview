package ddl

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

func TestCanonType(t *testing.T) {
	pg, my := domain.DialectPostgres, domain.DialectMySQL
	for _, c := range []struct {
		d       domain.Dialect
		a, b    string
		samePer bool
	}{
		{pg, "int4", "integer", true}, {pg, "INT", "integer", true}, {pg, "character varying(20)", "varchar(20)", true},
		{pg, "timestamp without time zone", "timestamp", true}, {pg, "timestamp with time zone", "timestamptz", true},
		{pg, "bpchar", "char(1)", true}, {pg, "double precision", "float8", true}, {pg, "varchar(20)", "varchar(21)", false},
		{my, "int(11)", "int", true}, {my, "integer", "int", true}, {my, "tinyint(1)", "boolean", true}, {my, "decimal", "decimal(10,0)", true},
		{my, "tinyint(1)", "tinyint", false}, {my, "bigint(20)", "bigint", true},
		{domain.DialectSQLite, "Integer", "INTEGER", true},
	} {
		if got := canonType(c.d, c.a) == canonType(c.d, c.b); got != c.samePer {
			t.Errorf("%s: %q vs %q: same=%v, want %v", c.d, c.a, c.b, got, c.samePer)
		}
	}
}

func TestCanonDefault(t *testing.T) {
	pg := domain.DialectPostgres
	for in, want := range map[string]string{
		"": "", "NULL": "", "'x'::character varying": "'x'", "'5'::integer": "5", "(5)": "5", "now()": "current_timestamp",
		"CURRENT_TIMESTAMP": "current_timestamp", "'a::b'": "'a::b'", "nextval('s'::regclass)": "nextval('s')",
	} {
		if got := canonDefault(pg, in); got != want {
			t.Errorf("canonDefault(%q) = %q, want %q", in, got, want)
		}
	}
	if canonDefault(domain.DialectMySQL, "true") != "1" || canonDefault(pg, "true") != "true" {
		t.Error("boolean literals")
	}
}

func TestCanonExpr(t *testing.T) {
	if canonExpr(`(("Age" >= 18))`) != canonExpr("age>=18") {
		t.Error("parentheses and quotes are not part of the meaning")
	}
	if canonExpr("a > 1") == canonExpr("a > 2") {
		t.Error("different expressions compared equal")
	}
}

func TestServerVersion(t *testing.T) {
	for in, want := range map[string][2]int{"8.0.36": {8, 0}, "PostgreSQL 16.2 on x86_64": {16, 2}, "10.11.6-MariaDB-ubu2204": {10, 11}, "3.54.1": {3, 54}, "": {0, 0}, "17": {17, 0}} {
		if a, b := serverVersion(in); a != want[0] || b != want[1] {
			t.Errorf("serverVersion(%q) = %d.%d", in, a, b)
		}
	}
	if !atLeast(driver.ServerInfo{Version: "10.5.1"}, 10, 5) || atLeast(driver.ServerInfo{Version: "10.4.9"}, 10, 5) || !atLeast(driver.ServerInfo{Version: "11.0"}, 10, 5) {
		t.Error("atLeast")
	}
}

func TestAutoNameFitsAndIsStable(t *testing.T) {
	long := strings.Repeat("é", 80)
	n := autoName("ix", long, "a", "b")
	if len(n) > 63 || n != autoName("ix", long, "a", "b") || n == autoName("ix", long, "a", "c") {
		t.Errorf("%q", n)
	}
	if got := autoName("ix", "t", "a"); got != "ix_t_a" {
		t.Errorf("short names stay readable: %q", got)
	}
}

func TestQuoting(t *testing.T) {
	if got := quoteIdent(domain.DialectPostgres, `a"b`); got != `"a""b"` {
		t.Error(got)
	}
	if got := quoteIdent(domain.DialectMySQL, "a`b"); got != "`a``b`" {
		t.Error(got)
	}
	if got := quoteString(domain.DialectMySQL, `a\'b`); got != `'a\\''b'` {
		t.Error(got)
	}
	if got := quoteString(domain.DialectPostgres, `a\'b`); got != `'a\''b'` {
		t.Error(got)
	}
}

func TestDiffSetPairsByNameThenStructure(t *testing.T) {
	type item struct{ name, def string }
	nm := func(i item) string { return i.name }
	auto := func(i item) bool { return i.name == "" }
	same := func(a, b item) bool { return a.def == b.def }
	never := func(item) bool { return false }

	drop, add := diffSet(true, []item{{"a", "1"}, {"b", "2"}}, []item{{"a", "1"}, {"b", "3"}}, nm, auto, same, never)
	if len(drop) != 1 || drop[0].name != "b" || len(add) != 1 || add[0].def != "3" {
		t.Errorf("same name, new definition is drop then add: %v %v", drop, add)
	}
	drop, add = diffSet(false, []item{{"x", "1"}}, []item{{"y", "1"}}, nm, auto, same, never)
	if len(drop) != 0 || len(add) != 0 {
		t.Errorf("by structure, names do not matter: %v %v", drop, add)
	}
	drop, add = diffSet(true, []item{{"o", "9"}}, nil, nm, auto, same, func(item) bool { return true })
	if len(drop) != 0 || len(add) != 0 {
		t.Errorf("opaque items are never touched: %v %v", drop, add)
	}
}

func TestSpecJSONIsStrict(t *testing.T) {
	var sp Spec
	if err := sp.UnmarshalJSON([]byte(`{"action":"drop_table","nmae":"x"}`)); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown field: %v", err)
	}
	if err := sp.UnmarshalJSON([]byte(`{"action":"drop_table","name":"x"}`)); err != nil || sp.Name != "x" {
		t.Errorf("%v %+v", err, sp)
	}
}

func TestOtherDialectsAreNotSupported(t *testing.T) {
	for _, d := range []domain.Dialect{"mssql", "oracle"} {
		if _, err := Types(d); errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("%s: %v", d, err)
		}
		if _, err := nativeType(d, Column{Type: "integer"}); errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("%s native: %v", d, err)
		}
	}
}
