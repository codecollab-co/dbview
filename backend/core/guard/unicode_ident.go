package guard

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// startsUnicodeIdent reports whether the quote at sql[i] opens a PostgreSQL
// U&"..." identifier: a U right before "&", with no word character before the U.
func startsUnicodeIdent(sql string, i int) bool {
	if i < 2 || sql[i-1] != '&' || (sql[i-2] != 'U' && sql[i-2] != 'u') {
		return false
	}
	return i == 2 || !isWordByte(sql[i-3])
}

// followedByUescape reports whether the next word after pos is UESCAPE, which
// changes the escape character. The Guard does not follow it: such a statement is unknown.
func followedByUescape(sql string, pos int) bool {
	rest := strings.TrimLeft(sql[pos:], " \t\r\n")
	return len(rest) >= 7 && strings.EqualFold(rest[:7], "UESCAPE") && (len(rest) == 7 || !isWordByte(rest[7]))
}

// decodeUnicodeIdent decodes the backslash escapes of a U&"..." name (\XXXX, \+XXXXXX
// and \\) the way PostgreSQL does, so the function-name rules see the real name.
// It reports false for a malformed escape.
func decodeUnicodeIdent(name string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(name); {
		if name[i] != '\\' {
			r, size := utf8.DecodeRuneInString(name[i:])
			b.WriteRune(r)
			i += size
			continue
		}
		if i+1 < len(name) && name[i+1] == '\\' {
			b.WriteByte('\\')
			i += 2
			continue
		}
		r, n, ok := hexEscape(name[i+1:])
		if !ok {
			return "", false
		}
		i += 1 + n
		// A surrogate pair is written as two \XXXX escapes.
		if r >= 0xD800 && r < 0xDC00 && i < len(name) && name[i] == '\\' {
			if lo, n2, ok := hexEscape(name[i+1:]); ok && lo >= 0xDC00 && lo < 0xE000 {
				r = 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00)
				i += 1 + n2
			}
		}
		if !utf8.ValidRune(r) {
			return "", false
		}
		b.WriteRune(r)
	}
	return b.String(), true
}

// hexEscape reads "XXXX" or "+XXXXXX" at the start of s.
func hexEscape(s string) (rune, int, bool) {
	digits := 4
	skip := 0
	if strings.HasPrefix(s, "+") {
		digits, skip = 6, 1
	}
	if len(s) < skip+digits {
		return 0, 0, false
	}
	v, err := strconv.ParseInt(s[skip:skip+digits], 16, 32)
	if err != nil {
		return 0, 0, false
	}
	return rune(v), skip + digits, true
}
