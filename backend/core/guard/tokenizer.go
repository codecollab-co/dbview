package guard

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
)

// lexRules are the lexical differences between dialects. Reading a statement
// with the wrong rules can hide a write inside what looks like a string or a
// comment, so each dialect states its rules in one place.
type lexRules struct {
	hashComments       bool // "# ..." runs to the end of the line
	dashNeedsSpace     bool // "--" starts a comment only when whitespace follows
	nestedComments     bool // "/* /* */ */" nests
	executableComments bool // "/*! ... */" is code, not a comment
	backslashStrings   bool // a backslash escapes the next character in every string
	doubleQuoteString  bool // "..." is a string, not an identifier
	backtickIdents     bool // `...` is an identifier
	bracketIdents      bool // [...] is an identifier (SQLite)
	dollarQuotes       bool // $tag$ ... $tag$ is a string
	bracketEscape      bool // "]]" inside [...] is a literal "]" (T-SQL)
	qQuotes            bool // q'[...]' and nq'{...}' alternative quoting (Oracle)
}

func rulesFor(d domain.Dialect) lexRules {
	if mysqlFamily(d) {
		return lexRules{
			hashComments: true, dashNeedsSpace: true, executableComments: true,
			backslashStrings: true, doubleQuoteString: true, backtickIdents: true,
		}
	}
	if d == domain.DialectSQLite {
		return lexRules{backtickIdents: true, bracketIdents: true}
	}
	if d == domain.DialectMSSQL {
		return lexRules{nestedComments: true, bracketIdents: true, bracketEscape: true}
	}
	if d == domain.DialectOracle {
		return lexRules{qQuotes: true} // block comments do not nest in Oracle
	}
	return lexRules{nestedComments: true, dollarQuotes: true}
}

type tokenKind uint8

const (
	tokWord   tokenKind = iota // bare word; text is upper-case
	tokQuoted                  // "quoted identifier"; text is the unquoted name
	tokString                  // 'string', E'string' or $tag$dollar quoted$tag$; content is not kept
	tokNumber
	tokPunct // one punctuation character
)

type token struct {
	kind tokenKind
	text string
}

// statement is one top-level statement: its text as written (trimmed, with
// leading and trailing comments removed) and its tokens.
type statement struct {
	sql      string
	tokens   []token
	lexError string // set when a string, comment or dollar quote is not closed
}

// split breaks sql into statements at top-level semicolons. Strings, quoted
// identifiers, dollar quotes and comments (nested block comments included) are
// understood, so a semicolon or keyword inside them is never taken as code.
// Statements with no tokens (empty, or only comments) are dropped.
func split(sql string, d domain.Dialect) []statement {
	lx := rulesFor(d)
	var (
		out        []statement
		cur        statement
		start, end = -1, -1 // byte range from the first to the end of the last token
	)
	flush := func() {
		if len(cur.tokens) > 0 || cur.lexError != "" {
			if start >= 0 {
				cur.sql = sql[start:end]
			}
			out = append(out, cur)
		}
		cur, start, end = statement{}, -1, -1
	}
	mark := func(from, to int) {
		if start < 0 {
			start = from
		}
		end = to
	}

	i := 0
	for i < len(sql) {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++

		case (c == '-' && strings.HasPrefix(sql[i:], "--") && (!lx.dashNeedsSpace || dashStartsComment(sql, i))) ||
			(c == '#' && lx.hashComments):
			// PostgreSQL and SQL Server end a line comment at a bare CR too; ending at the first CR or LF
			// is the safe reading for every dialect: text a server takes as code is never hidden.
			if nl := strings.IndexAny(sql[i:], "\r\n"); nl >= 0 {
				i += nl + 1
			} else {
				i = len(sql)
			}

		case c == '/' && strings.HasPrefix(sql[i:], "/*"):
			j, ok := skipBlockComment(sql, i, lx.nestedComments)
			if !ok {
				cur.lexError = "unterminated block comment"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			if lx.executableComments && (strings.HasPrefix(sql[i:], "/*!") || strings.HasPrefix(sql[i:], "/*M!")) {
				// The server runs the text inside, so this is code the guard cannot read as a comment.
				cur.lexError = "executable comment"
				mark(i, j)
			}
			i = j

		case c == ';':
			flush()
			i++

		case c == '\'':
			// E'...' allows backslash escapes; the E is the previous word, directly adjacent.
			escapes := lx.backslashStrings
			if n := len(cur.tokens); n > 0 && cur.tokens[n-1].kind == tokWord && cur.tokens[n-1].text == "E" && end == i {
				escapes = true
			}
			j, ok := 0, false
			if n := len(cur.tokens); lx.qQuotes && n > 0 && cur.tokens[n-1].kind == tokWord && (cur.tokens[n-1].text == "Q" || cur.tokens[n-1].text == "NQ") && end == i {
				j, ok = skipQQuoted(sql, i)
			} else {
				j, ok = skipQuoted(sql, i, '\'', escapes)
			}
			if !ok {
				cur.lexError = "unterminated string"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			cur.tokens = append(cur.tokens, token{kind: tokString})
			mark(i, j)
			i = j

		case c == '"' && lx.doubleQuoteString:
			j, ok := skipQuoted(sql, i, '"', true)
			if !ok {
				cur.lexError = "unterminated string"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			cur.tokens = append(cur.tokens, token{kind: tokString})
			mark(i, j)
			i = j

		case c == '[' && lx.bracketIdents:
			// SQLite: [name] has no escape and the first ] ends it. T-SQL: "]]" is a literal ].
			j := i + 1
			for j < len(sql) && (sql[j] != ']' || (lx.bracketEscape && j+1 < len(sql) && sql[j+1] == ']')) {
				if sql[j] == ']' {
					j++
				}
				j++
			}
			if j >= len(sql) {
				cur.lexError = "unterminated quoted identifier"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			j++
			cur.tokens = append(cur.tokens, token{kind: tokQuoted, text: strings.ReplaceAll(sql[i+1:j-1], "]]", "]")})
			mark(i, j)
			i = j

		case c == '`' && lx.backtickIdents:
			j, ok := skipQuoted(sql, i, '`', false)
			if !ok {
				cur.lexError = "unterminated quoted identifier"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			cur.tokens = append(cur.tokens, token{kind: tokQuoted, text: strings.ReplaceAll(sql[i+1:j-1], "``", "`")})
			mark(i, j)
			i = j

		case c == '"':
			j, ok := skipQuoted(sql, i, '"', false)
			if !ok {
				cur.lexError = "unterminated quoted identifier"
				mark(i, len(sql))
				i = len(sql)
				break
			}
			name := strings.ReplaceAll(sql[i+1:j-1], `""`, `"`)
			if startsUnicodeIdent(sql, i) {
				// U&"set\005fconfig" is the name set_config to the server; decode it so the name rules see it.
				decoded, ok := decodeUnicodeIdent(name)
				if !ok || followedByUescape(sql, j) {
					cur.lexError = "unsupported unicode escape in a quoted identifier"
				}
				name = decoded
			}
			cur.tokens = append(cur.tokens, token{kind: tokQuoted, text: name})
			mark(i, j)
			i = j

		case c == '$':
			if tag, ok := dollarTag(sql, i, cur.tokens, end == i); ok && lx.dollarQuotes {
				body := i + len(tag)
				close := strings.Index(sql[body:], tag)
				if close < 0 {
					cur.lexError = "unterminated dollar-quoted string"
					mark(i, len(sql))
					i = len(sql)
					break
				}
				j := body + close + len(tag)
				cur.tokens = append(cur.tokens, token{kind: tokString})
				mark(i, j)
				i = j
				break
			}
			// A positional parameter such as $1, or a lone dollar sign.
			j := i + 1
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
			cur.tokens = append(cur.tokens, token{kind: tokPunct, text: sql[i:j]})
			mark(i, j)
			i = j

		case c >= '0' && c <= '9':
			j := numberEnd(sql, i)
			cur.tokens = append(cur.tokens, token{kind: tokNumber, text: sql[i:j]})
			mark(i, j)
			i = j

		case isWordStart(sql, i):
			j := i
			for j < len(sql) {
				r, size := utf8.DecodeRuneInString(sql[j:])
				if r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				j += size
			}
			cur.tokens = append(cur.tokens, token{kind: tokWord, text: strings.ToUpper(sql[i:j])})
			mark(i, j)
			i = j

		default:
			// Any other character is one punctuation token (including a lone non-letter non-ASCII rune).
			_, size := utf8.DecodeRuneInString(sql[i:])
			cur.tokens = append(cur.tokens, token{kind: tokPunct, text: sql[i : i+size]})
			mark(i, i+size)
			i += size
		}
	}
	flush()
	return out
}

func isWordByte(b byte) bool {
	return b == '_' || b == '$' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= utf8.RuneSelf
}

func isWordStart(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r == '_' || unicode.IsLetter(r)
}

// dashStartsComment reports whether the "--" at i starts a comment in MySQL,
// which needs whitespace or a control character (or the end of the text) after it.
func dashStartsComment(s string, i int) bool {
	if i+2 >= len(s) {
		// A bare "--" at the very end is read as two minus signs, not a comment. The server
		// would take it as a comment, but a statement is cut at its last token, and text
		// that ends in "--" must lex the same way whether or not more text followed it.
		return false
	}
	c := s[i+2]
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' || c < 0x20
}

// skipBlockComment returns the index after the comment that starts at i. With
// nested, comments nest (PostgreSQL); without, the first "*/" ends it (MySQL).
func skipBlockComment(s string, i int, nested bool) (int, bool) {
	depth := 0
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], "/*") && (nested || depth == 0):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i, true
			}
		default:
			i++
		}
	}
	return len(s), false
}

// skipQQuoted returns the index after the Oracle alternative-quoted string whose
// opening quote is at i (the q or nq before it is already read): q'[text]', q'!text!'.
// The delimiter is the character after the quote; brackets close with their pair.
// The string ends at the delimiter followed by a quote.
func skipQQuoted(s string, i int) (int, bool) {
	if i+1 >= len(s) {
		return len(s), false
	}
	open := s[i+1]
	if open == ' ' || open == '\t' || open == '\n' || open == '\r' {
		return skipQuoted(s, i, '\'', false) // not a valid delimiter: Oracle reads a plain string
	}
	closeCh := open
	switch open {
	case '[':
		closeCh = ']'
	case '{':
		closeCh = '}'
	case '(':
		closeCh = ')'
	case '<':
		closeCh = '>'
	}
	for j := i + 2; j+1 < len(s); j++ {
		if s[j] == closeCh && s[j+1] == '\'' {
			return j + 2, true
		}
	}
	return len(s), false
}

// skipQuoted returns the index after the quoted run that starts at i. A doubled
// quote is an escaped quote; with escapes, a backslash also escapes the next byte.
func skipQuoted(s string, i int, quote byte, escapes bool) (int, bool) {
	for j := i + 1; j < len(s); j++ {
		switch {
		case escapes && s[j] == '\\':
			j++
		case s[j] == quote:
			if j+1 < len(s) && s[j+1] == quote {
				j++
				continue
			}
			return j + 1, true
		}
	}
	return len(s), false
}

// dollarTag returns the opening tag ($$ or $name$) when a dollar-quoted string
// starts at i. A dollar sign inside or directly after an identifier is part of
// that identifier, and $1 is a parameter, so neither opens a string.
func dollarTag(s string, i int, prev []token, adjacent bool) (string, bool) {
	if adjacent && len(prev) > 0 {
		if last := prev[len(prev)-1]; last.kind == tokWord || last.kind == tokNumber {
			return "", false
		}
	}
	j := i + 1
	if j < len(s) && s[j] >= '0' && s[j] <= '9' {
		return "", false
	}
	for j < len(s) {
		r, size := utf8.DecodeRuneInString(s[j:])
		if r == '$' {
			return s[i : j+1], true
		}
		if r != '_' && !unicode.IsLetter(r) && (j == i+1 || !unicode.IsDigit(r)) {
			return "", false
		}
		j += size
	}
	return "", false
}

// numberEnd returns the index after the numeric literal at i: hex (0x..), or digits with an
// optional fraction and exponent. It stops there, so a keyword written right after a number
// ("1DELETE", "1.INTO") is a word of its own, as SQL Server and MySQL read it, and never
// disappears into the number.
func numberEnd(s string, i int) int {
	j := i
	if s[j] == '0' && j+1 < len(s) && (s[j+1] == 'x' || s[j+1] == 'X') {
		j += 2
		for j < len(s) && isHexDigit(s[j]) {
			j++
		}
		return j
	}
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j < len(s) && s[j] == '.' {
		j++
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
	}
	if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
		k := j + 1
		if k < len(s) && (s[k] == '+' || s[k] == '-') {
			k++
		}
		if k < len(s) && s[k] >= '0' && s[k] <= '9' {
			for k < len(s) && s[k] >= '0' && s[k] <= '9' {
				k++
			}
			j = k
		}
	}
	return j
}

func isHexDigit(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}
