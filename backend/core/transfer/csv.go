package transfer

import (
	"bufio"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/errs"
)

// maxFieldBytes stops a file with an unterminated quote from filling memory.
const maxFieldBytes = 256 << 20

// csvReader reads delimiter-separated text. Unlike encoding/csv it keeps the difference between an unquoted
// empty field (NULL) and a quoted one (an empty string), accepts any delimiter and quote rune, and reports
// where it is. A bare quote inside an unquoted field is data.
type csvReader struct {
	br       *bufio.Reader
	delim    rune
	quote    rune // 0: no quoting
	nullText string
	line     int
}

func newCSVReader(r io.Reader, delim, quote rune, nullText string) *csvReader {
	return &csvReader{br: bufio.NewReaderSize(r, 256<<10), delim: delim, quote: quote, nullText: nullText, line: 1}
}

// next returns the next record, or io.EOF. Blank lines are skipped.
func (c *csvReader) next() ([]Field, error) {
	for {
		rec, blank, err := c.record()
		if err != nil {
			return nil, err
		}
		if !blank {
			return rec, nil
		}
	}
}

func (c *csvReader) record() (rec []Field, blank bool, err error) {
	var sb strings.Builder
	quoted, inField, sawDelim := false, false, false
	flush := func() {
		text := sb.String()
		rec = append(rec, Field{Text: text, Null: !quoted && text == c.nullText})
		sb.Reset()
		quoted, inField = false, false
	}
	for {
		r, size, rerr := c.br.ReadRune()
		if r == utf8.RuneError && size == 1 {
			return nil, false, errBadUTF8(c.line)
		}
		if rerr != nil {
			if rerr != io.EOF {
				return nil, false, errs.Wrap(errs.InvalidArgument, "The file could not be read.", rerr)
			}
			if !inField && !sawDelim {
				return nil, false, io.EOF
			}
			flush()
			return rec, false, nil
		}
		if sb.Len() > maxFieldBytes {
			return nil, false, errs.Newf(errs.InvalidArgument, "A field is longer than %d MB (line %d).", maxFieldBytes>>20, c.line).
				WithHint("Check the quote character: an unterminated quote swallows the rest of the file.")
		}
		switch {
		case r == c.quote && c.quote != 0 && !inField:
			quoted, inField = true, true
			if err := c.readQuoted(&sb); err != nil {
				return nil, false, err
			}
		case r == c.delim:
			flush()
			sawDelim = true
		case r == '\n' || (r == '\r' && c.peekLF()):
			if r == '\r' {
				_, _, _ = c.br.ReadRune()
			}
			c.line++
			if !inField && !sawDelim {
				return nil, true, nil
			}
			flush()
			return rec, false, nil
		default:
			inField = true
			sb.WriteRune(r)
		}
	}
}

func errBadUTF8(line int) error {
	return errs.Newf(errs.InvalidArgument, "The file has bytes that are not valid UTF-8 (line %d).", line).
		WithHint("Name the file's encoding (for example windows-1252) when importing.")
}

func (c *csvReader) peekLF() bool {
	b, err := c.br.Peek(1)
	return err == nil && b[0] == '\n'
}

// readQuoted reads up to the closing quote; a doubled quote is one literal quote.
func (c *csvReader) readQuoted(sb *strings.Builder) error {
	for {
		r, size, err := c.br.ReadRune()
		if r == utf8.RuneError && size == 1 {
			return errBadUTF8(c.line)
		}
		if err != nil {
			if err == io.EOF {
				return errs.Newf(errs.InvalidArgument, "A quoted field is never closed (line %d).", c.line).
					WithHint("Check the quote character, or turn quoting off.")
			}
			return errs.Wrap(errs.InvalidArgument, "The file could not be read.", err)
		}
		if r == '\n' {
			c.line++
		}
		if r != c.quote {
			sb.WriteRune(r)
			if sb.Len() > maxFieldBytes {
				return errs.Newf(errs.InvalidArgument, "A field is longer than %d MB (line %d).", maxFieldBytes>>20, c.line)
			}
			continue
		}
		next, _, err := c.br.ReadRune()
		switch {
		case err != nil:
			return nil // the quote closed the last field of the file
		case next == c.quote:
			sb.WriteRune(c.quote)
		default:
			_ = c.br.UnreadRune()
			return nil
		}
	}
}

// outField is one value for a writer.
type outField struct {
	text   string
	null   bool
	isText bool // a character string (subject to the formula-injection prefix)
}

// csvWriter writes delimiter-separated text with the quoting rules described on csvReader: NULL is the null text
// unquoted (empty by default); a string that would read back as NULL is quoted.
type csvWriter struct {
	w          *bufio.Writer
	delim      rune
	quote      rune
	nullText   string
	eol        string
	quoteAll   bool
	safePrefix bool
}

func (c *csvWriter) writeRecord(fields []outField) error {
	for i, f := range fields {
		if i > 0 {
			if _, err := c.w.WriteRune(c.delim); err != nil {
				return err
			}
		}
		if err := c.writeField(f); err != nil {
			return err
		}
	}
	_, err := c.w.WriteString(c.eol)
	return err
}

func (c *csvWriter) writeField(f outField) error {
	if f.null {
		_, err := c.w.WriteString(c.nullText)
		return err
	}
	s := f.text
	if f.isText && c.safePrefix && needsSafePrefix(s) {
		s = "'" + s
	}
	if !c.needsQuote(s) {
		_, err := c.w.WriteString(s)
		return err
	}
	q := string(c.quote)
	if _, err := c.w.WriteString(q); err != nil {
		return err
	}
	for len(s) > 0 {
		i := strings.IndexRune(s, c.quote)
		if i < 0 {
			_, err := c.w.WriteString(s)
			if err != nil {
				return err
			}
			break
		}
		if _, err := c.w.WriteString(s[:i+utf8.RuneLen(c.quote)] + q); err != nil {
			return err
		}
		s = s[i+utf8.RuneLen(c.quote):]
	}
	_, err := c.w.WriteString(q)
	return err
}

func (c *csvWriter) needsQuote(s string) bool {
	if c.quote == 0 {
		return false
	}
	if c.quoteAll || s == c.nullText {
		return true
	}
	return strings.ContainsRune(s, c.delim) || strings.ContainsRune(s, c.quote) || strings.ContainsAny(s, "\n\r")
}

// needsSafePrefix reports whether a spreadsheet would read s as a formula (OWASP's list: = + - @, tab, carriage return).
func needsSafePrefix(s string) bool {
	return s != "" && strings.IndexByte("=+-@\t\r", s[0]) >= 0
}
