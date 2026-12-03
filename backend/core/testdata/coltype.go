package testdata

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
)

// family is the kind of value a column holds.
type family uint8

const (
	famUnknown family = iota
	famInt
	famDecimal
	famFloat
	famBool
	famText
	famDate
	famTimestamp
	famTime
	famUUID
	famJSON
	famBytes
	famEnum
	famIP
)

// coltype is a column's declared type, read as text from the metadata.
type coltype struct {
	fam     family
	min     int64 // integer families: the smallest value the type holds
	max     int64
	length  int // char, varchar and binary types: the declared length; 0 means none
	fixed   bool
	prec    int // decimals
	scale   int
	choices []string // MySQL ENUM and SET members
}

var (
	argsRe   = regexp.MustCompile(`\(([^)]*)\)`)
	choiceRe = regexp.MustCompile(`'((?:[^']|'')*)'`)
)

// parseType reads a column type of dialect d. An unknown type has famUnknown.
func parseType(d domain.Dialect, typeName string) coltype {
	t := strings.ToLower(strings.TrimSpace(typeName))
	var args []string
	if m := argsRe.FindStringSubmatch(t); m != nil {
		for _, a := range strings.Split(m[1], ",") {
			args = append(args, strings.TrimSpace(a))
		}
	}
	base := strings.TrimSpace(argsRe.ReplaceAllString(t, ""))
	unsigned := strings.Contains(base, "unsigned")
	base = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(base, "unsigned", ""), "zerofill", ""))
	num := func(i int) int {
		if i < len(args) {
			if n, err := strconv.Atoi(args[i]); err == nil {
				return n
			}
		}
		return 0
	}
	intType := func(bits int) coltype {
		c := coltype{fam: famInt, min: -(1 << (bits - 1)), max: 1<<(bits-1) - 1}
		if bits == 64 {
			c.min, c.max = math.MinInt64, math.MaxInt64
		}
		if unsigned {
			c.min = 0
			if bits < 64 {
				c.max = 1<<bits - 1
			}
		}
		return c
	}
	switch {
	case strings.HasSuffix(base, "[]") || strings.HasPrefix(base, "_"):
		return coltype{}
	case base == "boolean" || base == "bool" || (base == "tinyint" && num(0) == 1 && (d == domain.DialectMySQL || d == domain.DialectMariaDB)):
		return coltype{fam: famBool}
	case base == "tinyint":
		return intType(8)
	case base == "smallint" || base == "int2" || base == "smallserial" || base == "serial2":
		return intType(16)
	case base == "mediumint":
		c := intType(24)
		return c
	case base == "bigint" || base == "int8" || base == "bigserial" || base == "serial8":
		return intType(64)
	case base == "int" || base == "integer" || base == "int4" || base == "serial" || base == "serial4":
		if d == domain.DialectSQLite {
			return intType(64)
		}
		return intType(32)
	case base == "year":
		return coltype{fam: famInt, min: 1970, max: 2155}
	case base == "numeric" || base == "decimal" || base == "dec" || base == "fixed" || base == "number" || base == "money":
		c := coltype{fam: famDecimal, prec: num(0), scale: num(1)}
		if len(args) == 0 {
			c.prec, c.scale = 12, 2
		}
		if base == "money" {
			c.prec, c.scale = 12, 2
		}
		return c
	case base == "real" || base == "float" || base == "float4" || base == "float8" || strings.HasPrefix(base, "double"):
		return coltype{fam: famFloat}
	case base == "date":
		return coltype{fam: famDate}
	case strings.HasPrefix(base, "timestamp") || strings.HasPrefix(base, "datetime"):
		return coltype{fam: famTimestamp}
	case strings.HasPrefix(base, "time"):
		return coltype{fam: famTime}
	case base == "uuid":
		return coltype{fam: famUUID}
	case base == "json" || base == "jsonb":
		return coltype{fam: famJSON}
	case base == "inet":
		return coltype{fam: famIP}
	case base == "bytea" || strings.HasSuffix(base, "blob") || base == "binary" || base == "varbinary":
		return coltype{fam: famBytes, length: num(0), fixed: base == "binary"}
	case base == "enum":
		return coltype{fam: famEnum, choices: unquoteAll(t)}
	case base == "char" || base == "character" || base == "nchar" || base == "bpchar":
		return coltype{fam: famText, length: max(num(0), 1), fixed: true}
	case base == "varchar" || base == "character varying" || base == "nvarchar" || base == "varchar2" || base == "nvarchar2":
		return coltype{fam: famText, length: num(0)}
	case strings.HasSuffix(base, "text") || base == "citext" || base == "clob" || base == "string":
		return coltype{fam: famText}
	case d == domain.DialectSQLite && base == "":
		return coltype{fam: famText}
	case d == domain.DialectSQLite && strings.Contains(base, "int"):
		return intType(64)
	case d == domain.DialectSQLite && (strings.Contains(base, "char") || strings.Contains(base, "clob")):
		return coltype{fam: famText}
	case d == domain.DialectSQLite && (strings.Contains(base, "real") || strings.Contains(base, "floa") || strings.Contains(base, "doub")):
		return coltype{fam: famFloat}
	case d == domain.DialectSQLite && base == "datetime":
		return coltype{fam: famTimestamp}
	case d == domain.DialectSQLite && strings.Contains(base, "bool"):
		return coltype{fam: famBool}
	}
	return coltype{}
}

// unquoteAll returns the quoted members of an ENUM('a','b') type.
func unquoteAll(t string) []string {
	var out []string
	for _, m := range choiceRe.FindAllStringSubmatch(t, -1) {
		out = append(out, strings.ReplaceAll(m[1], "''", "'"))
	}
	return out
}
