package sqlite

import (
	"regexp"
	"strings"
)

// SQLite keeps no catalog of generated-column expressions, CHECK constraints or index predicates:
// they live only in the CREATE text in sqlite_master. These helpers read that text. They know
// quotes ('..', "..", `..`, [..]) and nested parentheses, and nothing else about SQL.

// matchParen returns the text inside the first parenthesis group of s, and the text after it.
// ok is false when s has no complete group.
func matchParen(s string) (inside, after string, ok bool) {
	start, depth := -1, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'', '"', '`', '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			j := strings.IndexByte(s[i+1:], closer)
			for j >= 0 && c != '[' && i+1+j+1 < len(s) && s[i+1+j+1] == c { // a doubled quote is a quote character
				k := strings.IndexByte(s[i+1+j+2:], closer)
				if k < 0 {
					j = -1
					break
				}
				j += 2 + k
			}
			if j < 0 {
				return "", "", false
			}
			i += 1 + j
		case '(':
			if depth == 0 {
				start = i
			}
			depth++
		case ')':
			depth--
			if depth == 0 && start >= 0 {
				return s[start+1 : i], s[i+1:], true
			}
		}
	}
	return "", "", false
}

// tableBody is the column and constraint list of a CREATE TABLE statement.
func tableBody(createSQL string) string {
	in, _, _ := matchParen(createSQL)
	return in
}

// indexBody is the key list of a CREATE INDEX statement.
func indexBody(createSQL string) string {
	in, _, _ := matchParen(createSQL)
	return in
}

var whereRe = regexp.MustCompile(`(?is)^\s*WHERE\s+(.*?);?\s*$`)

// whereOf is the predicate of a partial index.
func whereOf(createSQL string) string {
	_, after, ok := matchParen(createSQL)
	if !ok {
		return ""
	}
	if m := whereRe.FindStringSubmatch(after); m != nil {
		return m[1]
	}
	return ""
}

// splitTopLevel splits at the commas that are outside quotes and parentheses.
func splitTopLevel(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'', '"', '`', '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			if j := strings.IndexByte(s[i+1:], closer); j >= 0 {
				i += 1 + j
			}
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[from:i]))
				from = i + 1
			}
		}
	}
	if rest := strings.TrimSpace(s[from:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

func unquote(name string) string {
	if len(name) >= 2 {
		switch name[0] {
		case '"', '`', '\'':
			if name[len(name)-1] == name[0] {
				return strings.ReplaceAll(name[1:len(name)-1], string(name[0])+string(name[0]), string(name[0]))
			}
		case '[':
			if name[len(name)-1] == ']' {
				return name[1 : len(name)-1]
			}
		}
	}
	return name
}

var (
	generatedRe = regexp.MustCompile(`(?i)\bAS\s*\(`)
	checkRe     = regexp.MustCompile(`(?i)(?:\bCONSTRAINT\s+("(?:[^"]|"")+"|\x60[^\x60]+\x60|\[[^\]]+\]|\w+)\s+)?\bCHECK\s*\(`)
	keyPartRe   = regexp.MustCompile(`(?i)\s+(ASC|DESC)\s*$`)
)

// generatedExpr finds the expression of a generated column in the column definitions.
func generatedExpr(defs []string, column string) string {
	for _, d := range defs {
		name, rest, _ := strings.Cut(d, " ")
		if unquote(name) != column {
			continue
		}
		if loc := generatedRe.FindStringIndex(rest); loc != nil {
			in, _, _ := matchParen(rest[loc[1]-1:])
			return in
		}
	}
	return ""
}

// checksOf finds the CHECK constraints in the column and table definitions.
func checksOf(defs []string) []checkDef {
	var out []checkDef
	for _, d := range defs {
		for rest := d; ; {
			loc := checkRe.FindStringSubmatchIndex(rest)
			if loc == nil {
				break
			}
			in, after, ok := matchParen(rest[loc[1]-1:])
			if !ok {
				break
			}
			ck := checkDef{Expression: in}
			if loc[2] >= 0 {
				ck.Name = unquote(rest[loc[2]:loc[3]])
			}
			out = append(out, ck)
			rest = after
		}
	}
	return out
}

type checkDef = struct{ Name, Expression string }

// trimKeyPart removes the sort order and the outer parentheses of an expression key part.
func trimKeyPart(s string) string {
	s = strings.TrimSpace(keyPartRe.ReplaceAllString(s, ""))
	if in, after, ok := matchParen(s); ok && strings.TrimSpace(after) == "" && strings.HasPrefix(s, "(") {
		return in
	}
	return s
}
