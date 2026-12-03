package dataedit

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

type class uint8

const (
	clsText class = iota
	clsInt
	clsFloat
	clsDecimal
	clsBool
	clsJSON
	clsBytes
	clsTime
	clsArray
)

// classOf maps a column's declared type to how values for it are read. Anything unknown is text, which the server
// parses (uuid, enum, inet, ranges...).
func classOf(d domain.Dialect, typeName string) class {
	t := strings.ToLower(strings.TrimSpace(typeName))
	switch {
	case d == domain.DialectPostgres && strings.HasSuffix(t, "[]"):
		return clsArray
	case t == "boolean" || t == "bool":
		return clsBool
	case strings.Contains(t, "json"):
		return clsJSON
	case strings.Contains(t, "interval"):
		return clsText
	case strings.HasPrefix(t, "timestamp") || strings.HasPrefix(t, "datetime") || strings.HasPrefix(t, "date") || strings.HasPrefix(t, "time"):
		return clsTime
	case t == "bytea" || strings.Contains(t, "blob") || strings.Contains(t, "binary") || strings.HasPrefix(t, "bit"):
		return clsBytes
	case strings.HasPrefix(t, "enum") || strings.HasPrefix(t, "set("):
		return clsText
	case isIntType(d, t):
		return clsInt
	case strings.HasPrefix(t, "double") || strings.HasPrefix(t, "float") || t == "real" || strings.Contains(t, "float8") || t == "float4":
		return clsFloat
	case strings.HasPrefix(t, "numeric") || strings.HasPrefix(t, "decimal") || t == "money" || (d == domain.DialectSQLite && (t == "number")):
		return clsDecimal
	}
	if d == domain.DialectSQLite && !strings.Contains(t, "char") && !strings.Contains(t, "text") && !strings.Contains(t, "clob") && t != "" {
		return clsDecimal // NUMERIC affinity: a number is stored as a number, text that is not a number stays text
	}
	return clsText
}

var intTypeRe = regexp.MustCompile(`\b(tiny|small|medium|big)?int(eger)?[248]?\b|\bserial[248]?\b|\bbigserial\b|\byear\b`)

// isIntType follows SQLite's affinity rule (any type name with INT in it) there, and whole words elsewhere, so
// "point" and "int4range" are not integers.
func isIntType(d domain.Dialect, t string) bool {
	if d == domain.DialectSQLite {
		return strings.Contains(t, "int")
	}
	return intTypeRe.MatchString(t)
}

var (
	intRe     = regexp.MustCompile(`^[+-]?[0-9]+$`)
	decimalRe = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
)

// Default is the value that asks the server for the column's default (INSERT leaves the column out; UPDATE sets DEFAULT).
const defaultKey = "$default"

func badValue(col, typeName, why string) error {
	return errs.Newf(errs.InvalidArgument, "The value for column %q is not valid for %s: %s.", col, typeName, why).WithDetail("field: " + col)
}

// Coerce reads a JSON value as a cell of the column's type. isDefault is true for {"$default": true}.
func Coerce(d domain.Dialect, col, typeName string, raw json.RawMessage) (cell domain.Cell, isDefault bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // a number beyond 2^53 keeps every digit
	var v any
	if err := dec.Decode(&v); err != nil {
		return domain.Cell{}, false, badValue(col, typeName, "it is not JSON")
	}
	if v == nil {
		return domain.Null(), false, nil
	}
	if m, ok := v.(map[string]any); ok && len(m) == 1 && m[defaultKey] == true {
		return domain.Cell{}, true, nil
	}
	cls := classOf(d, typeName)
	text := ""
	switch x := v.(type) {
	case string:
		text = x
	case json.Number:
		text = x.String()
	}
	_, isStr := v.(string)
	_, isNum := v.(json.Number)
	b, isBool := v.(bool)

	switch cls {
	case clsInt:
		if isBool && d != domain.DialectPostgres {
			return domain.Int(map[bool]int64{false: 0, true: 1}[b]), false, nil
		}
		if !isStr && !isNum {
			return domain.Cell{}, false, badValue(col, typeName, "a whole number is expected")
		}
		text = strings.TrimSpace(text)
		if !intRe.MatchString(text) {
			return domain.Cell{}, false, badValue(col, typeName, "a whole number is expected")
		}
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return domain.Int(n), false, nil
		}
		return domain.Decimal(strings.TrimPrefix(text, "+")), false, nil // beyond int64 (unsigned): the server range-checks it
	case clsFloat:
		if !isStr && !isNum {
			return domain.Cell{}, false, badValue(col, typeName, "a number is expected")
		}
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "nan":
			return domain.Float(math.NaN()), false, nil
		case "infinity", "inf", "+infinity", "+inf":
			return domain.Float(math.Inf(1)), false, nil
		case "-infinity", "-inf":
			return domain.Float(math.Inf(-1)), false, nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil && !math.IsInf(f, 0) {
			return domain.Cell{}, false, badValue(col, typeName, "a number is expected")
		}
		return domain.Float(f), false, nil
	case clsDecimal:
		if !isStr && !isNum {
			return domain.Cell{}, false, badValue(col, typeName, "a number is expected")
		}
		text = strings.TrimSpace(text)
		if !decimalRe.MatchString(text) && (d != domain.DialectPostgres || !strings.EqualFold(text, "nan")) {
			if d == domain.DialectSQLite && isStr {
				return domain.Text(text), false, nil // NUMERIC affinity keeps text that is not a number
			}
			return domain.Cell{}, false, badValue(col, typeName, "a number is expected")
		}
		return domain.Decimal(text), false, nil
	case clsBool:
		if isBool {
			return domain.Bool(b), false, nil
		}
		if isStr {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "t", "true", "1", "yes", "y", "on":
				return domain.Bool(true), false, nil
			case "f", "false", "0", "no", "n", "off":
				return domain.Bool(false), false, nil
			}
		}
		return domain.Cell{}, false, badValue(col, typeName, "true or false is expected")
	case clsJSON:
		if isStr {
			if !json.Valid([]byte(text)) {
				return domain.Cell{}, false, badValue(col, typeName, "the text is not valid JSON (write a JSON string with its own quotes)")
			}
			return domain.Cell{Kind: domain.CellJSON, Text: text}, false, nil
		}
		out, err := json.Marshal(v)
		if err != nil {
			return domain.Cell{}, false, badValue(col, typeName, "it is not valid JSON")
		}
		return domain.Cell{Kind: domain.CellJSON, Text: string(out)}, false, nil
	case clsBytes:
		h, ok := strings.CutPrefix(text, `\x`)
		if !isStr || !ok {
			return domain.Cell{}, false, badValue(col, typeName, `bytes are written as \x followed by hex digits`)
		}
		if _, err := hex.DecodeString(h); err != nil {
			return domain.Cell{}, false, badValue(col, typeName, `bytes are written as \x followed by hex digits`)
		}
		return domain.Cell{Kind: domain.CellBytes, Text: `\x` + strings.ToLower(h), Size: int64(len(h) / 2)}, false, nil
	case clsArray:
		if isStr {
			return domain.Cell{Kind: domain.CellOther, Text: text}, false, nil // an array literal such as {1,2}
		}
		lit, err := arrayLiteral(v)
		if err != nil {
			return domain.Cell{}, false, badValue(col, typeName, err.Error())
		}
		return domain.Cell{Kind: domain.CellOther, Text: lit}, false, nil
	case clsTime:
		if !isStr || strings.TrimSpace(text) == "" || len(text) > 100 {
			return domain.Cell{}, false, badValue(col, typeName, "a date or time as text is expected")
		}
		return domain.Cell{Kind: domain.CellTime, Text: strings.TrimSpace(text)}, false, nil
	}
	switch {
	case isStr:
		return domain.Text(text), false, nil
	case isNum:
		return domain.Text(text), false, nil
	case isBool:
		return domain.Text(strconv.FormatBool(b)), false, nil
	}
	// An object or array into a text column (MariaDB keeps JSON as text) is stored as its JSON text.
	out, _ := json.Marshal(v)
	return domain.Text(string(out)), false, nil
}

// arrayLiteral writes a JSON array as a PostgreSQL array literal: {"a","b",NULL,{1,2}}.
func arrayLiteral(v any) (string, error) {
	items, ok := v.([]any)
	if !ok {
		return "", errs.New(errs.InvalidArgument, "an array is expected")
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		switch x := it.(type) {
		case nil:
			b.WriteString("NULL")
		case json.Number:
			b.WriteString(x.String())
		case bool:
			b.WriteString(strconv.FormatBool(x))
		case string:
			b.WriteString(`"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(x) + `"`)
		case []any:
			inner, err := arrayLiteral(x)
			if err != nil {
				return "", err
			}
			b.WriteString(inner)
		default:
			return "", errs.New(errs.InvalidArgument, "array items must be text, numbers, true or false, null or nested arrays")
		}
	}
	b.WriteByte('}')
	return b.String(), nil
}
