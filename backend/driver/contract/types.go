package contract

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
)

// TypeCase is one value the round trip stores in a temporary table column and
// reads back. The cell that comes back must keep its kind and its exact value.
type TypeCase struct {
	Name string
	// Needs is the feature the case depends on; empty means every type has it.
	Needs Feature
	// Setup runs before the table is created (a CREATE TYPE, say); Teardown runs after.
	Setup, Teardown []string
	Column          string // column type as written in CREATE TABLE
	Literal         string // SQL expression inserted into the column
	Want            domain.Cell
	// Check, when set, replaces the comparison with Want. It returns a complaint, or "".
	Check func(domain.Cell) string
}

// flavor picks the built-in type list from the product name ServerInfo reports.
type flavor int

const (
	flavorUnknown flavor = iota
	flavorPG
	flavorMySQL
	flavorSQLite
)

func flavorOf(product string) flavor {
	switch product {
	case "PostgreSQL":
		return flavorPG
	case "MySQL", "MariaDB":
		return flavorMySQL
	case "SQLite":
		return flavorSQLite
	}
	return flavorUnknown
}

// same compares a cell with what the case expects, field by field for the kind.
func same(want, got domain.Cell) string {
	if got.Kind != want.Kind {
		return fmt.Sprintf("kind %s, want %s (cell %+v)", got.Kind, want.Kind, got)
	}
	switch want.Kind {
	case domain.CellNull:
	case domain.CellBool:
		if got.Bool != want.Bool {
			return fmt.Sprintf("bool %v, want %v", got.Bool, want.Bool)
		}
	case domain.CellInt:
		if got.Int != want.Int {
			return fmt.Sprintf("int %d, want %d", got.Int, want.Int)
		}
	case domain.CellFloat:
		switch {
		case math.IsNaN(want.Float):
			if !math.IsNaN(got.Float) {
				return fmt.Sprintf("float %v, want NaN", got.Float)
			}
		case got.Float != want.Float:
			return fmt.Sprintf("float %v, want %v", got.Float, want.Float)
		}
	default:
		if got.Text != want.Text {
			return fmt.Sprintf("text %q, want %q", got.Text, want.Text)
		}
	}
	if got.Truncated {
		return "the cell was truncated"
	}
	return ""
}

// jsonIs accepts any text that holds the same JSON value (servers differ in spacing and key order).
func jsonIs(want string) func(domain.Cell) string {
	return func(c domain.Cell) string {
		if c.Kind != domain.CellJSON {
			return fmt.Sprintf("kind %s, want json", c.Kind)
		}
		var a, b any
		if err := json.Unmarshal([]byte(want), &a); err != nil {
			return "bad expectation: " + err.Error()
		}
		if err := json.Unmarshal([]byte(c.Text), &b); err != nil {
			return fmt.Sprintf("not JSON: %q", c.Text)
		}
		if x, y := fmt.Sprint(a), fmt.Sprint(b); x != y {
			return fmt.Sprintf("json %s, want %s", c.Text, want)
		}
		return ""
	}
}

// instantIs accepts any text form of the same moment in time.
func instantIs(want string) func(domain.Cell) string {
	layouts := []string{
		"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999-07", "2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
	}
	parse := func(s string) (time.Time, bool) {
		for _, l := range layouts {
			if t, err := time.Parse(l, s); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}
	return func(c domain.Cell) string {
		if c.Kind != domain.CellTime {
			return fmt.Sprintf("kind %s, want time", c.Kind)
		}
		w, _ := parse(want)
		g, ok := parse(c.Text)
		if !ok || !w.Equal(g) {
			return fmt.Sprintf("time %q is not the instant %q", c.Text, want)
		}
		return ""
	}
}

const (
	emoji = "😀 👍🏽 🏳️‍🌈 𝔘𝔫𝔦𝔠𝔬𝔡𝔢"
	rtl   = "שלום עולם مرحبا بالعالم"
	mixed = "a\u200fb\u202ec\u202c d é ñ 日本語 ß"
)

func text(s string) domain.Cell { return domain.Cell{Kind: domain.CellText, Text: s} }

// typeCases returns the built-in cases for a flavor.
func typeCases(f flavor) []TypeCase {
	switch f {
	case flavorPG:
		return pgTypes
	case flavorMySQL:
		return mysqlTypes
	case flavorSQLite:
		return sqliteTypes
	}
	return nil
}

var pgTypes = []TypeCase{
	{Name: "smallint min", Column: "smallint", Literal: "-32768", Want: domain.Int(-32768)},
	{Name: "int max", Column: "integer", Literal: "2147483647", Want: domain.Int(2147483647)},
	{Name: "bigint 2^53+1", Column: "bigint", Literal: "9007199254740993", Want: domain.Int(9007199254740993)},
	{Name: "bigint min", Column: "bigint", Literal: "-9223372036854775808", Want: domain.Int(math.MinInt64)},
	{Name: "bigint max", Column: "bigint", Literal: "9223372036854775807", Want: domain.Int(math.MaxInt64)},
	{Name: "numeric exact", Column: "numeric(40,12)", Literal: "12345678901234567890123.123456789012", Want: domain.Decimal("12345678901234567890123.123456789012")},
	{Name: "numeric trailing zeros", Column: "numeric(10,4)", Literal: "1.5", Want: domain.Decimal("1.5000")},
	{Name: "numeric NaN", Needs: NaN, Column: "numeric", Literal: "'NaN'", Want: domain.Decimal("NaN")},
	{Name: "real", Column: "real", Literal: "1.5", Want: domain.Float(1.5)},
	{Name: "double", Column: "double precision", Literal: "3.141592653589793", Want: domain.Float(3.141592653589793)},
	{Name: "double NaN", Needs: NaN, Column: "double precision", Literal: "'NaN'", Want: domain.Float(math.NaN())},
	{Name: "double +Inf", Needs: Inf, Column: "double precision", Literal: "'Infinity'", Want: domain.Float(math.Inf(1))},
	{Name: "double -Inf", Needs: Inf, Column: "double precision", Literal: "'-Infinity'", Want: domain.Float(math.Inf(-1))},
	{Name: "text accents", Column: "text", Literal: "'héllo wörld ñ'", Want: text("héllo wörld ñ")},
	{Name: "text emoji", Column: "text", Literal: "'" + emoji + "'", Want: text(emoji)},
	{Name: "text right to left", Column: "text", Literal: "'" + rtl + "'", Want: text(rtl)},
	{Name: "text direction marks", Column: "text", Literal: "'" + mixed + "'", Want: text(mixed)},
	{Name: "text quotes and backslash", Column: "text", Literal: `E'it''s \\ "q"'`, Want: text(`it's \ "q"`)},
	{Name: "text NUL", Needs: NUL, Column: "text", Literal: "'a' || chr(0) || 'b'", Want: text("a\x00b")},
	{Name: "text newline and tab", Column: "text", Literal: `E'a\nb\tc'`, Want: text("a\nb\tc")},
	{Name: "char padded", Column: "char(5)", Literal: "'ab'", Want: text("ab   ")},
	{Name: "bytes", Needs: Bytes, Column: "bytea", Literal: `'\x00ff10'::bytea`, Want: domain.Cell{Kind: domain.CellBytes, Text: `\x00ff10`}},
	{Name: "bool true", Needs: Bool, Column: "boolean", Literal: "true", Want: domain.Bool(true)},
	{Name: "bool false", Needs: Bool, Column: "boolean", Literal: "false", Want: domain.Bool(false)},
	{Name: "date leap day", Column: "date", Literal: "'2024-02-29'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-02-29"}},
	{Name: "time", Column: "time", Literal: "'23:59:59.123456'", Want: domain.Cell{Kind: domain.CellTime, Text: "23:59:59.123456"}},
	{Name: "timestamp", Column: "timestamp", Literal: "'2024-01-05 10:30:00.5'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-01-05 10:30:00.5"}},
	{Name: "timestamptz with offset", Needs: TimeZones, Column: "timestamptz", Literal: "'2024-01-05 10:30:00+05:30'", Check: instantIs("2024-01-05 05:00:00Z")},
	{Name: "interval", Needs: Intervals, Column: "interval", Literal: "'1 day 02:03:04'", Want: domain.Cell{Kind: domain.CellTime, Text: "1 day 02:03:04"}},
	{Name: "json", Needs: JSON, Column: "json", Literal: `'{"a": [1, 2, {"b": null}], "é": "x"}'`, Check: jsonIs(`{"a": [1, 2, {"b": null}], "é": "x"}`)},
	{Name: "jsonb", Needs: JSON, Column: "jsonb", Literal: `'{"b": 1, "a": [true]}'`, Check: jsonIs(`{"a": [true], "b": 1}`)},
	{Name: "uuid", Needs: UUID, Column: "uuid", Literal: "'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'", Want: text("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11")},
	{Name: "int array", Needs: Arrays, Column: "integer[]", Literal: "'{1,2,3}'", Want: domain.Cell{Kind: domain.CellOther, Text: "{1,2,3}"}},
	{Name: "text array with quotes and NULL", Needs: Arrays, Column: "text[]", Literal: `ARRAY['a b','c,d',NULL,'q"x']`, Want: domain.Cell{Kind: domain.CellOther, Text: `{"a b","c,d",NULL,"q\"x"}`}},
	{Name: "enum", Needs: Enums, Setup: []string{"DROP TYPE IF EXISTS contract_mood", "CREATE TYPE contract_mood AS ENUM ('sad', 'ok', 'happy')"},
		Teardown: []string{"DROP TYPE IF EXISTS contract_mood"}, Column: "contract_mood", Literal: "'ok'", Want: domain.Cell{Kind: domain.CellOther, Text: "ok"}},
	{Name: "range", Column: "int4range", Literal: "'[1,5)'", Want: domain.Cell{Kind: domain.CellOther, Text: "[1,5)"}},
	{Name: "network address", Column: "inet", Literal: "'192.168.0.1/24'", Want: domain.Cell{Kind: domain.CellOther, Text: "192.168.0.1/24"}},
	{Name: "NULL in a text column", Column: "text", Literal: "NULL", Want: domain.Null()},
	{Name: "empty string stays empty", Needs: EmptyString, Column: "text", Literal: "''", Want: text("")},
}

var mysqlTypes = []TypeCase{
	{Name: "tinyint min", Column: "tinyint", Literal: "-128", Want: domain.Int(-128)},
	{Name: "int max", Column: "int", Literal: "2147483647", Want: domain.Int(2147483647)},
	{Name: "bigint 2^53+1", Column: "bigint", Literal: "9007199254740993", Want: domain.Int(9007199254740993)},
	{Name: "bigint min", Column: "bigint", Literal: "-9223372036854775808", Want: domain.Int(math.MinInt64)},
	{Name: "bigint max", Column: "bigint", Literal: "9223372036854775807", Want: domain.Int(math.MaxInt64)},
	{Name: "bigint unsigned max", Needs: Unsigned, Column: "bigint unsigned", Literal: "18446744073709551615", Check: func(c domain.Cell) string {
		if c.String() != "18446744073709551615" {
			return fmt.Sprintf("unsigned max shown as %q", c.String())
		}
		return ""
	}},
	{Name: "decimal exact", Column: "decimal(40,12)", Literal: "12345678901234567890123.123456789012", Want: domain.Decimal("12345678901234567890123.123456789012")},
	{Name: "decimal trailing zeros", Column: "decimal(10,4)", Literal: "1.5", Want: domain.Decimal("1.5000")},
	{Name: "float", Column: "float", Literal: "1.5", Want: domain.Float(1.5)},
	{Name: "double", Column: "double", Literal: "3.141592653589793", Want: domain.Float(3.141592653589793)},
	{Name: "text accents", Column: "varchar(100) CHARACTER SET utf8mb4", Literal: "'héllo wörld ñ'", Want: text("héllo wörld ñ")},
	{Name: "text emoji", Column: "varchar(100) CHARACTER SET utf8mb4", Literal: "'" + emoji + "'", Want: text(emoji)},
	{Name: "text right to left", Column: "varchar(100) CHARACTER SET utf8mb4", Literal: "'" + rtl + "'", Want: text(rtl)},
	{Name: "text direction marks", Column: "varchar(100) CHARACTER SET utf8mb4", Literal: "'" + mixed + "'", Want: text(mixed)},
	{Name: "text quotes and backslash", Column: "varchar(100) CHARACTER SET utf8mb4", Literal: `'it\'s \\ "q"'`, Want: text(`it's \ "q"`)},
	{Name: "text NUL", Needs: NUL, Column: "varchar(100) CHARACTER SET utf8mb4", Literal: "CONCAT('a', CHAR(0 USING utf8mb4), 'b')", Want: text("a\x00b")},
	{Name: "text newline and tab", Column: "text CHARACTER SET utf8mb4", Literal: `'a\nb\tc'`, Want: text("a\nb\tc")},
	{Name: "char", Column: "char(5)", Literal: "'ab'", Want: text("ab")},
	{Name: "bytes", Needs: Bytes, Column: "varbinary(16)", Literal: "x'00ff10'", Want: domain.Cell{Kind: domain.CellBytes, Text: `\x00ff10`}},
	{Name: "date leap day", Column: "date", Literal: "'2024-02-29'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-02-29"}},
	{Name: "time", Column: "time(6)", Literal: "'23:59:59.123456'", Want: domain.Cell{Kind: domain.CellTime, Text: "23:59:59.123456"}},
	{Name: "datetime", Column: "datetime(6)", Literal: "'2024-01-05 10:30:00.5'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-01-05 10:30:00.500000"}},
	{Name: "json", Needs: JSON, Column: "json", Literal: `'{"a": [1, 2, {"b": null}], "é": "x"}'`, Check: jsonIs(`{"a": [1, 2, {"b": null}], "é": "x"}`)},
	{Name: "uuid as char", Needs: UUID, Column: "char(36)", Literal: "'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'", Want: text("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11")},
	{Name: "enum", Needs: Enums, Column: "enum('sad','ok','happy')", Literal: "'ok'", Want: text("ok")},
	{Name: "set", Column: "set('a','b','c')", Literal: "'a,c'", Want: text("a,c")},
	{Name: "NULL in a text column", Column: "text", Literal: "NULL", Want: domain.Null()},
	{Name: "empty string stays empty", Needs: EmptyString, Column: "text", Literal: "''", Want: text("")},
}

var sqliteTypes = []TypeCase{
	{Name: "integer 2^53+1", Column: "INTEGER", Literal: "9007199254740993", Want: domain.Int(9007199254740993)},
	{Name: "integer min", Column: "INTEGER", Literal: "-9223372036854775808", Want: domain.Int(math.MinInt64)},
	{Name: "integer max", Column: "INTEGER", Literal: "9223372036854775807", Want: domain.Int(math.MaxInt64)},
	{Name: "real", Column: "REAL", Literal: "3.141592653589793", Want: domain.Float(3.141592653589793)},
	{Name: "real +Inf", Needs: Inf, Column: "REAL", Literal: "9e999", Want: domain.Float(math.Inf(1))},
	{Name: "real -Inf", Needs: Inf, Column: "REAL", Literal: "-9e999", Want: domain.Float(math.Inf(-1))},
	{Name: "text accents", Column: "TEXT", Literal: "'héllo wörld ñ'", Want: text("héllo wörld ñ")},
	{Name: "text emoji", Column: "TEXT", Literal: "'" + emoji + "'", Want: text(emoji)},
	{Name: "text right to left", Column: "TEXT", Literal: "'" + rtl + "'", Want: text(rtl)},
	{Name: "text direction marks", Column: "TEXT", Literal: "'" + mixed + "'", Want: text(mixed)},
	{Name: "text quotes and backslash", Column: "TEXT", Literal: `'it''s \ "q"'`, Want: text(`it's \ "q"`)},
	{Name: "text NUL", Needs: NUL, Column: "TEXT", Literal: "'a' || char(0) || 'b'", Want: text("a\x00b")},
	{Name: "text newline and tab", Column: "TEXT", Literal: "'a' || char(10) || 'b' || char(9) || 'c'", Want: text("a\nb\tc")},
	{Name: "bytes", Needs: Bytes, Column: "BLOB", Literal: "x'00ff10'", Want: domain.Cell{Kind: domain.CellBytes, Text: `\x00ff10`}},
	{Name: "date as text", Column: "DATE", Literal: "'2024-02-29'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-02-29"}},
	{Name: "datetime as text", Column: "DATETIME", Literal: "'2024-01-05 10:30:00.5'", Want: domain.Cell{Kind: domain.CellTime, Text: "2024-01-05 10:30:00.5"}},
	{Name: "json as text", Needs: JSON, Column: "JSON", Literal: `'{"a": [1, 2, {"b": null}]}'`, Check: jsonIs(`{"a": [1, 2, {"b": null}]}`)},
	{Name: "NULL in a text column", Column: "TEXT", Literal: "NULL", Want: domain.Null()},
	{Name: "empty string stays empty", Needs: EmptyString, Column: "TEXT", Literal: "''", Want: text("")},
}
