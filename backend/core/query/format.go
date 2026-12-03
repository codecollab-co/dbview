package query

import (
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// FormatSQL lays out SQL for reading: keywords in upper case, one clause per
// line, one select item per line. It never changes a string, a quoted name or a
// comment, and never reorders tokens. It is a layout aid, not a parser: SQL it
// does not understand keeps its order and is indented by parentheses only.
//
// Before returning, it lexes its own output and compares the tokens with the
// input; if they differ it fails instead of returning SQL that might mean
// something else.
func FormatSQL(sql string, d domain.Dialect) (string, error) {
	if !d.Valid() {
		return "", errs.New(errs.InvalidArgument, "Unknown SQL dialect.")
	}
	toks, err := lexFormat(sql, d)
	if err != nil {
		return "", err
	}
	out := layoutFormat(toks)
	back, err := lexFormat(out, d)
	if err != nil || !sameTokens(toks, back) {
		return "", errs.New(errs.Internal, "The formatter could not lay this SQL out safely.").
			WithHint("Use the SQL as written.")
	}
	return out, nil
}

type ftKind uint8

const (
	ftWord     ftKind = iota // bare word: keyword or name; compared without case
	ftVerbatim               // string, quoted name or number: copied unchanged
	ftComment
	ftOp    // a run of operator characters, or "::"
	ftPunct // ( ) , ; .
)

type ftok struct {
	kind ftKind
	text string
	// lineComment ends at the end of the line, so nothing may follow it on that line.
	lineComment bool
}

func sameTokens(a, b []ftok) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].kind != b[i].kind {
			return false
		}
		if a[i].kind == ftWord && !strings.EqualFold(a[i].text, b[i].text) || a[i].kind != ftWord && a[i].text != b[i].text {
			return false
		}
	}
	return true
}

const opChars = "<>=!+-*/|&%^~?@:#"

func lexFormat(s string, d domain.Dialect) ([]ftok, error) {
	var out []ftok
	unclosed := func(what string) error {
		return errs.New(errs.InvalidArgument, "The SQL has an unclosed "+what+".").WithDetail("field: sql")
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case strings.HasPrefix(s[i:], "--") || c == '#' && isMySQLFamily(d):
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				j = len(s) - i
			}
			out = append(out, ftok{kind: ftComment, text: strings.TrimRight(s[i:i+j], "\r"), lineComment: true})
			i += j
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return nil, unclosed("comment")
			}
			out = append(out, ftok{kind: ftComment, text: s[i : i+j+4]})
			i += j + 4
		case c == '\'' || c == '"' || c == '`':
			j, ok := skipQuote(s, i, c, isMySQLFamily(d) && c != '`')
			if !ok {
				return nil, unclosed("quote")
			}
			out = append(out, ftok{kind: ftVerbatim, text: s[i:j]})
			i = j
		case c == '$' && d == domain.DialectPostgres && dollarQuoteAt(s, i) != "":
			tag := dollarQuoteAt(s, i)
			j := strings.Index(s[i+len(tag):], tag)
			if j < 0 {
				return nil, unclosed("dollar-quoted string")
			}
			end := i + len(tag) + j + len(tag)
			out = append(out, ftok{kind: ftVerbatim, text: s[i:end]})
			i = end
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' && !prevIsName(out):
			j := i + 1
			for j < len(s) && (isNameByte(s[j]) || s[j] == '.') {
				j++
			}
			// 1e-5 and 1E+5 keep their sign.
			if j < len(s)-1 && (s[j] == '+' || s[j] == '-') && (s[j-1] == 'e' || s[j-1] == 'E') && s[j+1] >= '0' && s[j+1] <= '9' && !strings.HasPrefix(s[i:], "0x") {
				j += 2
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
			}
			out = append(out, ftok{kind: ftVerbatim, text: s[i:j]})
			i = j
		case isNameByte(c) || c >= 0x80:
			j := i
			for j < len(s) && (isNameByte(s[j]) || s[j] >= 0x80) {
				j++
			}
			// E'..', X'..', B'..' and N'..' are one literal.
			if j < len(s) && s[j] == '\'' && j-i == 1 && strings.ContainsRune("EeXxBbNn", rune(s[i])) {
				end, ok := skipQuote(s, j, '\'', s[i] == 'E' || s[i] == 'e' || isMySQLFamily(d))
				if !ok {
					return nil, unclosed("quote")
				}
				out = append(out, ftok{kind: ftVerbatim, text: s[i:end]})
				i = end
				break
			}
			out = append(out, ftok{kind: ftWord, text: s[i:j]})
			i = j
		case strings.IndexByte("(),;.", c) >= 0:
			out = append(out, ftok{kind: ftPunct, text: string(c)})
			i++
		case strings.IndexByte(opChars, c) >= 0:
			j := i + 1
			for j < len(s) && strings.IndexByte(opChars, s[j]) >= 0 && !strings.HasPrefix(s[j:], "--") && !strings.HasPrefix(s[j:], "/*") {
				j++
			}
			out = append(out, ftok{kind: ftOp, text: s[i:j]})
			i = j
		default: // $ outside a dollar quote, [ ], { }, \ and other characters
			out = append(out, ftok{kind: ftOp, text: string(c)})
			i++
		}
	}
	return out, nil
}

func isMySQLFamily(d domain.Dialect) bool {
	return d == domain.DialectMySQL || d == domain.DialectMariaDB
}

func prevIsName(out []ftok) bool {
	if len(out) == 0 {
		return false
	}
	p := out[len(out)-1]
	return p.kind == ftWord || p.kind == ftVerbatim || p.text == ")"
}

func isNameByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// dollarQuoteAt returns "$tag$" when a dollar quote starts at s[i], else "".
func dollarQuoteAt(s string, i int) string {
	for j := i + 1; j < len(s); j++ {
		switch c := s[j]; {
		case c == '$':
			return s[i : j+1]
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || j > i+1 && c >= '0' && c <= '9':
		default:
			return ""
		}
	}
	return ""
}

// skipQuote returns the index after the quote that closes the one at i.
func skipQuote(s string, i int, q byte, backslash bool) (int, bool) {
	for j := i + 1; j < len(s); j++ {
		switch {
		case backslash && s[j] == '\\':
			j++
		case s[j] == q:
			if j+1 < len(s) && s[j+1] == q {
				j++
				continue
			}
			return j + 1, true
		}
	}
	return 0, false
}

var keywords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`SELECT FROM WHERE GROUP BY ORDER HAVING LIMIT OFFSET UNION ALL INTERSECT EXCEPT JOIN INNER LEFT
		RIGHT FULL OUTER CROSS NATURAL ON USING AS AND OR NOT IN IS NULL LIKE ILIKE BETWEEN EXISTS CASE WHEN THEN ELSE END DISTINCT
		WITH VALUES INSERT INTO UPDATE SET DELETE ASC DESC RETURNING`) {
		keywords[w] = true
	}
}

// clauseWords start a new line at the current depth.
var clauseWords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "HAVING": true, "LIMIT": true, "OFFSET": true, "VALUES": true, "SET": true,
	"RETURNING": true, "UNION": true, "INTERSECT": true, "EXCEPT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"GROUP": true, "ORDER": true,
}

var joinWords = map[string]bool{"JOIN": true, "INNER": true, "LEFT": true, "RIGHT": true, "FULL": true, "CROSS": true, "NATURAL": true, "OUTER": true}

// level is one parenthesis depth while laying out.
type level struct {
	list      bool // inside a SELECT or SET list: a comma starts a new line
	multiline bool // a clause started a line here, so the closing parenthesis gets its own line
	inCase    int
	between   bool
}

// nameAfter words are followed by a table name, which keeps its case even if it spells a keyword.
var nameAfter = map[string]bool{"FROM": true, "JOIN": true, "INTO": true, "UPDATE": true, "TABLE": true}

func layoutFormat(toks []ftok) string {
	var b strings.Builder
	stack := []*level{{}}
	top := func() *level { return stack[len(stack)-1] }
	atLineStart, fresh := true, true // fresh: nothing written yet in this statement
	pendingItems := false            // SELECT or SET was just written: the first item goes on the next line
	var prev ftok
	prevUp := ""

	newline := func() {
		if b.Len() > 0 && !atLineStart {
			b.WriteByte('\n')
		}
		atLineStart = true
	}
	// write puts text on the current line; at the start of a line it indents by depth plus extra.
	write := func(extra int, text string) {
		if atLineStart {
			if !fresh {
				b.WriteString(strings.Repeat("  ", len(stack)-1+extra))
			}
			atLineStart = false
		}
		fresh = false
		b.WriteString(text)
	}
	for i, t := range toks {
		up := ""
		if t.kind == ftWord {
			up = strings.ToUpper(t.text)
		}
		next := ""
		if i+1 < len(toks) {
			next = toks[i+1].text
		}
		// The first token after SELECT or SET starts the item list, unless it is DISTINCT or ALL.
		if pendingItems && up != "DISTINCT" && up != "ALL" && t.kind != ftComment {
			newline()
			pendingItems = false
		}
		prefix := prev.kind == ftOp && (prev.text == "::" || prev.text == ":" || prev.text == "@" || prev.text == "$")
		tight := prev.text == "(" && prev.kind == ftPunct || prev.text == "." && prev.kind == ftPunct || prefix
		l := top()
		switch {
		case t.kind == ftComment:
			if !atLineStart {
				b.WriteByte(' ')
			}
			write(1, t.text)
			if t.lineComment {
				newline()
			}
		case t.kind == ftPunct && t.text == ";":
			write(0, ";")
			b.WriteString("\n\n")
			atLineStart, fresh, pendingItems = true, true, false
			stack = []*level{{}}
		case t.kind == ftPunct && t.text == "(":
			// A call or a definition (name followed by "(") has no space before it.
			if !atLineStart && !tight && (prev.kind != ftWord || (keywords[prevUp] && prevUp != "LEFT" && prevUp != "RIGHT")) {
				b.WriteByte(' ')
			}
			write(1, "(")
			stack = append(stack, &level{})
		case t.kind == ftPunct && t.text == ")":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			if l.multiline {
				newline()
			}
			write(0, ")")
		case t.kind == ftPunct && t.text == ",":
			write(1, ",")
			if l.list {
				newline()
			}
		case t.kind == ftPunct && t.text == ".":
			write(1, ".")
		case t.kind == ftWord && isClause(up, prevUp) && (len(stack) == 1 || up == "SELECT" || l.multiline):
			newline()
			l.multiline, l.list, l.inCase, l.between = true, up == "SELECT" || up == "SET", 0, false
			write(0, up)
			pendingItems = l.list
		default:
			text := t.text
			isJoin := joinWords[up] && next != "(" && !nameAfter[prevUp] // LEFT(x, 2) is a function; FROM full names a table
			if t.kind == ftWord && keywords[up] && !nameAfter[prevUp] && (next != "(" || !joinWords[up]) {
				text = up
			}
			extra := 1
			if isJoin && !joinWords[prevUp] {
				newline()
				extra = 0
			}
			indented := false
			if (up == "AND" || up == "OR") && l.inCase == 0 && !l.between {
				newline()
				write(1, "")
				indented = true
			}
			switch up {
			case "CASE":
				l.inCase++
			case "END":
				l.inCase = max(l.inCase-1, 0)
			case "BETWEEN":
				l.between = true
			case "AND":
				l.between = false
			}
			if !atLineStart && !indented && !tight && (t.kind != ftOp || t.text != "::") {
				b.WriteByte(' ')
			}
			write(extra, text)
		}
		prev, prevUp = t, up
	}
	return strings.TrimRight(b.String(), "\n ") + "\n"
}

// isClause reports whether a word starts a clause. UPDATE, DELETE and SET do not
// after FOR, ON or DO (FOR UPDATE, ON DELETE, DO UPDATE SET).
func isClause(up, prevUp string) bool {
	if !clauseWords[up] {
		return false
	}
	if up == "UPDATE" || up == "DELETE" {
		return prevUp != "FOR" && prevUp != "ON" && prevUp != "DO"
	}
	return true
}
