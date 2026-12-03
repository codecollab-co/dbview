package approval

import (
	"fmt"
	"strings"
	"unicode"
)

// Escape returns sql as a person may safely read it: every character that can rewrite what a terminal or a page
// shows is written out as \xNN or \u{NNNN} instead of being sent as it is. That covers control characters (an ANSI
// sequence such as "cursor up, erase line" can overwrite the lines above), DEL, C1 controls, the bidirectional
// overrides and isolates that reorder text, zero-width and line-separator characters. Newline and tab stay.
// The text a person approves is the text that runs; this only decides how it is drawn.
func Escape(sql string) string {
	var b strings.Builder
	for _, r := range sql {
		switch {
		case !hidden(r) || r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x100 && r != 0xFEFF:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u{%x}`, r)
		}
	}
	return b.String()
}

// HasHidden reports whether Escape would change sql.
func HasHidden(sql string) bool { return Escape(sql) != sql }

func hidden(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7F && r <= 0x9F: // C0 (newline and tab are kept by Escape), DEL, C1
		return true
	case r >= 0x200B && r <= 0x200F, r >= 0x2028 && r <= 0x202E, r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069, r == 0xFEFF:
		return true // zero-width, LRM/RLM, line and paragraph separators, bidi embeddings and overrides, word joiner, isolates, BOM
	case r == unicode.ReplacementChar:
		return false
	}
	return unicode.Is(unicode.Cf, r) // any other invisible format character
}
