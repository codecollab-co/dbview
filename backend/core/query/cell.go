package query

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// cellChunk is how much of a long value one read asks for. A driver keeps at most domain.MaxCellBytes of a
// cell, and a chunk of this many characters (four bytes each at worst) is exactly that.
const cellChunk = domain.MaxCellBytes / 4

// CellRead is what ReadFullCell reports about the value it wrote.
type CellRead struct {
	Kind domain.CellKind
	Size int64 // bytes written
	// Source is "buffer" when the result already held the whole value, or "primary-key" when it was read again.
	Source string
	// Changed is set when the value read again has another length than the one the grid had: the row was edited.
	Changed bool
}

// ReadFullCell writes the complete value of one cell of a result to w: the raw bytes for a bytes cell, the text
// for everything else. A cell the driver cut at domain.MaxCellBytes is read again from its table by primary key
// (so the result must hold the key columns and name its source table); a result that cannot say which row the
// cell came from gets NOT_SUPPORTED, never a guess. Only PostgreSQL, MySQL, MariaDB and SQLite read again.
// Call it on a session that is not running a statement; every statement it builds goes through the Guard.
func ReadFullCell(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, cols []domain.Column, row domain.Row, col int, w io.Writer) (CellRead, error) {
	if col < 0 || col >= len(cols) || col >= len(row) {
		return CellRead{}, errs.New(errs.InvalidArgument, "That column is not in the result.").WithDetail("field: col")
	}
	cell := row[col]
	out := CellRead{Kind: cell.Kind, Source: "buffer"}
	if !cell.Truncated {
		raw, err := cellBytes(cell)
		if err != nil {
			return out, err
		}
		n, err := w.Write(raw)
		out.Size = int64(n)
		return out, err
	}
	out.Source = "primary-key"
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
	default:
		return out, errs.New(errs.NotSupported, "Reading a long value again is not available for this database.").
			WithHint("Use a query that selects the value in parts, or export the table.")
	}
	meta := cols[col]
	if meta.Table == "" || meta.SourceName == "" {
		return out, errs.New(errs.NotSupported, "This column does not come from one known table, so its full value cannot be read again.").
			WithHint("Select the column from a single table, with its primary key.")
	}
	detail, err := sess.Meta().Table(ctx, domain.ObjectRef{Schema: meta.Schema, Name: meta.Table, Kind: domain.KindTable})
	if err != nil {
		return out, err
	}
	if len(detail.PrimaryKey) == 0 {
		return out, errs.New(errs.NotSupported, "The table has no primary key, so the row cannot be found again.").
			WithHint("Query the value with a WHERE of your own, or add a primary key.")
	}
	var where []string
	for _, pk := range detail.PrimaryKey {
		j := -1
		for i, cc := range cols {
			if cc.Table == meta.Table && cc.Schema == meta.Schema && strings.EqualFold(cc.SourceName, pk) {
				j = i
				break
			}
		}
		if j < 0 || j >= len(row) {
			return out, errs.Newf(errs.NotSupported, "The result does not include the primary key column %q, so the row cannot be found again.", pk).
				WithHint("Select the primary key columns together with the long column.")
		}
		lit, ok := keyLiteral(d, row[j])
		if !ok {
			return out, errs.Newf(errs.NotSupported, "The primary key column %q has a value DBView cannot match safely.", pk)
		}
		where = append(where, quoteName(d, pk)+" = "+lit)
	}
	from := quoteName(d, meta.Table)
	if meta.Schema != "" {
		from = quoteName(d, meta.Schema) + "." + from
	}
	colRef := quoteName(d, meta.SourceName)
	if d == domain.DialectPostgres && cell.Kind != domain.CellBytes {
		colRef += "::text"
	}
	fn := "SUBSTRING"
	if d != domain.DialectMySQL && d != domain.DialectMariaDB {
		fn = "substr"
	}
	for pos := 1; ; pos += cellChunk {
		sql := fmt.Sprintf("SELECT %s(%s, %d, %d) FROM %s WHERE %s", fn, colRef, pos, cellChunk, from, strings.Join(where, " AND "))
		_, rows, err := helperRows(ctx, sess, c, d, sql)
		if err != nil {
			return out, err
		}
		if len(rows) != 1 || rows[0][0].Kind == domain.CellNull {
			if pos == 1 {
				return out, errs.New(errs.NotFound, "The row no longer exists.").WithHint("Run the query again.")
			}
			out.Changed = true
			break
		}
		piece := rows[0][0]
		raw, err := cellBytes(piece)
		if err != nil {
			return out, err
		}
		n, err := w.Write(raw)
		out.Size += int64(n)
		if err != nil {
			return out, err
		}
		units := utf8.RuneCountInString(piece.Text)
		if cell.Kind == domain.CellBytes {
			units = len(raw)
		}
		if units < cellChunk {
			break
		}
	}
	out.Changed = out.Changed || out.Size != cell.Size
	return out, nil
}

// cellBytes is the value of a text or bytes cell as raw bytes.
func cellBytes(c domain.Cell) ([]byte, error) {
	if c.Kind != domain.CellBytes {
		return []byte(c.String()), nil
	}
	h, ok := strings.CutPrefix(c.Text, `\x`)
	if !ok {
		return nil, errs.New(errs.Internal, "A bytes value is not in hex form.")
	}
	raw, err := hex.DecodeString(h)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "A bytes value is not in hex form.", err)
	}
	return raw, nil
}

var plainNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// keyLiteral writes a primary key value as a SQL literal, or reports false for a value it cannot match exactly
// (floats, NULL, a value that was cut, kinds without a plain literal).
func keyLiteral(d domain.Dialect, c domain.Cell) (string, bool) {
	if c.Truncated {
		return "", false
	}
	str := func(s string) string {
		if isMySQLFamily(d) {
			s = strings.ReplaceAll(s, `\`, `\\`)
		}
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	switch c.Kind {
	case domain.CellInt:
		return strconv.FormatInt(c.Int, 10), true
	case domain.CellDecimal:
		if plainNumber.MatchString(c.Text) {
			return c.Text, true
		}
	case domain.CellBool:
		if d == domain.DialectPostgres {
			return strconv.FormatBool(c.Bool), true
		}
		if c.Bool {
			return "1", true
		}
		return "0", true
	case domain.CellText, domain.CellTime, domain.CellOther:
		if strings.ContainsRune(c.Text, 0) {
			return "", false
		}
		return str(c.Text), true
	case domain.CellBytes:
		h, ok := strings.CutPrefix(c.Text, `\x`)
		if !ok {
			return "", false
		}
		if d == domain.DialectPostgres {
			return "'\\x" + h + "'::bytea", true
		}
		return "X'" + h + "'", true
	case domain.CellFloat:
		if f := c.Float; f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return strconv.FormatFloat(f, 'f', -1, 64), true
		}
	}
	return "", false
}

// quoteName quotes an identifier the way the dialect expects.
func quoteName(d domain.Dialect, s string) string {
	if isMySQLFamily(d) {
		return "`" + strings.ReplaceAll(s, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
