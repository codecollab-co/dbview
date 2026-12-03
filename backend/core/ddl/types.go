package ddl

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// TypeOption is one entry of the portable type picker.
type TypeOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Takes lists the parameters the type reads: length, precision, scale.
	Takes []string `json:"takes,omitempty"`
	// Native is what the type becomes on the connection's database, with the default parameters.
	Native string `json:"native"`
}

type portableType struct {
	label string
	takes []string
}

// portable is the picker: type ids that mean the same thing on every database.
var portable = map[string]portableType{
	"smallint": {"Small integer", nil}, "integer": {"Integer", nil}, "bigint": {"Big integer", nil},
	"decimal": {"Exact decimal", []string{"precision", "scale"}}, "real": {"Single-precision float", nil}, "double": {"Double-precision float", nil},
	"boolean": {"Boolean", nil},
	"char":    {"Fixed-length text", []string{"length"}}, "varchar": {"Variable-length text", []string{"length"}}, "text": {"Long text", nil},
	"date": {"Date", nil}, "time": {"Time of day", nil}, "timestamp": {"Date and time", nil}, "timestamptz": {"Date and time with time zone", nil},
	"uuid": {"UUID", nil}, "json": {"JSON", nil}, "binary": {"Binary data", nil},
}

var portableOrder = []string{"smallint", "integer", "bigint", "decimal", "real", "double", "boolean", "char", "varchar", "text",
	"date", "time", "timestamp", "timestamptz", "uuid", "json", "binary"}

// Types returns the picker for a dialect, with the native type each entry becomes.
func Types(d domain.Dialect) ([]TypeOption, error) {
	if !supported(d) {
		return nil, notSupported(d)
	}
	out := make([]TypeOption, 0, len(portableOrder))
	for _, id := range portableOrder {
		p := portable[id]
		native, err := nativeType(d, Column{Type: id})
		if err != nil {
			return nil, err
		}
		out = append(out, TypeOption{ID: id, Label: p.label, Takes: p.takes, Native: native})
	}
	return out, nil
}

// supported reports whether plans work for the dialect. SQL Server and Oracle are best effort elsewhere: here they say so.
func supported(d domain.Dialect) bool {
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
		return true
	}
	return false
}

func notSupported(d domain.Dialect) error {
	return errs.Newf(errs.NotSupported, "Schema plans are not available for %s yet.", d).
		WithHint("Run the statement yourself with `dbview sql query` on a connection that allows it.")
}

func mysqlFamily(d domain.Dialect) bool {
	return d == domain.DialectMySQL || d == domain.DialectMariaDB
}

// nativeType spells a column's type for a dialect. A column with Native keeps it as written.
func nativeType(d domain.Dialect, c Column) (string, error) {
	if c.Native != "" {
		return c.Native, nil
	}
	n := func(def int, v int) int {
		if v > 0 {
			return v
		}
		return def
	}
	switch d {
	case domain.DialectPostgres:
		switch c.Type {
		case "smallint", "integer", "bigint", "boolean", "text", "date", "uuid":
			return c.Type, nil
		case "decimal":
			if c.Precision > 0 {
				return fmt.Sprintf("numeric(%d,%d)", c.Precision, c.Scale), nil
			}
			return "numeric", nil
		case "real":
			return "real", nil
		case "double":
			return "double precision", nil
		case "char":
			return fmt.Sprintf("character(%d)", n(1, c.Length)), nil
		case "varchar":
			if c.Length > 0 {
				return fmt.Sprintf("character varying(%d)", c.Length), nil
			}
			return "character varying", nil
		case "time":
			return "time without time zone", nil
		case "timestamp":
			return "timestamp without time zone", nil
		case "timestamptz":
			return "timestamp with time zone", nil
		case "json":
			return "jsonb", nil
		case "binary":
			return "bytea", nil
		}
	case domain.DialectMySQL, domain.DialectMariaDB:
		switch c.Type {
		case "smallint", "bigint", "text", "date", "time", "double":
			return c.Type, nil
		case "integer":
			return "int", nil
		case "decimal":
			return fmt.Sprintf("decimal(%d,%d)", n(10, c.Precision), c.Scale), nil
		case "real":
			return "float", nil
		case "boolean":
			return "tinyint(1)", nil
		case "char":
			return fmt.Sprintf("char(%d)", n(1, c.Length)), nil
		case "varchar":
			return fmt.Sprintf("varchar(%d)", n(255, c.Length)), nil
		case "timestamp":
			return "datetime", nil
		case "timestamptz":
			return "timestamp", nil
		case "uuid":
			return "char(36)", nil
		case "json":
			if d == domain.DialectMariaDB {
				return "longtext", nil // MariaDB's JSON is an alias of LONGTEXT and reads back as such
			}
			return "json", nil
		case "binary":
			return "blob", nil
		}
	case domain.DialectSQLite:
		switch c.Type {
		case "smallint", "integer", "bigint", "real", "boolean", "text", "date", "time", "timestamp", "timestamptz", "json":
			return strings.ToUpper(c.Type), nil
		case "decimal":
			if c.Precision > 0 {
				return fmt.Sprintf("NUMERIC(%d,%d)", c.Precision, c.Scale), nil
			}
			return "NUMERIC", nil
		case "double":
			return "DOUBLE", nil
		case "char":
			return fmt.Sprintf("CHAR(%d)", n(1, c.Length)), nil
		case "varchar":
			if c.Length > 0 {
				return fmt.Sprintf("VARCHAR(%d)", c.Length), nil
			}
			return "VARCHAR", nil
		case "uuid":
			return "CHAR(36)", nil
		case "binary":
			return "BLOB", nil
		}
	default:
		return "", notSupported(d)
	}
	return "", errs.Newf(errs.InvalidArgument, "The type %q is not a portable type.", c.Type).WithDetail("field: columns.type")
}

var (
	reSpaces   = regexp.MustCompile(`\s+`)
	reParenSep = regexp.MustCompile(`\s*([(),])\s*`)
	reIntWidth = regexp.MustCompile(`^(tinyint|smallint|mediumint|int|integer|bigint)\((\d+)\)`)
)

// canonType reduces a type spelling to one form per meaning, so a type read from the server and a type written by the
// user compare equal when they are the same type.
func canonType(d domain.Dialect, s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = reSpaces.ReplaceAllString(s, " ")
	s = reParenSep.ReplaceAllString(s, "$1")
	switch d {
	case domain.DialectPostgres:
		for _, r := range [][2]string{
			{"timestamp with time zone", "timestamptz"}, {"timestamp without time zone", "timestamp"},
			{"time with time zone", "timetz"}, {"time without time zone", "time"},
			{"character varying", "varchar"}, {"double precision", "float8"}, {"bit varying", "varbit"},
		} {
			s = strings.Replace(s, r[0], r[1], 1)
		}
		base, rest := splitBase(s)
		switch base {
		case "int", "int4":
			base = "integer"
		case "int8":
			base = "bigint"
		case "int2":
			base = "smallint"
		case "bool":
			base = "boolean"
		case "float8":
			base = "double"
		case "float4":
			base = "real"
		case "decimal":
			base = "numeric"
		case "bpchar", "char":
			base = "character"
			if rest == "" {
				rest = "(1)"
			}
		case "timestamp", "timestamptz", "time", "timetz":
			rest = strings.TrimPrefix(rest, "(6)") // 6 is the default precision
		}
		if base == "varchar" {
			base = "character varying"
		}
		return base + rest
	case domain.DialectMySQL, domain.DialectMariaDB:
		if m := reIntWidth.FindStringSubmatch(s); m != nil && (m[1] != "tinyint" || m[2] != "1") {
			s = m[1] + strings.TrimPrefix(s, m[0])
		}
		base, rest := splitBase(s)
		switch base {
		case "integer":
			base = "int"
		case "bool", "boolean":
			base, rest = "tinyint", "(1)"
		case "numeric", "dec", "fixed":
			base = "decimal"
		}
		if base == "decimal" && rest == "" {
			rest = "(10,0)"
		}
		return base + rest
	}
	return strings.ReplaceAll(strings.ToUpper(s), " ", "")
}

// splitBase splits "name(args) suffix" into the leading words and the rest.
func splitBase(s string) (base, rest string) {
	if i := strings.IndexByte(s, '('); i >= 0 {
		return strings.TrimSpace(s[:i]), s[i:]
	}
	return s, ""
}
