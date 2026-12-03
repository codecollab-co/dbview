package ddl

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
)

// quoteIdent quotes an identifier. Every character is allowed inside the quotes once the quote itself is doubled.
func quoteIdent(d domain.Dialect, s string) string {
	if mysqlFamily(d) {
		return "`" + strings.ReplaceAll(s, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// quoteString writes a string literal. MySQL and MariaDB also read a backslash as an escape.
func quoteString(d domain.Dialect, s string) string {
	if mysqlFamily(d) {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func quoteList(d domain.Dialect, cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = quoteIdent(d, c)
	}
	return strings.Join(q, ", ")
}

// qualified writes schema.name. SQLite writes the schema too, so a table in an attached database is addressed exactly.
func qualified(d domain.Dialect, schema, name string) string {
	if schema == "" {
		return quoteIdent(d, name)
	}
	return quoteIdent(d, schema) + "." + quoteIdent(d, name)
}

// autoName makes a stable constraint or index name that fits PostgreSQL's 63 bytes.
func autoName(prefix, table string, parts ...string) string {
	full := prefix + "_" + table + "_" + strings.Join(parts, "_")
	if len(full) <= 60 {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	cut := full[:51]
	for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 { // do not cut a UTF-8 character in half
		cut = cut[:len(cut)-1]
	}
	return cut + "_" + hex.EncodeToString(sum[:4])
}

var (
	reCast      = regexp.MustCompile(`::[a-z_][a-z0-9_ ]*(\([0-9, ]*\))?(\[\])?`)
	reNumQuoted = regexp.MustCompile(`^'(-?[0-9][0-9.eE+-]*)'::(smallint|integer|bigint|numeric|real|double precision)(\(.*\))?$`)
	reNow       = regexp.MustCompile(`\b(now|current_timestamp|localtimestamp)(\(\))?`)
)

// canonDefault reduces a default expression to a form the server's own spelling and the user's spelling share.
func canonDefault(d domain.Dialect, s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "null") {
		return ""
	}
	if m := reNumQuoted.FindStringSubmatch(strings.ToLower(s)); m != nil {
		return m[1]
	}
	for len(s) > 1 && s[0] == '(' && s[len(s)-1] == ')' && balanced(s[1:len(s)-1]) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	quoted := strings.HasPrefix(s, "'")
	if quoted {
		// Only a trailing cast is removed from a string literal; the text between the quotes is data.
		if i := strings.LastIndex(s, "'"); i >= 0 {
			tail := reCast.ReplaceAllString(strings.ToLower(s[i+1:]), "")
			return s[:i+1] + strings.TrimSpace(tail)
		}
		return s
	}
	s = strings.ToLower(reCast.ReplaceAllString(s, ""))
	s = reSpaces.ReplaceAllString(s, " ")
	s = reNow.ReplaceAllString(s, "current_timestamp")
	if d != domain.DialectPostgres {
		switch s {
		case "true":
			return "1"
		case "false":
			return "0"
		}
	}
	return s
}

// balanced reports whether the parentheses in s pair up, ignoring quoted text.
func balanced(s string) bool {
	depth, quote := 0, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0 && quote == 0
}

// canonExpr reduces a CHECK condition for comparison: the server prints its own parenthesised, cast and quoted form.
func canonExpr(s string) string {
	s = strings.ToLower(reCast.ReplaceAllString(s, ""))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '(', ')', '`', '"':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func upperAction(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return "NO ACTION"
	}
	return s
}
