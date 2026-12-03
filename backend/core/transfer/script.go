package transfer

import (
	"bufio"
	"bytes"
	"io"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// maxStatementBytes stops an unterminated quote from filling memory.
const maxStatementBytes = 128 << 20

// scriptStatement is one statement of an SQL file.
type scriptStatement struct {
	Text  string
	Index int   // 1-based, counting every statement that was returned
	Line  int   // the line it starts on
	End   int64 // bytes of the text consumed after it (the place to resume from)
	// Skip says why the statement must not be run (a MySQL executable comment, a psql command); Text is then informational.
	Skip string
	// Copy holds the data lines of a COPY ... FROM STDIN statement. It must be read to the end before the next statement is read.
	Copy io.Reader
}

// scriptReader splits an SQL file into statements as it reads, so a file of any size runs in flat memory. It knows each
// dialect's quoting (strings, identifiers, comments, PostgreSQL dollar quotes), MySQL's DELIMITER command, PostgreSQL's
// COPY ... FROM STDIN data blocks, and SQLite's CREATE TRIGGER ... BEGIN ... END bodies.
type scriptReader struct {
	br    *bufio.Reader
	d     domain.Dialect
	delim []byte
	off   int64
	line  int
	index int
	data  *copyBlock
}

func newScriptReader(r io.Reader, d domain.Dialect, off int64, line, index int, delim string) *scriptReader {
	if delim == "" {
		delim = ";"
	}
	return &scriptReader{br: bufio.NewReaderSize(r, 256<<10), d: d, delim: []byte(delim), off: off, line: max(line, 1), index: index}
}

func (s *scriptReader) readByte() (byte, error) {
	c, err := s.br.ReadByte()
	if err == nil {
		s.off++
		if c == '\n' {
			s.line++
		}
	}
	return c, err
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

var (
	copyFromStdin = regexp.MustCompile(`(?is)^\s*copy\b.*\bfrom\s+stdin\b`)
	copyToTarget  = regexp.MustCompile(`(?is)\bto\s+(stdout|program)\b`)
)

// next returns the next statement, or io.EOF.
func (s *scriptReader) next() (scriptStatement, error) {
	if s.data != nil {
		if _, err := io.Copy(io.Discard, s.data); err != nil {
			return scriptStatement{}, err
		}
		s.data = nil
	}
	var buf []byte
	sig := false // buf holds something besides white space
	startLine := s.line
	var trig trigger // SQLite triggers carry semicolons in their body
	word := make([]byte, 0, 16)
	endWord := func() {
		if len(word) > 0 {
			trig.see(strings.ToLower(string(word)), s.d)
			word = word[:0]
		}
	}
	finish := func() (scriptStatement, bool) {
		endWord()
		text := strings.TrimSpace(string(buf))
		if text == "" {
			return scriptStatement{}, false
		}
		s.index++
		st := scriptStatement{Text: text, Index: s.index, Line: startLine, End: s.off}
		switch {
		case strings.HasPrefix(text, "/*!") && strings.HasSuffix(text, "*/") && !strings.Contains(text[3:len(text)-2], "*/"):
			st.Skip = "MySQL executable comment"
		case s.d == domain.DialectPostgres && copyFromStdin.MatchString(text) && !copyToTarget.MatchString(text):
			s.data = &copyBlock{s: s}
			st.Copy = s.data
		}
		return st, true
	}
	for {
		c, err := s.readByte()
		if err != nil {
			if err != io.EOF {
				return scriptStatement{}, errs.Wrap(errs.InvalidArgument, "The file could not be read.", err)
			}
			if st, ok := finish(); ok {
				return st, nil
			}
			return scriptStatement{}, io.EOF
		}
		if len(buf) > maxStatementBytes {
			return scriptStatement{}, errs.Newf(errs.InvalidArgument, "A statement is longer than %d MB (line %d).", maxStatementBytes>>20, startLine).
				WithHint("Check for an unterminated quote or comment.")
		}
		if !sig {
			if isSpace(c) {
				continue
			}
			startLine = s.line
			if c == 'd' || c == 'D' {
				if s.d == domain.DialectMySQL || s.d == domain.DialectMariaDB {
					if p, _ := s.br.Peek(9); len(p) == 9 && strings.EqualFold(string(p), "elimiter ") {
						if err := s.readDelimiter(); err != nil {
							return scriptStatement{}, err
						}
						continue
					}
				}
			}
			if c == '\\' && s.d == domain.DialectPostgres { // a psql command: not SQL
				rest, _ := s.readLine()
				s.index++
				return scriptStatement{Text: `\` + rest, Index: s.index, Line: s.line - 1, End: s.off, Skip: "psql command"}, nil
			}
		}

		// The delimiter first: a custom delimiter can start with a character that begins a comment or a quote.
		if c == s.delim[0] {
			endWord() // END before the semicolon of a trigger counts first
		}
		if c == s.delim[0] && !trig.holds() && s.atDelimiter() {
			if !sig {
				continue
			}
			if st, ok := finish(); ok {
				return st, nil
			}
			continue
		}

		switch {
		case c == '\'':
			sig = true
			endWord()
			bs := isMySQLFamily(s.d) || (s.d == domain.DialectPostgres && eString(buf))
			if buf, err = s.readQuoted(append(buf, c), '\'', bs); err != nil {
				return scriptStatement{}, err
			}
		case c == '"':
			sig = true
			endWord()
			if buf, err = s.readQuoted(append(buf, c), '"', isMySQLFamily(s.d)); err != nil {
				return scriptStatement{}, err
			}
		case c == '`' && s.d != domain.DialectPostgres:
			sig = true
			endWord()
			if buf, err = s.readQuoted(append(buf, c), '`', false); err != nil {
				return scriptStatement{}, err
			}
		case c == '-' && s.peekIs('-') && (s.d != domain.DialectMySQL && s.d != domain.DialectMariaDB || s.dashSpace()):
			endWord()
			s.skipLine()
			if sig {
				buf = append(buf, '\n')
			}
		case c == '#' && isMySQLFamily(s.d):
			endWord()
			s.skipLine()
			if sig {
				buf = append(buf, '\n')
			}
		case c == '/' && s.peekIs('*'):
			endWord()
			p, _ := s.br.Peek(2)
			if len(p) == 2 && ((p[1] == '!' && isMySQLFamily(s.d)) || p[1] == '+') { // an executable comment or a hint belongs to the statement
				sig = true
				buf = append(buf, c)
				if buf, err = s.readBlock(buf, false); err != nil {
					return scriptStatement{}, err
				}
			} else {
				if _, err = s.readBlock(nil, s.d == domain.DialectPostgres); err != nil {
					return scriptStatement{}, err
				}
				if sig {
					buf = append(buf, ' ')
				}
			}
		case c == '$' && s.d == domain.DialectPostgres && (len(buf) == 0 || !isIdentByte(buf[len(buf)-1])):
			sig = true
			endWord()
			buf = append(buf, c)
			if tag, ok := s.dollarTag(); ok {
				if buf, err = s.readDollar(append(buf, tag...), "$"+string(tag)); err != nil {
					return scriptStatement{}, err
				}
			}
		default:
			sig = true
			buf = append(buf, c)
			if isIdentByte(c) {
				word = append(word, c)
			} else {
				endWord()
			}
		}
	}
}

// trigger follows CREATE TRIGGER ... BEGIN ... END in SQLite, where the body holds semicolons.
type trigger struct {
	words []string
	on    bool
	body  bool
	depth int
}

func (t *trigger) see(w string, d domain.Dialect) {
	if d != domain.DialectSQLite {
		return
	}
	if !t.on && len(t.words) < 4 {
		t.words = append(t.words, w)
		if w == "trigger" && t.words[0] == "create" {
			t.on = true
		}
		return
	}
	if !t.on {
		return
	}
	switch w {
	case "begin":
		if !t.body {
			t.body, t.depth = true, 1
		}
	case "case":
		if t.body {
			t.depth++
		}
	case "end":
		if t.body {
			t.depth--
		}
	}
}

// holds reports whether a semicolon now is still inside a trigger body.
func (t *trigger) holds() bool { return t.on && t.body && t.depth > 0 }

func eString(buf []byte) bool {
	n := len(buf)
	return n > 0 && (buf[n-1] == 'e' || buf[n-1] == 'E') && (n == 1 || !isIdentByte(buf[n-2]))
}

func (s *scriptReader) peekIs(c byte) bool {
	p, err := s.br.Peek(1)
	return err == nil && p[0] == c
}

// dashSpace reports whether the second dash of "--" is followed by white space (MySQL needs it for a comment).
func (s *scriptReader) dashSpace() bool {
	p, err := s.br.Peek(2)
	return err != nil && len(p) == 1 || (len(p) == 2 && (isSpace(p[1]) || p[1] < 0x20))
}

func (s *scriptReader) atDelimiter() bool {
	if len(s.delim) == 1 {
		return true
	}
	p, err := s.br.Peek(len(s.delim) - 1)
	if err != nil || !bytes.Equal(p, s.delim[1:]) {
		return false
	}
	_, _ = s.br.Discard(len(s.delim) - 1)
	s.off += int64(len(s.delim) - 1)
	return true
}

func (s *scriptReader) readLine() (string, error) {
	var b []byte
	for {
		c, err := s.readByte()
		if err != nil || c == '\n' {
			return strings.TrimRight(string(b), "\r"), err
		}
		b = append(b, c)
	}
}

func (s *scriptReader) skipLine() {
	for {
		c, err := s.readByte()
		if err != nil || c == '\n' {
			return
		}
	}
}

func (s *scriptReader) readDelimiter() error {
	line, _ := s.readLine() // "DELIMITER //"
	v := strings.TrimSpace(line[len("elimiter"):])
	if v == "" || strings.ContainsAny(v, " \t") {
		return errs.Newf(errs.InvalidArgument, "Line %d: DELIMITER needs one word, for example DELIMITER //.", s.line-1)
	}
	s.delim = []byte(v)
	return nil
}

// readQuoted reads to the closing quote (buf already holds the opening one). A doubled quote stays inside; with backslash set so does an escaped one.
func (s *scriptReader) readQuoted(buf []byte, q byte, backslash bool) ([]byte, error) {
	for {
		c, err := s.readByte()
		if err != nil {
			return nil, errs.Newf(errs.InvalidArgument, "A quoted string or name is never closed (it starts near line %d).", s.line).
				WithHint("Check the quotes, or the DELIMITER lines.")
		}
		buf = append(buf, c)
		switch {
		case backslash && c == '\\':
			n, err := s.readByte()
			if err != nil {
				return nil, errs.New(errs.InvalidArgument, "The file ends inside a quoted string.")
			}
			buf = append(buf, n)
		case c == q:
			if s.peekIs(q) {
				n, _ := s.readByte()
				buf = append(buf, n)
				continue
			}
			return buf, nil
		}
		if len(buf) > maxStatementBytes {
			return nil, errs.Newf(errs.InvalidArgument, "A statement is longer than %d MB.", maxStatementBytes>>20)
		}
	}
}

// readBlock reads a block comment whose "/" was just consumed (the "*" is next). With keep the text is appended to buf.
func (s *scriptReader) readBlock(buf []byte, nested bool) ([]byte, error) {
	star, _ := s.readByte()
	if buf != nil {
		buf = append(buf, star)
	}
	depth := 1
	var prev byte
	for depth > 0 {
		c, err := s.readByte()
		if err != nil {
			return nil, errs.Newf(errs.InvalidArgument, "A comment is never closed (it starts near line %d).", s.line)
		}
		if buf != nil {
			buf = append(buf, c)
		}
		switch {
		case prev == '*' && c == '/':
			depth--
			prev = 0
			continue
		case nested && prev == '/' && c == '*':
			depth++
			prev = 0
			continue
		}
		prev = c
	}
	return buf, nil
}

// dollarTag reads the tag of a PostgreSQL dollar quote whose first "$" was just consumed; ok is false when this "$" opens no quote.
func (s *scriptReader) dollarTag() ([]byte, bool) {
	p, _ := s.br.Peek(64)
	for i, c := range p {
		switch {
		case c == '$':
			if i > 0 && p[0] >= '0' && p[0] <= '9' {
				return nil, false
			}
			tag := append([]byte{}, p[:i+1]...)
			_, _ = s.br.Discard(i + 1)
			s.off += int64(i + 1)
			return tag, true
		case !isIdentByte(c):
			return nil, false
		}
	}
	return nil, false
}

// readDollar reads to the closing tag; buf holds the opening one.
func (s *scriptReader) readDollar(buf []byte, closing string) ([]byte, error) {
	cl := []byte(closing)
	for {
		c, err := s.readByte()
		if err != nil {
			return nil, errs.Newf(errs.InvalidArgument, "A dollar-quoted string is never closed (it starts near line %d).", s.line)
		}
		buf = append(buf, c)
		if c == '$' && bytes.HasSuffix(buf, cl) {
			return buf, nil
		}
		if len(buf) > maxStatementBytes {
			return nil, errs.Newf(errs.InvalidArgument, "A statement is longer than %d MB.", maxStatementBytes>>20)
		}
	}
}

// copyBlock reads the data lines of a COPY ... FROM STDIN statement, up to the "\." line, and presents them as a stream.
type copyBlock struct {
	s     *scriptReader
	begun bool
	done  bool
	line  []byte // the rest of the current line
	pos   int
}

func (c *copyBlock) Read(p []byte) (int, error) {
	if !c.begun { // the data starts on the line after the statement
		c.begun = true
		c.s.skipRestOfLine()
	}
	n := 0
	for n < len(p) {
		if c.pos >= len(c.line) {
			if c.done {
				if n == 0 {
					return 0, io.EOF
				}
				return n, nil
			}
			if err := c.nextLine(); err != nil {
				return n, err
			}
			continue
		}
		m := copy(p[n:], c.line[c.pos:])
		n += m
		c.pos += m
	}
	return n, nil
}

func (s *scriptReader) skipRestOfLine() {
	// The statement ended at its semicolon; anything else on that line (a newline) is not data.
	for {
		p, err := s.br.Peek(1)
		if err != nil || (p[0] != ' ' && p[0] != '\t' && p[0] != '\r' && p[0] != '\n') {
			return
		}
		c, _ := s.readByte()
		if c == '\n' {
			return
		}
	}
}

func (c *copyBlock) nextLine() error {
	line, err := c.s.br.ReadBytes('\n')
	c.s.off += int64(len(line))
	if len(line) > 0 && line[len(line)-1] == '\n' {
		c.s.line++
	}
	if err != nil && err != io.EOF {
		return errs.Wrap(errs.InvalidArgument, "The file could not be read.", err)
	}
	if err == io.EOF && len(line) == 0 {
		return errs.New(errs.InvalidArgument, `A COPY block is not closed: the file ended before the "\." line.`)
	}
	if t := bytes.TrimRight(line, "\r\n"); string(t) == `\.` {
		c.done = true
		c.line, c.pos = nil, 0
		return nil
	}
	c.line, c.pos = line, 0
	return nil
}

// SplitScript splits SQL text into its statements with the rules of dialect (quotes, comments, dollar quotes, DELIMITER,
// COPY data blocks, trigger bodies). Statements that must not run (comment-only, psql commands) are left out; a COPY
// statement is followed by nothing: its data lines are dropped here.
func SplitScript(r io.Reader, d domain.Dialect) ([]string, error) {
	sr := newScriptReader(r, d, 0, 1, 0, "")
	var out []string
	for {
		st, err := sr.next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if st.Skip == "" {
			out = append(out, st.Text)
		}
	}
}
