package transfer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// rowWriter writes the rows of one export in one format.
type rowWriter interface {
	begin(cols []domain.Column) error
	row(r domain.Row) error
	end() error
}

// maxSheetRows is the most rows an XLSX sheet holds.
const maxSheetRows = 1 << 20

var timeLayouts = []string{
	"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999-07", "2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999", "2006-01-02", "15:04:05.999999999",
}

// cellText renders a cell as text for the text formats. null is true for a NULL cell.
func cellText(c domain.Cell, dateFormat string) (text string, null bool) {
	switch c.Kind {
	case domain.CellNull:
		return "", true
	case domain.CellTime:
		if dateFormat != "" {
			for _, l := range timeLayouts {
				if t, err := time.Parse(l, c.Text); err == nil {
					return t.Format(dateFormat), false
				}
			}
		}
	}
	return c.String(), false
}

func outFields(r domain.Row, dateFormat string, buf []outField) []outField {
	buf = buf[:0]
	for _, c := range r {
		t, null := cellText(c, dateFormat)
		buf = append(buf, outField{text: t, null: null, isText: c.Kind == domain.CellText})
	}
	return buf
}

func headerFields(cols []domain.Column) []outField {
	out := make([]outField, len(cols))
	for i, c := range cols {
		out[i] = outField{text: c.Name}
	}
	return out
}

// uniqueNames makes column names usable as JSON keys: a repeated name gets _2, _3...
func uniqueNames(cols []domain.Column) []string {
	seen := map[string]int{}
	out := make([]string, len(cols))
	for i, c := range cols {
		n := c.Name
		for seen[n] > 0 {
			seen[c.Name]++
			n = c.Name + "_" + strconv.Itoa(seen[c.Name])
		}
		seen[n]++
		out[i] = n
	}
	return out
}

// ---- CSV and TSV

type csvRows struct {
	w        *csvWriter
	noHeader bool
	dateFmt  string
	buf      []outField
}

func (c *csvRows) begin(cols []domain.Column) error {
	if c.noHeader {
		return nil
	}
	return c.w.writeRecord(headerFields(cols))
}

func (c *csvRows) row(r domain.Row) error {
	c.buf = outFields(r, c.dateFmt, c.buf)
	return c.w.writeRecord(c.buf)
}

func (c *csvRows) end() error { return c.w.w.Flush() }

func newCSVRows(w io.Writer, f Format, o ExportOptions) (*csvRows, error) {
	defDelim := ','
	if f == FormatTSV {
		defDelim = '\t'
	}
	delim, err := single("delimiter", o.Delimiter, defDelim, false)
	if err != nil {
		return nil, err
	}
	quote, err := single("quote", o.Quote, '"', true)
	if err != nil {
		return nil, err
	}
	if delim == quote {
		return nil, errs.New(errs.InvalidArgument, "The delimiter and the quote must differ.")
	}
	eol := "\n"
	if o.CRLF {
		eol = "\r\n"
	}
	return &csvRows{
		w:        &csvWriter{w: bufio.NewWriterSize(w, 64<<10), delim: delim, quote: quote, nullText: o.NullText, eol: eol, quoteAll: o.QuoteAll, safePrefix: !o.NoSafePrefix},
		noHeader: o.NoHeader, dateFmt: o.DateFormat,
	}, nil
}

// ---- JSON and JSON Lines

type jsonRows struct {
	w       *bufio.Writer
	lines   bool
	names   [][]byte // encoded keys, with the colon
	n       int64
	dateFmt string
}

func jsonString(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(b.Bytes(), "\n")
}

func (j *jsonRows) begin(cols []domain.Column) error {
	for _, n := range uniqueNames(cols) {
		j.names = append(j.names, append(jsonString(n), ':'))
	}
	if !j.lines {
		_, err := j.w.WriteString("[")
		return err
	}
	return nil
}

func (j *jsonRows) row(r domain.Row) error {
	switch {
	case j.lines && j.n > 0:
		_ = j.w.WriteByte('\n')
	case !j.lines && j.n > 0:
		_, _ = j.w.WriteString(",\n")
	case !j.lines:
		_ = j.w.WriteByte('\n')
	}
	j.n++
	_ = j.w.WriteByte('{')
	for i, c := range r {
		if i > 0 {
			_ = j.w.WriteByte(',')
		}
		_, _ = j.w.Write(j.names[i])
		v, err := j.value(c)
		if err != nil {
			return err
		}
		_, _ = j.w.Write(v)
	}
	return j.w.WriteByte('}')
}

// value writes a cell as JSON: native numbers, booleans and nested JSON; everything else as a string.
func (j *jsonRows) value(c domain.Cell) ([]byte, error) {
	switch c.Kind {
	case domain.CellJSON:
		if json.Valid([]byte(c.Text)) {
			return bytes.TrimSpace([]byte(c.Text)), nil
		}
	case domain.CellFloat:
		if math.IsNaN(c.Float) || math.IsInf(c.Float, 0) {
			return jsonString(c.String()), nil
		}
	case domain.CellTime, domain.CellNull, domain.CellBool, domain.CellInt:
	default:
		return jsonString(c.Text), nil
	}
	if c.Kind == domain.CellTime {
		t, _ := cellText(c, j.dateFmt)
		return jsonString(t), nil
	}
	return c.MarshalJSON()
}

func (j *jsonRows) end() error {
	switch {
	case j.lines && j.n > 0:
		_ = j.w.WriteByte('\n')
	case !j.lines && j.n > 0:
		_, _ = j.w.WriteString("\n]\n")
	case !j.lines:
		_, _ = j.w.WriteString("]\n")
	}
	return j.w.Flush()
}

// ---- Markdown

type markdownRows struct {
	w        *bufio.Writer
	nullText string
	dateFmt  string
}

var mdEscape = strings.NewReplacer("|", `\|`, "\r\n", "<br>", "\n", "<br>", "\r", "<br>")

func (m *markdownRows) line(cells []string) error {
	_ = m.w.WriteByte('|')
	for _, c := range cells {
		_ = m.w.WriteByte(' ')
		_, _ = m.w.WriteString(mdEscape.Replace(c))
		_, _ = m.w.WriteString(" |")
	}
	return m.w.WriteByte('\n')
}

func (m *markdownRows) begin(cols []domain.Column) error {
	names, rule := make([]string, len(cols)), make([]string, len(cols))
	for i, c := range cols {
		names[i], rule[i] = c.Name, "---"
	}
	if err := m.line(names); err != nil {
		return err
	}
	_ = m.w.WriteByte('|')
	for _, r := range rule {
		_, _ = m.w.WriteString(" " + r + " |")
	}
	return m.w.WriteByte('\n')
}

func (m *markdownRows) row(r domain.Row) error {
	cells := make([]string, len(r))
	for i, c := range r {
		t, null := cellText(c, m.dateFmt)
		if null {
			t = m.nullText
		}
		cells[i] = t
	}
	return m.line(cells)
}

func (m *markdownRows) end() error { return m.w.Flush() }

// ---- SQL script

type sqlRows struct {
	w       *bufio.Writer
	dialect domain.Dialect
	table   string // quoted
	cols    string // quoted, comma separated
	batch   int
	ddl     string
	inBatch int
}

func (s *sqlRows) begin(cols []domain.Column) error {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = quoteIdent(s.dialect, c.Name)
	}
	s.cols = strings.Join(names, ", ")
	_, _ = s.w.WriteString("-- Exported by DBView\n")
	if s.ddl != "" {
		_, _ = s.w.WriteString(strings.TrimRight(s.ddl, "; \n") + ";\n\n")
	}
	return nil
}

func (s *sqlRows) row(r domain.Row) error {
	if s.inBatch == 0 {
		_, _ = s.w.WriteString("INSERT INTO " + s.table + " (" + s.cols + ") VALUES\n")
	} else {
		_, _ = s.w.WriteString(",\n")
	}
	_ = s.w.WriteByte('(')
	for i, c := range r {
		if i > 0 {
			_, _ = s.w.WriteString(", ")
		}
		lit, err := cellLiteral(s.dialect, c, false)
		if err != nil {
			return err
		}
		_, _ = s.w.WriteString(lit)
	}
	_ = s.w.WriteByte(')')
	s.inBatch++
	if s.inBatch >= s.batch {
		s.inBatch = 0
		_, _ = s.w.WriteString(";\n")
	}
	return nil
}

func (s *sqlRows) end() error {
	if s.inBatch > 0 {
		_, _ = s.w.WriteString(";\n")
	}
	return s.w.Flush()
}

// ---- XLSX

type xlsxRows struct {
	f        *excelize.File
	sw       *excelize.StreamWriter
	out      io.Writer
	sheet    string
	nullText string
	safe     bool
	dateFmt  string
	n        int
	capped   bool
}

func newXLSXRows(out io.Writer, o ExportOptions) (*xlsxRows, error) {
	sheet := o.Sheet
	if sheet == "" {
		sheet = "Sheet1"
	}
	f := excelize.NewFile()
	fixed := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := f.SetDocProps(&excelize.DocProperties{Creator: "DBView", Created: fixed.Format(time.RFC3339), Modified: fixed.Format(time.RFC3339), LastModifiedBy: "DBView"}); err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not start the spreadsheet.", err)
	}
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "The sheet name is not valid.", err).WithDetail("field: sheet").
			WithHint("A sheet name has at most 31 characters and none of : \\ / ? * [ ]")
	}
	sw, err := f.NewStreamWriter(sheet)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not start the spreadsheet.", err)
	}
	return &xlsxRows{f: f, sw: sw, out: out, sheet: sheet, nullText: o.NullText, safe: !o.NoSafePrefix, dateFmt: o.DateFormat}, nil
}

func (x *xlsxRows) put(cells []any) error {
	x.n++
	ref, _ := excelize.CoordinatesToCellName(1, x.n)
	if err := x.sw.SetRow(ref, cells); err != nil {
		return errs.Wrap(errs.InvalidArgument, "A value does not fit a spreadsheet cell.", err).
			WithHint("A cell holds up to 32,767 characters.")
	}
	return nil
}

func (x *xlsxRows) begin(cols []domain.Column) error {
	cells := make([]any, len(cols))
	for i, c := range cols {
		cells[i] = c.Name
	}
	return x.put(cells)
}

func (x *xlsxRows) row(r domain.Row) error {
	if x.n >= maxSheetRows {
		x.capped = true
		return errSheetFull
	}
	cells := make([]any, len(r))
	for i, c := range r {
		cells[i] = x.cell(c)
		if t, ok := cells[i].(string); ok && strings.IndexFunc(t, badXMLRune) >= 0 {
			return errs.Newf(errs.NotSupported, "Column %d of row %d holds a control character that a spreadsheet cannot store.", i+1, x.n).
				WithHint("Export to CSV, JSON or a SQL script instead.")
		}
	}
	return x.put(cells)
}

// badXMLRune is a character XML (so XLSX) cannot carry: control characters other than tab, newline and carriage return.
func badXMLRune(r rune) bool {
	return r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF
}

// errSheetFull stops an XLSX export at the sheet's row limit; the export ends normally with a warning.
var errSheetFull = errs.New(errs.NotSupported, "The spreadsheet is full.")

// cell picks the XLSX value: numbers that survive a spreadsheet unchanged stay numbers, the rest is text.
func (x *xlsxRows) cell(c domain.Cell) any {
	switch c.Kind {
	case domain.CellNull:
		if x.nullText != "" {
			return x.nullText
		}
		return nil
	case domain.CellBool:
		return c.Bool
	case domain.CellInt:
		if c.Int <= 1<<53 && c.Int >= -(1<<53) {
			return c.Int
		}
	case domain.CellFloat:
		if !math.IsNaN(c.Float) && !math.IsInf(c.Float, 0) {
			if back, err := strconv.ParseFloat(strconv.FormatFloat(c.Float, 'g', 15, 64), 64); err == nil && back == c.Float {
				return c.Float
			}
		}
	case domain.CellDecimal:
		if numberLiteral(c.Text) && !strings.ContainsAny(c.Text, "eE") && digitCount(c.Text) <= 15 {
			if f, err := strconv.ParseFloat(c.Text, 64); err == nil {
				return f
			}
		}
	}
	t, _ := cellText(c, x.dateFmt)
	if c.Kind == domain.CellText && x.safe && needsSafePrefix(t) {
		t = "'" + t
	}
	return t
}

func (x *xlsxRows) end() error {
	if err := x.sw.Flush(); err != nil {
		return errs.Wrap(errs.Internal, "Could not finish the spreadsheet.", err)
	}
	defer func() { _ = x.f.Close() }()
	if _, err := x.f.WriteTo(x.out); err != nil {
		return errs.Wrap(errs.Internal, "Could not write the spreadsheet.", err)
	}
	return nil
}

func (x *xlsxRows) abort() { _ = x.f.Close() }

func digitCount(s string) int {
	n := 0
	for i := range len(s) {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}
