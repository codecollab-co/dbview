package transfer

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/codecollab-co/dbview/core/errs"
)

// recordReader yields the records of a file, io.EOF at the end.
type recordReader interface {
	next() ([]Field, error)
	// pos is how far into the file the reader is, in file bytes (0 when unknown).
	pos() int64
	close()
}

// fileInfo is what is known about a file after looking at its start.
type fileInfo struct {
	Format    Format   `json:"format"`
	Size      int64    `json:"size"`
	Encoding  string   `json:"encoding,omitempty"`
	Delimiter string   `json:"delimiter,omitempty"`
	Quote     string   `json:"quote,omitempty"`
	HasHeader bool     `json:"hasHeader"`
	Sheets    []string `json:"sheets,omitempty"`
	Sheet     string   `json:"sheet,omitempty"`
	TotalRows *int64   `json:"-"` // data rows, when the format says so cheaply
}

// openedFile is a file ready to be read from its first data row.
type openedFile struct {
	info    fileInfo
	columns []string // names: the header, JSON keys, or column_N
	rr      recordReader
}

func (o *openedFile) close() { o.rr.close() }

const sniffRecords = 50

// bufferedReader serves records read ahead for detection, then the rest.
type bufferedReader struct {
	ahead [][]Field
	inner recordReader
}

func (b *bufferedReader) next() ([]Field, error) {
	if len(b.ahead) > 0 {
		r := b.ahead[0]
		b.ahead = b.ahead[1:]
		return r, nil
	}
	return b.inner.next()
}
func (b *bufferedReader) pos() int64 { return b.inner.pos() }
func (b *bufferedReader) close()     { b.inner.close() }

// stripReader removes the apostrophe the export's formula guard adds.
type stripReader struct{ recordReader }

func (s stripReader) next() ([]Field, error) {
	rec, err := s.recordReader.next()
	for i, f := range rec {
		if len(f.Text) >= 2 && f.Text[0] == '\'' && strings.IndexByte("=+-@\t\r", f.Text[1]) >= 0 {
			rec[i].Text = f.Text[1:]
		}
	}
	return rec, err
}

// openFile opens path in a format and reads ahead to find the header. For a SQL script use the run-file path instead.
func openFile(path string, format Format, ro ReadOptions) (*openedFile, error) {
	switch format {
	case FormatCSV, FormatTSV:
		return openDelimited(path, format, ro)
	case FormatJSON, FormatJSONL:
		return openJSON(path, format, ro)
	case FormatXLSX:
		return openXLSX(path, ro)
	}
	return nil, errs.Newf(errs.InvalidArgument, "Import cannot read %q files.", format).WithDetail("field: format").
		WithHint("Formats: csv, tsv, json, jsonl, xlsx, sql.")
}

func convOptsOf(ro ReadOptions) convOpts {
	return convOpts{DateFormat: ro.DateFormat, DecimalSep: ro.DecimalSeparator, ThousandSep: ro.ThousandSeparator}
}

// ---- delimited text

func openDelimited(path string, format Format, ro ReadOptions) (*openedFile, error) {
	defDelim := ','
	if format == FormatTSV {
		defDelim = '\t'
	}
	delim, err := single("delimiter", ro.Delimiter, 0, false)
	if err != nil {
		return nil, err
	}
	quote, err := single("quote", ro.Quote, '"', true)
	if err != nil {
		return nil, err
	}
	src, err := openSource(path, ro.Encoding)
	if err != nil {
		return nil, err
	}
	if delim == 0 { // sniff from the start of the text, then read the file again from the top
		head := make([]byte, 64<<10)
		n, _ := io.ReadFull(src.text, head)
		delim = sniffDelimiter(string(bytes.ToValidUTF8(head[:n], nil)), defDelim, quote)
		src.close()
		if src, err = openSource(path, ro.Encoding); err != nil {
			return nil, err
		}
	}
	if delim == quote && quote != 0 {
		src.close()
		return nil, errs.New(errs.InvalidArgument, "The delimiter and the quote must differ.")
	}
	rr := &delimReader{csv: newCSVReader(src.text, delim, quote, ro.NullText), src: src}
	var ahead [][]Field
	for len(ahead) < sniffRecords {
		rec, err := rr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			src.close()
			return nil, err
		}
		ahead = append(ahead, rec)
	}
	if len(ahead) == 0 {
		src.close()
		return nil, errs.New(errs.InvalidArgument, "The file has no rows.")
	}
	co := convOptsOf(ro)
	var hasHeader bool
	switch ro.Header {
	case "yes", "true":
		hasHeader = true
	case "no", "false":
	case "", "auto":
		hasHeader = looksLikeHeader(ahead[0], ahead[1:], co)
	default:
		src.close()
		return nil, errs.New(errs.InvalidArgument, "The header option must be auto, yes or no.").WithDetail("field: header")
	}
	width := 0
	for _, r := range ahead {
		width = max(width, len(r))
	}
	cols := make([]string, width)
	if hasHeader {
		for i, f := range ahead[0] {
			cols[i] = f.Text
		}
		ahead = ahead[1:]
	}
	for i := range cols {
		if strings.TrimSpace(cols[i]) == "" {
			cols[i] = "column_" + strconv.Itoa(i+1)
		}
	}
	var reader recordReader = &bufferedReader{ahead: ahead, inner: rr}
	if ro.StripSafePrefix {
		reader = stripReader{reader}
	}
	return &openedFile{
		info:    fileInfo{Format: format, Size: src.size, Encoding: src.encoding, Delimiter: string(delim), Quote: quoteName(quote), HasHeader: hasHeader},
		columns: cols, rr: reader,
	}, nil
}

func quoteName(q rune) string {
	if q == 0 {
		return "none"
	}
	return string(q)
}

type delimReader struct {
	csv *csvReader
	src *source
}

func (d *delimReader) next() ([]Field, error) { return d.csv.next() }
func (d *delimReader) pos() int64             { return d.src.counter.n }
func (d *delimReader) close()                 { d.src.close() }

// sniffDelimiter picks the delimiter that splits the first lines into the same number of fields.
func sniffDelimiter(text string, def, quote rune) rune {
	lines := strings.Split(text, "\n")
	if len(lines) > 1 {
		lines = lines[:len(lines)-1] // the last line may be cut off
	}
	if len(lines) > 30 {
		lines = lines[:30]
	}
	best, bestScore := def, 0
	for _, cand := range []rune{def, ',', '\t', ';', '|'} {
		counts := map[int]int{}
		for _, l := range lines {
			l = strings.TrimRight(l, "\r")
			if l == "" {
				continue
			}
			n, inQ := 0, false
			for _, r := range l {
				switch {
				case quote != 0 && r == quote:
					inQ = !inQ
				case r == cand && !inQ:
					n++
				}
			}
			counts[n]++
		}
		for n, lines := range counts {
			if n > 0 && lines > bestScore {
				best, bestScore = cand, lines
			}
		}
	}
	return best
}

// ---- JSON and JSON Lines

type jsonReader struct {
	dec    *json.Decoder
	src    *source
	lines  bool
	cols   map[string]int
	width  int
	opened bool
	extra  int // values under keys that were not among the first rows' keys
}

func (j *jsonReader) pos() int64 { return j.src.counter.n }
func (j *jsonReader) close()     { j.src.close() }

func (j *jsonReader) next() ([]Field, error) {
	if !j.lines && !j.opened {
		j.opened = true
		tok, err := j.dec.Token()
		if err != nil {
			return nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return nil, errs.New(errs.InvalidArgument, "A JSON import file must be an array of objects.").
				WithHint("For one object per line use the jsonl format.")
		}
	}
	if !j.lines && !j.dec.More() {
		return nil, io.EOF
	}
	keys, vals, err := decodeObject(j.dec)
	if err != nil {
		return nil, err
	}
	if keys == nil && vals == nil {
		return nil, io.EOF
	}
	rec := make([]Field, j.width)
	for i := range rec {
		rec[i].Null = true
	}
	for i, k := range keys {
		if idx, ok := j.cols[k]; ok {
			rec[idx] = vals[i]
		} else {
			j.extra++
		}
	}
	return rec, nil
}

// decodeObject reads one JSON object, keeping the key order. At the end of the stream it returns nil, nil, nil.
func decodeObject(dec *json.Decoder) (keys []string, vals []Field, err error) {
	tok, err := dec.Token()
	if err == io.EOF {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, errs.New(errs.InvalidArgument, "Every JSON row must be an object.")
	}
	keys, vals = []string{}, []Field{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
		}
		key, _ := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
		}
		keys, vals = append(keys, key), append(vals, jsonField(raw))
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
	}
	return keys, vals, nil
}

// jsonField converts one JSON value to a field: strings and numbers as their text, nested values as compact JSON.
func jsonField(raw json.RawMessage) Field {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0 || string(raw) == "null":
		return Field{Null: true}
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return Field{Text: s}
		}
	case raw[0] == '{' || raw[0] == '[':
		var b bytes.Buffer
		if err := json.Compact(&b, raw); err == nil {
			return Field{Text: b.String()}
		}
	}
	return Field{Text: string(raw)}
}

func openJSON(path string, format Format, ro ReadOptions) (*openedFile, error) {
	lines := format == FormatJSONL
	// First pass: the column names are the keys of the first rows, in order of appearance.
	src, err := openSource(path, ro.Encoding)
	if err != nil {
		return nil, err
	}
	scan := &jsonReader{dec: json.NewDecoder(src.text), src: src, lines: lines, cols: map[string]int{}}
	scan.dec.UseNumber()
	var cols []string
	idx := map[string]int{}
	for n := 0; n < 1000; n++ {
		if !lines && !scan.opened {
			scan.opened = true
			tok, err := scan.dec.Token()
			if err != nil {
				src.close()
				return nil, errs.Wrap(errs.InvalidArgument, "The file is not valid JSON.", err)
			}
			if d, ok := tok.(json.Delim); !ok || d != '[' {
				src.close()
				return nil, errs.New(errs.InvalidArgument, "A JSON import file must be an array of objects.").WithHint("For one object per line use the jsonl format.")
			}
		}
		if !lines && !scan.dec.More() {
			break
		}
		keys, _, err := decodeObject(scan.dec)
		if err != nil {
			src.close()
			return nil, err
		}
		if keys == nil {
			break
		}
		for _, k := range keys {
			if _, ok := idx[k]; !ok {
				idx[k] = len(cols)
				cols = append(cols, k)
			}
		}
	}
	src.close()
	if len(cols) == 0 {
		return nil, errs.New(errs.InvalidArgument, "The file has no rows.")
	}
	src, err = openSource(path, ro.Encoding)
	if err != nil {
		return nil, err
	}
	jr := &jsonReader{dec: json.NewDecoder(src.text), src: src, lines: lines, cols: idx, width: len(cols)}
	jr.dec.UseNumber()
	var reader recordReader = jr
	if ro.StripSafePrefix {
		reader = stripReader{reader}
	}
	return &openedFile{info: fileInfo{Format: format, Size: src.size, Encoding: src.encoding, HasHeader: true}, columns: cols, rr: reader}, nil
}

// ---- XLSX

type xlsxReader struct {
	f     *excelize.File
	rows  *excelize.Rows
	width int
	null  string
	size  int64
}

func (x *xlsxReader) pos() int64 { return 0 }
func (x *xlsxReader) close() {
	_ = x.rows.Close()
	_ = x.f.Close()
}

func (x *xlsxReader) next() ([]Field, error) {
	if !x.rows.Next() {
		if err := x.rows.Error(); err != nil {
			return nil, errs.Wrap(errs.InvalidArgument, "The spreadsheet could not be read.", err)
		}
		return nil, io.EOF
	}
	cells, err := x.rows.Columns()
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "The spreadsheet could not be read.", err)
	}
	n := max(x.width, len(cells))
	rec := make([]Field, n)
	for i := range rec {
		t := ""
		if i < len(cells) {
			t = cells[i]
		}
		rec[i] = Field{Text: t, Null: t == x.null}
	}
	return rec, nil
}

func openXLSX(path string, ro ReadOptions) (*openedFile, error) {
	st, err := statFile(path)
	if err != nil {
		return nil, err
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "The file is not a readable XLSX spreadsheet.", err)
	}
	sheets := f.GetSheetList()
	sheet := ro.Sheet
	if sheet == "" && len(sheets) > 0 {
		sheet = sheets[0]
	}
	found := false
	for _, s := range sheets {
		found = found || s == sheet
	}
	if !found {
		_ = f.Close()
		return nil, errs.Newf(errs.NotFound, "The spreadsheet has no sheet %q.", sheet).WithDetail("field: sheet").
			WithHint("Sheets: " + strings.Join(sheets, ", "))
	}
	rows, err := f.Rows(sheet)
	if err != nil {
		_ = f.Close()
		return nil, errs.Wrap(errs.InvalidArgument, "The sheet could not be read.", err)
	}
	xr := &xlsxReader{f: f, rows: rows, null: ro.NullText, size: st}
	var ahead [][]Field
	for len(ahead) < sniffRecords {
		rec, err := xr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			xr.close()
			return nil, err
		}
		ahead = append(ahead, rec)
	}
	if len(ahead) == 0 {
		xr.close()
		return nil, errs.New(errs.InvalidArgument, "The sheet has no rows.")
	}
	hasHeader := false
	switch ro.Header {
	case "yes", "true":
		hasHeader = true
	case "no", "false":
	default:
		hasHeader = looksLikeHeader(ahead[0], ahead[1:], convOptsOf(ro))
	}
	width := 0
	for _, r := range ahead {
		width = max(width, len(r))
	}
	cols := make([]string, width)
	if hasHeader {
		for i, f := range ahead[0] {
			cols[i] = f.Text
		}
		ahead = ahead[1:]
	}
	for i := range cols {
		if strings.TrimSpace(cols[i]) == "" {
			cols[i] = "column_" + strconv.Itoa(i+1)
		}
	}
	xr.width = width
	for i := range ahead { // pad what was read before the width was known
		for len(ahead[i]) < width {
			ahead[i] = append(ahead[i], Field{Null: true})
		}
	}
	var total *int64
	if dim, err := f.GetSheetDimension(sheet); err == nil {
		if _, last, ok := strings.Cut(dim, ":"); ok {
			if _, row, err := excelize.CellNameToCoordinates(last); err == nil {
				n := int64(row)
				if hasHeader {
					n--
				}
				total = &n
			}
		}
	}
	var reader recordReader = &bufferedReader{ahead: ahead, inner: xr}
	if ro.StripSafePrefix {
		reader = stripReader{reader}
	}
	return &openedFile{info: fileInfo{Format: FormatXLSX, Size: st, Sheets: sheets, Sheet: sheet, HasHeader: hasHeader, TotalRows: total}, columns: cols, rr: reader}, nil
}

func statFile(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, fileErr("open", path, err)
	}
	return st.Size(), nil
}
