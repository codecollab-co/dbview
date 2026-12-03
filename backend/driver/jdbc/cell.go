package jdbc

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"

	"github.com/codecollab-co/dbview/core/domain"
)

// The cell kinds the sidecar sends; they match K_* in Handlers.java.
const (
	kInt = iota + 1
	kFloat
	kDecimal
	kBool
	kText
	kBytes
	kTime
	kJSON
	kOther
)

type colInfo struct {
	Name     string `json:"name"`
	TypeName string `json:"typeName"`
	Kind     int    `json:"kind"`
}

func domainKind(k int) domain.CellKind {
	switch k {
	case kInt:
		return domain.CellInt
	case kFloat:
		return domain.CellFloat
	case kDecimal:
		return domain.CellDecimal
	case kBool:
		return domain.CellBool
	case kText:
		return domain.CellText
	case kBytes:
		return domain.CellBytes
	case kTime:
		return domain.CellTime
	case kJSON:
		return domain.CellJSON
	}
	return domain.CellOther
}

func (c *cursor) setColumns(cols []colInfo) {
	c.cols = make([]domain.Column, len(cols))
	c.kinds = make([]int, len(cols))
	for i, ci := range cols {
		c.cols[i] = domain.Column{Position: i + 1, Name: ci.Name, TypeName: ci.TypeName, Kind: domainKind(ci.Kind)}
		c.kinds[i] = ci.Kind
	}
}

func (c *cursor) decode(rows [][]json.RawMessage) []domain.Row {
	out := make([]domain.Row, len(rows))
	for i, r := range rows {
		row := make(domain.Row, len(r))
		for j, raw := range r {
			kind := kOther
			if j < len(c.kinds) {
				kind = c.kinds[j]
			}
			row[j] = cellOf(kind, raw)
		}
		out[i] = row
	}
	return out
}

// cellOf converts one JSON value. A whole number in a decimal column is an integer cell: the sidecar
// sends it that way when it fits (Oracle has no integer type).
func cellOf(kind int, raw json.RawMessage) domain.Cell {
	if len(raw) == 0 || raw[0] == 'n' {
		return domain.Null()
	}
	switch raw[0] {
	case 't':
		return domain.Bool(true)
	case 'f':
		return domain.Bool(false)
	case '"':
		return stringCell(kind, unquote(raw))
	case '{':
		var o struct {
			V string `json:"v"`
			N int64  `json:"n"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return domain.Cell{Kind: domain.CellOther, Text: string(raw)}
		}
		if kind == kBytes {
			dec, _ := base64.StdEncoding.DecodeString(o.V)
			cell := domain.BytesCell(dec, domain.MaxCellBytes)
			cell.Size, cell.Truncated = o.N, true
			return cell
		}
		cell := stringCell(kind, o.V)
		cell.Size, cell.Truncated = o.N, true
		return cell
	}
	if kind == kFloat {
		if f, err := strconv.ParseFloat(string(raw), 64); err == nil {
			return domain.Float(f)
		}
	}
	if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return domain.Int(n)
	}
	return domain.Decimal(string(raw))
}

func unquote(raw json.RawMessage) string {
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1 : len(raw)-1])
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func stringCell(kind int, s string) domain.Cell {
	switch kind {
	case kDecimal:
		return domain.Decimal(s)
	case kFloat: // NaN and the infinities come as strings
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return domain.Float(f)
		}
	case kTime:
		return domain.Cell{Kind: domain.CellTime, Text: s}
	case kJSON:
		return domain.TextCell(domain.CellJSON, []byte(s), domain.MaxCellBytes)
	case kBytes:
		dec, _ := base64.StdEncoding.DecodeString(s)
		return domain.BytesCell(dec, domain.MaxCellBytes)
	case kOther:
		return domain.TextCell(domain.CellOther, []byte(s), domain.MaxCellBytes)
	}
	return domain.TextCell(domain.CellText, []byte(s), domain.MaxCellBytes)
}
