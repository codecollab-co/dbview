package domain

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"unicode/utf8"
)

// CellKind says how a cell value should be shown and compared.
type CellKind uint8

// Cell kinds. CellOther is anything without a better kind (arrays, ranges, enums...); its Text is the server's own text form.
const (
	CellNull CellKind = iota
	CellBool
	CellInt
	CellFloat
	CellDecimal
	CellText
	CellBytes
	CellTime
	CellJSON
	CellOther
)

var cellKindNames = [...]string{"null", "bool", "int", "float", "decimal", "text", "bytes", "time", "json", "other"}

// String returns the name used in JSON and the UI.
func (k CellKind) String() string {
	if int(k) < len(cellKindNames) {
		return cellKindNames[k]
	}
	return "other"
}

// MarshalText makes kinds appear as names in JSON.
func (k CellKind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// MaxCellBytes is the longest text or bytes value kept in a cell. Longer values
// are cut and marked Truncated; Size keeps the real length.
const MaxCellBytes = 64 * 1024

// maxSafeInt is 2^53, the largest integer a JSON number carries exactly in JavaScript.
const maxSafeInt = 1 << 53

// Cell is one value of a result row.
//
// Text holds the canonical text for every kind except null, bool, int and float.
// Decimals and times stay text, so they never lose precision. Bytes are text in
// the database's hex form (for example \x00ff).
type Cell struct {
	Kind      CellKind
	Text      string
	Int       int64
	Float     float64
	Bool      bool
	Truncated bool
	Size      int64 // full length in bytes when Truncated, or the length of bytes values
}

// Null returns a null cell.
func Null() Cell { return Cell{Kind: CellNull} }

// Bool returns a boolean cell.
func Bool(b bool) Cell { return Cell{Kind: CellBool, Bool: b} }

// Int returns an integer cell.
func Int(n int64) Cell { return Cell{Kind: CellInt, Int: n} }

// Float returns a floating-point cell.
func Float(f float64) Cell { return Cell{Kind: CellFloat, Float: f} }

// Text returns a text cell.
func Text(s string) Cell { return Cell{Kind: CellText, Text: s} }

// Decimal returns an exact-number cell; the text keeps every digit and the scale.
func Decimal(s string) Cell { return Cell{Kind: CellDecimal, Text: s} }

// TextCell builds a text-carrying cell from raw bytes, cutting it at limit bytes
// on a character boundary. Size keeps the full length.
func TextCell(kind CellKind, raw []byte, limit int) Cell {
	cell := Cell{Kind: kind, Size: int64(len(raw))}
	if len(raw) <= limit {
		cell.Text = string(raw)
		return cell
	}
	end := limit
	for end > 0 && !utf8.RuneStart(raw[end]) {
		end--
	}
	cell.Text, cell.Truncated = string(raw[:end]), true
	return cell
}

// BytesCell builds a bytes cell in the \x hex form, keeping at most limit bytes.
// Size keeps the full length.
func BytesCell(raw []byte, limit int) Cell {
	shown := raw
	if len(shown) > limit {
		shown = shown[:limit]
	}
	return Cell{Kind: CellBytes, Text: `\x` + hex.EncodeToString(shown), Size: int64(len(raw)), Truncated: len(raw) > len(shown)}
}

// String returns the cell as people read it: NULL for null, the text form otherwise.
func (c Cell) String() string {
	switch c.Kind {
	case CellNull:
		return "NULL"
	case CellBool:
		return strconv.FormatBool(c.Bool)
	case CellInt:
		return strconv.FormatInt(c.Int, 10)
	case CellFloat:
		return strconv.FormatFloat(c.Float, 'g', -1, 64)
	default:
		return c.Text
	}
}

// MarshalJSON writes the plain value: null, a boolean, a number or a string.
// Integers beyond 2^53 and non-finite floats are written as strings, because
// JavaScript would round the first and cannot represent the second.
func (c Cell) MarshalJSON() ([]byte, error) {
	switch c.Kind {
	case CellNull:
		return []byte("null"), nil
	case CellBool:
		return json.Marshal(c.Bool)
	case CellInt:
		if c.Int > maxSafeInt || c.Int < -maxSafeInt {
			return json.Marshal(strconv.FormatInt(c.Int, 10))
		}
		return json.Marshal(c.Int)
	case CellFloat:
		if math.IsNaN(c.Float) || math.IsInf(c.Float, 0) {
			return json.Marshal(c.String())
		}
		return json.Marshal(c.Float)
	default:
		return json.Marshal(c.Text)
	}
}

// Row is one result row.
type Row []Cell

// Column describes one result column.
type Column struct {
	Position int      `json:"position"`
	Name     string   `json:"name"`
	TypeName string   `json:"typeName"`
	Kind     CellKind `json:"kind"`
	// Schema, Table and SourceName say where the column comes from when the server (or a plain
	// single-table SELECT) makes that certain: editing needs them. SourceName differs from Name
	// when the column was renamed with AS. All three are empty for expressions and joins.
	Schema     string `json:"schema,omitempty"`
	Table      string `json:"table,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
}
