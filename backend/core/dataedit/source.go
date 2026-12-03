package dataedit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

type tokKind uint8

const (
	tokWord  tokKind = iota // an unquoted word; text is upper-cased in up
	tokIdent                // a quoted identifier; text is the name
	tokOther                // a string, number or symbol
)

type token struct {
	kind tokKind
	text string
	up   string
}

// scan splits SQL into tokens, dropping comments. Parentheses are separate tokens.
func scan(d domain.Dialect, sql string) []token {
	var out []token
	i := 0
	for i < len(sql) {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '-' && strings.HasPrefix(sql[i:], "--"), c == '#' && (d == domain.DialectMySQL || d == domain.DialectMariaDB):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = len(sql)
			} else {
				i += end + 4
			}
		case c == '\'' || c == '"' || c == '`':
			text, n := quoted(sql[i:], c, d)
			kind := tokIdent
			if c == '\'' || (c == '"' && (d == domain.DialectMySQL || d == domain.DialectMariaDB)) {
				kind = tokOther
			}
			out = append(out, token{kind: kind, text: text})
			i += n
		case c == '$' && d == domain.DialectPostgres && strings.HasPrefix(sql[i:], "$$"):
			end := strings.Index(sql[i+2:], "$$")
			if end < 0 {
				i = len(sql)
			} else {
				i += end + 4
			}
			out = append(out, token{kind: tokOther, text: "$$"})
		default:
			r, n := utf8.DecodeRuneInString(sql[i:])
			if unicode.IsLetter(r) || r == '_' {
				j := i + n
				for j < len(sql) {
					r2, n2 := utf8.DecodeRuneInString(sql[j:])
					if !unicode.IsLetter(r2) && !unicode.IsDigit(r2) && r2 != '_' && r2 != '$' {
						break
					}
					j += n2
				}
				w := sql[i:j]
				out = append(out, token{kind: tokWord, text: w, up: strings.ToUpper(w)})
				i = j
			} else {
				out = append(out, token{kind: tokOther, text: string(r)})
				i += n
			}
		}
	}
	return out
}

// quoted reads a quoted run that starts at s[0]; a doubled quote is an escaped quote. It returns the content and the length used.
func quoted(s string, q byte, d domain.Dialect) (string, int) {
	var b strings.Builder
	i := 1
	for i < len(s) {
		switch {
		case s[i] == '\\' && q == '\'' && (d == domain.DialectMySQL || d == domain.DialectMariaDB) && i+1 < len(s):
			b.WriteByte(s[i+1])
			i += 2
		case s[i] == q && i+1 < len(s) && s[i+1] == q:
			b.WriteByte(q)
			i += 2
		case s[i] == q:
			return b.String(), i + 1
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), len(s)
}

// refusedWords are clauses that make a result something other than rows of one table.
var refusedWords = map[string]bool{
	"JOIN": true, "GROUP": true, "HAVING": true, "UNION": true, "INTERSECT": true, "EXCEPT": true, "WINDOW": true,
	"DISTINCT": true, "WITH": true, "INTO": true, "MINUS": true,
}

var aggregates = map[string]bool{"COUNT": true, "SUM": true, "AVG": true, "MIN": true, "MAX": true, "GROUP_CONCAT": true, "STRING_AGG": true, "ARRAY_AGG": true}

// ResolveSourceTable finds the one table a SELECT reads. It is the fallback for a result that does not carry its
// source table: a plain `SELECT ... FROM [schema.]table [alias] [WHERE ...] [ORDER BY ...] [LIMIT ...]` is
// accepted; joins, grouping, DISTINCT, unions, subqueries in FROM and aggregates are refused, because their rows
// are not rows of the table.
func ResolveSourceTable(d domain.Dialect, sql string) (domain.ObjectRef, error) {
	no := func(why string) (domain.ObjectRef, error) {
		return domain.ObjectRef{}, errs.New(errs.NotSupported, "These results cannot be edited: "+why+".").
			WithHint("Edit from the table's own data view, or run a SELECT of the form `SELECT ... FROM table WHERE ...`.")
	}
	toks := scan(d, sql)
	for len(toks) > 0 && toks[len(toks)-1].text == ";" && toks[len(toks)-1].kind == tokOther {
		toks = toks[:len(toks)-1]
	}
	if len(toks) == 0 || toks[0].kind != tokWord || toks[0].up != "SELECT" {
		return no("only a SELECT can be edited")
	}
	depth, from := 0, -1
	for i, t := range toks {
		if t.kind == tokOther && t.text == ";" {
			return no("it has more than one statement")
		}
		if t.kind == tokOther && t.text == "(" {
			depth++
			if i > 0 && toks[i-1].kind == tokWord && aggregates[toks[i-1].up] && depth == 1 {
				return no("it calculates values instead of showing rows")
			}
		}
		if t.kind == tokOther && t.text == ")" {
			depth--
		}
		if t.kind != tokWord || depth != 0 {
			continue
		}
		if refusedWords[t.up] {
			return no("it uses " + t.up)
		}
		if t.up == "FROM" && from < 0 {
			from = i
		}
	}
	if from < 0 {
		return no("it has no FROM")
	}
	var parts []string
	i := from + 1
	for ; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tokOther {
			return no("the FROM clause is not a single table")
		}
		name := t.text
		if t.kind == tokWord && d == domain.DialectPostgres {
			name = strings.ToLower(name) // PostgreSQL folds unquoted names to lower case
		}
		parts = append(parts, name)
		if i+1 < len(toks) && toks[i+1].kind == tokOther && toks[i+1].text == "." {
			i++
			continue
		}
		i++
		break
	}
	if len(parts) == 0 || len(parts) > 2 {
		return no("the FROM clause is not a plain table name")
	}
	if i < len(toks) { // an alias, then only WHERE, ORDER, LIMIT, OFFSET, FETCH or FOR may follow
		if toks[i].kind != tokOther && !isTail(toks[i]) {
			if toks[i].up == "AS" {
				i++
			}
			i++
		}
		if i < len(toks) && !isTail(toks[i]) {
			return no("the FROM clause is not a single table")
		}
	}
	ref := domain.ObjectRef{Name: parts[len(parts)-1], Kind: domain.KindTable}
	if len(parts) == 2 {
		ref.Schema = parts[0]
	}
	return ref, nil
}

func isTail(t token) bool {
	if t.kind != tokWord {
		return false
	}
	switch t.up {
	case "WHERE", "ORDER", "LIMIT", "OFFSET", "FETCH", "FOR":
		return true
	}
	return false
}
