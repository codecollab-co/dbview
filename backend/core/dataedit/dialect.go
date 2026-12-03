// Package dataedit edits table data safely. Changes are staged against one table, shown as exact SQL with
// affected-row counts, and committed in one transaction: every statement must touch exactly the rows expected,
// or nothing is written. It also builds INSERT, UPDATE, DELETE, IN-list and text copies of rows.
package dataedit

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// supported reports whether rows can be edited with bound values on the dialect (the JDBC bridge cannot bind yet).
func supported(d domain.Dialect) bool {
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
		return true
	}
	return false
}

func unsupported(d domain.Dialect) error {
	return errs.Newf(errs.NotSupported, "Editing rows is not available for %s databases yet.", d).
		WithHint("Edit with an UPDATE, INSERT or DELETE statement in a console, or use PostgreSQL, MySQL, MariaDB or SQLite.")
}

// QuoteIdent quotes one identifier for the dialect.
func QuoteIdent(d domain.Dialect, name string) string {
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// QuoteTable quotes a table reference. MySQL and MariaDB use the schema slot for the database.
func QuoteTable(d domain.Dialect, ref domain.ObjectRef) string {
	if ref.Schema == "" {
		return QuoteIdent(d, ref.Name)
	}
	return QuoteIdent(d, ref.Schema) + "." + QuoteIdent(d, ref.Name)
}

// placeholder returns the n-th (1-based) placeholder.
func placeholder(d domain.Dialect, n int) string {
	if d == domain.DialectPostgres {
		return "$" + strconv.Itoa(n)
	}
	return "?"
}

// Literal writes a cell as an SQL literal for the dialect. It is for text a person reads or copies, never for
// statements DBView runs (those bind values). Text is single-quoted with the dialect's escaping; bytes use the
// dialect's hex form; non-finite floats are quoted text, which PostgreSQL converts and others reject.
func Literal(d domain.Dialect, c domain.Cell) string {
	switch c.Kind {
	case domain.CellNull:
		return "NULL"
	case domain.CellBool:
		if d == domain.DialectPostgres {
			return strconv.FormatBool(c.Bool)
		}
		if c.Bool {
			return "1"
		}
		return "0"
	case domain.CellInt:
		return strconv.FormatInt(c.Int, 10)
	case domain.CellFloat:
		switch {
		case math.IsNaN(c.Float):
			return "'NaN'"
		case math.IsInf(c.Float, 1):
			return "'Infinity'"
		case math.IsInf(c.Float, -1):
			return "'-Infinity'"
		}
		return strconv.FormatFloat(c.Float, 'g', -1, 64)
	case domain.CellDecimal:
		if isPlainNumber(c.Text) {
			return c.Text
		}
		return quoteText(d, c.Text)
	case domain.CellBytes:
		h, ok := strings.CutPrefix(c.Text, `\x`)
		if !ok {
			h = hex.EncodeToString([]byte(c.Text))
		}
		switch d {
		case domain.DialectPostgres:
			return `'\x` + h + `'::bytea`
		default:
			return "X'" + h + "'"
		}
	}
	return quoteText(d, c.Text)
}

// quoteText single-quotes text. MySQL and MariaDB read a backslash as an escape, so it is doubled; PostgreSQL
// and SQLite do not, but PostgreSQL gets the E” form when the text holds a backslash so no setting changes it.
// PostgreSQL cannot store a NUL in text at all, so such a value is refused by the server whatever the form.
func quoteText(d domain.Dialect, s string) string {
	switch d {
	case domain.DialectMySQL, domain.DialectMariaDB:
		r := strings.NewReplacer(`\`, `\\`, `'`, `''`, "\x00", `\0`, "\n", `\n`, "\r", `\r`, "\x1a", `\Z`)
		return "'" + r.Replace(s) + "'"
	case domain.DialectPostgres:
		if strings.Contains(s, `\`) {
			return "E'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + "'"
		}
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	if strings.Contains(s, "\x00") { // SQLite ends a literal at NUL, so build the text instead
		parts := strings.Split(s, "\x00")
		for i, p := range parts {
			parts[i] = "'" + strings.ReplaceAll(p, "'", "''") + "'"
		}
		return strings.Join(parts, " || char(0) || ")
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// isPlainNumber reports whether s is an optionally signed decimal number written with digits only.
func isPlainNumber(s string) bool {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	if s == "" {
		return false
	}
	dot := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return s != "."
}
