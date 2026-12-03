package transfer

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// sqlDialect is a dialect this package can write SQL for. SQL Server and Oracle are not among them:
// they reach the core through the bridge and get NOT_SUPPORTED with a hint.
func sqlDialect(d domain.Dialect) error {
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
		return nil
	}
	return errs.Newf(errs.NotSupported, "Writing SQL for %s is not supported yet.", d).
		WithHint("Export to CSV, JSON or XLSX instead, or use a PostgreSQL, MySQL, MariaDB or SQLite connection.")
}

func isMySQLFamily(d domain.Dialect) bool {
	return d == domain.DialectMySQL || d == domain.DialectMariaDB
}

// quoteIdent quotes one identifier.
func quoteIdent(d domain.Dialect, name string) string {
	if isMySQLFamily(d) {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// qualify returns schema.name, or only name when schema is empty.
func qualify(d domain.Dialect, schema, name string) string {
	if schema == "" {
		return quoteIdent(d, name)
	}
	return quoteIdent(d, schema) + "." + quoteIdent(d, name)
}

// quoteString writes s as a string literal that means the same thing on every server of the dialect.
// noBackslash is true for a MySQL or MariaDB server running with NO_BACKSLASH_ESCAPES.
func quoteString(d domain.Dialect, s string, noBackslash bool) (string, error) {
	switch {
	case d == domain.DialectPostgres:
		if strings.IndexByte(s, 0) >= 0 {
			return "", errs.New(errs.NotSupported, "PostgreSQL text cannot hold a NUL character.").WithHint("Remove the NUL characters or store the value as bytes.")
		}
		q := strings.ReplaceAll(s, "'", "''")
		if strings.Contains(s, `\`) { // E'' reads backslashes the same way whatever standard_conforming_strings says
			return "E'" + strings.ReplaceAll(q, `\`, `\\`) + "'", nil
		}
		return "'" + q + "'", nil
	case isMySQLFamily(d):
		q := strings.ReplaceAll(s, "'", "''")
		if !noBackslash {
			q = strings.ReplaceAll(q, `\`, `\\`)
			q = strings.ReplaceAll(q, "\x00", `\0`)
			return "'" + q + "'", nil
		}
		if strings.IndexByte(s, 0) >= 0 {
			return "CONVERT(X'" + hex.EncodeToString([]byte(s)) + "' USING utf8mb4)", nil
		}
		return "'" + q + "'", nil
	default: // SQLite
		parts := strings.Split(s, "\x00")
		for i, p := range parts {
			parts[i] = "'" + strings.ReplaceAll(p, "'", "''") + "'"
		}
		return strings.Join(parts, " || char(0) || "), nil
	}
}

// bytesLiteral writes raw bytes.
func bytesLiteral(d domain.Dialect, b []byte) string {
	if d == domain.DialectPostgres {
		return "decode('" + hex.EncodeToString(b) + "', 'hex')"
	}
	return "X'" + hex.EncodeToString(b) + "'"
}

// numberLiteral reports whether s is plain decimal syntax that every dialect reads as a number.
func numberLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i++
	}
	digits, dot := 0, false
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.' && !dot:
			dot = true
		case (c == 'e' || c == 'E') && digits > 0 && i+1 < len(s):
			_, err := strconv.ParseInt(strings.TrimPrefix(s[i+1:], "+"), 10, 32)
			return err == nil
		default:
			return false
		}
	}
	return digits > 0
}

// floatLiteral writes a floating-point number; NaN and the infinities depend on the dialect.
func floatLiteral(d domain.Dialect, f float64) (string, error) {
	switch {
	case math.IsNaN(f):
		switch d {
		case domain.DialectPostgres:
			return "'NaN'::float8", nil
		case domain.DialectSQLite:
			return "NULL", nil // SQLite turns NaN into NULL itself
		}
	case math.IsInf(f, 0):
		switch d {
		case domain.DialectPostgres:
			if f > 0 {
				return "'Infinity'::float8", nil
			}
			return "'-Infinity'::float8", nil
		case domain.DialectSQLite:
			if f > 0 {
				return "9e999", nil
			}
			return "-9e999", nil
		}
	default:
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	}
	return "", errs.Newf(errs.NotSupported, "%s has no way to write %v.", d, f).
		WithHint("Leave the column out of the export or export to CSV or JSON.")
}

// cellLiteral writes a result cell as a SQL literal of the dialect.
func cellLiteral(d domain.Dialect, c domain.Cell, noBackslash bool) (string, error) {
	switch c.Kind {
	case domain.CellNull:
		return "NULL", nil
	case domain.CellBool:
		if d == domain.DialectPostgres {
			return strconv.FormatBool(c.Bool), nil
		}
		if c.Bool {
			return "1", nil
		}
		return "0", nil
	case domain.CellInt:
		return strconv.FormatInt(c.Int, 10), nil
	case domain.CellFloat:
		return floatLiteral(d, c.Float)
	case domain.CellDecimal:
		if numberLiteral(c.Text) && d != domain.DialectSQLite { // SQLite would turn a long decimal into a lossy REAL
			return c.Text, nil
		}
		if strings.EqualFold(c.Text, "nan") && d == domain.DialectPostgres {
			return "'NaN'::numeric", nil
		}
	case domain.CellBytes:
		if raw, ok := parseHexBytes(c.Text); ok {
			return bytesLiteral(d, raw), nil
		}
	}
	return quoteString(d, c.Text, noBackslash)
}

// parseHexBytes reads the \x00ff form cells use for bytes.
func parseHexBytes(s string) ([]byte, bool) {
	if !strings.HasPrefix(s, `\x`) {
		return nil, false
	}
	b, err := hex.DecodeString(s[2:])
	return b, err == nil
}
