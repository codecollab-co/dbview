package dataedit

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Format is a way to copy rows.
type Format string

// The copy formats.
const (
	FormatInsert   Format = "insert"
	FormatUpdate   Format = "update"
	FormatDelete   Format = "delete"
	FormatIn       Format = "in"
	FormatCSV      Format = "csv"
	FormatTSV      Format = "tsv"
	FormatJSON     Format = "json"
	FormatMarkdown Format = "markdown"
	FormatValues   Format = "values"
)

// Formats lists every format.
var Formats = []Format{FormatInsert, FormatUpdate, FormatDelete, FormatIn, FormatCSV, FormatTSV, FormatJSON, FormatMarkdown, FormatValues}

// CopyRequest asks for rows written in one format.
type CopyRequest struct {
	Format  Format
	Dialect domain.Dialect
	// Table names the table in INSERT, UPDATE and DELETE (optional elsewhere).
	Table   domain.ObjectRef
	Columns []string
	Rows    []domain.Row
	// KeyColumns find the row in UPDATE and DELETE, and are the column of an IN list (the first one).
	KeyColumns []string
	// NoHeader leaves the column names out of CSV, TSV and Markdown.
	NoHeader bool
}

// CopyAs writes the rows in the requested format. SQL formats use the dialect's quoting and write NULL, the empty
// string, bytes and exact numbers so the statement stores what the grid shows. A truncated cell is refused: the
// copy would hold a shortened value.
func CopyAs(req CopyRequest) (string, error) {
	if len(req.Columns) == 0 {
		return "", errs.New(errs.InvalidArgument, "There are no columns to copy.").WithDetail("field: columns")
	}
	for i, row := range req.Rows {
		if len(row) != len(req.Columns) {
			return "", errs.Newf(errs.InvalidArgument, "Row %d has %d values for %d columns.", i+1, len(row), len(req.Columns)).WithDetail("field: rows")
		}
		for _, c := range row {
			if c.Truncated {
				return "", errs.New(errs.InvalidArgument, "A value is cut short in the grid, so a copy would hold less than the database does.").
					WithHint("Open the full value first, or copy fewer columns.")
			}
		}
	}
	d := req.Dialect
	if !d.Valid() {
		return "", errs.New(errs.InvalidArgument, "The SQL dialect is not known.").WithDetail("field: dialect")
	}
	switch req.Format {
	case FormatInsert, FormatUpdate, FormatDelete:
		if req.Table.Name == "" {
			return "", errs.New(errs.InvalidArgument, "A table name is needed for this format.").WithDetail("field: table")
		}
	}
	switch req.Format {
	case FormatInsert:
		return eachRow(req, func(row domain.Row) string {
			return "INSERT INTO " + QuoteTable(d, req.Table) + " (" + joinIdents(d, req.Columns) + ") VALUES (" + joinLiterals(d, row) + ");"
		}), nil
	case FormatUpdate, FormatDelete:
		key, err := keyIndexes(req)
		if err != nil {
			return "", err
		}
		return eachRow(req, func(row domain.Row) string {
			where := whereOf(d, req.Columns, row, key)
			if req.Format == FormatDelete {
				return "DELETE FROM " + QuoteTable(d, req.Table) + " WHERE " + where + ";"
			}
			var sets []string
			for i, name := range req.Columns {
				if !slices.Contains(key, i) {
					sets = append(sets, QuoteIdent(d, name)+" = "+Literal(d, row[i]))
				}
			}
			if len(sets) == 0 {
				return ""
			}
			return "UPDATE " + QuoteTable(d, req.Table) + " SET " + strings.Join(sets, ", ") + " WHERE " + where + ";"
		}), nil
	case FormatIn:
		col := 0
		if len(req.KeyColumns) > 0 {
			col = slices.Index(req.Columns, req.KeyColumns[0])
			if col < 0 {
				return "", errs.Newf(errs.InvalidArgument, "%q is not one of the columns.", req.KeyColumns[0]).WithDetail("field: keyColumns")
			}
		}
		seen := map[string]bool{}
		var items []string
		for _, row := range req.Rows {
			if row[col].Kind == domain.CellNull {
				continue // NULL never matches IN
			}
			if l := Literal(d, row[col]); !seen[l] {
				seen[l] = true
				items = append(items, l)
			}
		}
		if len(items) == 0 {
			return "", errs.New(errs.InvalidArgument, "There are no values to put in the list.")
		}
		return QuoteIdent(d, req.Columns[col]) + " IN (" + strings.Join(items, ", ") + ")", nil
	case FormatValues:
		if len(req.Rows) == 0 {
			return "", errs.New(errs.InvalidArgument, "There are no rows to copy.")
		}
		prefix := ""
		if d == domain.DialectMySQL {
			prefix = "ROW" // MySQL's standalone VALUES statement writes ROW(...)
		}
		lines := make([]string, len(req.Rows))
		for i, row := range req.Rows {
			lines[i] = "  " + prefix + "(" + joinLiterals(d, row) + ")"
		}
		return "VALUES\n" + strings.Join(lines, ",\n"), nil
	case FormatCSV:
		return csvOf(req, ','), nil
	case FormatTSV:
		return tsvOf(req), nil
	case FormatJSON:
		return jsonOf(req)
	case FormatMarkdown:
		return markdownOf(req), nil
	}
	return "", errs.Newf(errs.InvalidArgument, "The format must be one of insert, update, delete, in, csv, tsv, json, markdown or values, not %q.", string(req.Format)).
		WithDetail("field: format")
}

func eachRow(req CopyRequest, f func(domain.Row) string) string {
	lines := make([]string, 0, len(req.Rows))
	for _, row := range req.Rows {
		if l := f(row); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

func joinIdents(d domain.Dialect, names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = QuoteIdent(d, n)
	}
	return strings.Join(q, ", ")
}

func joinLiterals(d domain.Dialect, row domain.Row) string {
	q := make([]string, len(row))
	for i, c := range row {
		q[i] = Literal(d, c)
	}
	return strings.Join(q, ", ")
}

func keyIndexes(req CopyRequest) ([]int, error) {
	if len(req.KeyColumns) == 0 {
		return nil, errs.New(errs.NoPrimaryKey, "UPDATE and DELETE need the columns that identify a row.").
			WithHint("Pick the key columns first.").WithDetail("field: keyColumns")
	}
	var idx []int
	for _, k := range req.KeyColumns {
		i := slices.Index(req.Columns, k)
		if i < 0 {
			return nil, errs.Newf(errs.InvalidArgument, "Key column %q is not among the copied columns.", k).WithDetail("field: keyColumns")
		}
		idx = append(idx, i)
	}
	return idx, nil
}

func whereOf(d domain.Dialect, cols []string, row domain.Row, key []int) string {
	parts := make([]string, len(key))
	for n, i := range key {
		if row[i].Kind == domain.CellNull {
			parts[n] = QuoteIdent(d, cols[i]) + " IS NULL"
		} else {
			parts[n] = QuoteIdent(d, cols[i]) + " = " + Literal(d, row[i])
		}
	}
	return strings.Join(parts, " AND ")
}

// csvOf writes RFC 4180 CSV. NULL is an empty field and the empty string is "", so the two stay apart.
func csvOf(req CopyRequest, comma rune) string {
	field := func(s string) string {
		if strings.ContainsAny(s, "\"\r\n") || strings.ContainsRune(s, comma) || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
			return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		}
		return s
	}
	var lines []string
	if !req.NoHeader {
		h := make([]string, len(req.Columns))
		for i, c := range req.Columns {
			h[i] = field(c)
		}
		lines = append(lines, strings.Join(h, string(comma)))
	}
	for _, row := range req.Rows {
		f := make([]string, len(row))
		for i, c := range row {
			switch {
			case c.Kind == domain.CellNull:
			case c.String() == "":
				f[i] = `""`
			default:
				f[i] = field(c.String())
			}
		}
		lines = append(lines, strings.Join(f, string(comma)))
	}
	return strings.Join(lines, "\n")
}

// tsvOf writes tab-separated text the way COPY does: NULL is \N and tab, newline and backslash are escaped.
func tsvOf(req CopyRequest) string {
	esc := strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	var lines []string
	if !req.NoHeader {
		h := make([]string, len(req.Columns))
		for i, c := range req.Columns {
			h[i] = esc.Replace(c)
		}
		lines = append(lines, strings.Join(h, "\t"))
	}
	for _, row := range req.Rows {
		f := make([]string, len(row))
		for i, c := range row {
			if c.Kind == domain.CellNull {
				f[i] = `\N`
			} else {
				f[i] = esc.Replace(c.String())
			}
		}
		lines = append(lines, strings.Join(f, "\t"))
	}
	return strings.Join(lines, "\n")
}

// jsonOf writes an array of objects in column order. Integers beyond 2^53 and NaN are strings, as in the grid.
func jsonOf(req CopyRequest) (string, error) {
	var b bytes.Buffer
	b.WriteString("[")
	for r, row := range req.Rows {
		if r > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n  {")
		for i, c := range row {
			if i > 0 {
				b.WriteString(", ")
			}
			k, _ := json.Marshal(req.Columns[i])
			v, err := c.MarshalJSON()
			if err != nil {
				return "", errs.Wrap(errs.Internal, "A value could not be written as JSON.", err)
			}
			if c.Kind == domain.CellJSON && json.Valid([]byte(c.Text)) {
				v = []byte(c.Text) // keep a JSON column as JSON, not as a string of JSON
			}
			b.Write(k)
			b.WriteString(": ")
			b.Write(v)
		}
		b.WriteString("}")
	}
	if len(req.Rows) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String(), nil
}

func markdownOf(req CopyRequest) string {
	esc := strings.NewReplacer("|", `\|`, "\r\n", "<br>", "\n", "<br>", "\r", "<br>")
	cells := func(vals []string) string { return "| " + strings.Join(vals, " | ") + " |" }
	head := make([]string, len(req.Columns))
	sep := make([]string, len(req.Columns))
	for i, c := range req.Columns {
		head[i], sep[i] = esc.Replace(c), "---"
	}
	lines := []string{cells(head), cells(sep)}
	for _, row := range req.Rows {
		f := make([]string, len(row))
		for i, c := range row {
			f[i] = esc.Replace(c.String())
		}
		lines = append(lines, cells(f))
	}
	if req.NoHeader {
		lines = lines[2:]
	}
	return strings.Join(lines, "\n")
}
