package transfer

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Field is one value read from a file. Text holds the characters; Null says the file meant NULL.
type Field struct {
	Text string
	Null bool
}

// class is how an import converts text for a target column.
type class uint8

const (
	clsText class = iota
	clsBool
	clsInt
	clsDecimal
	clsFloat
	clsDate // dates, times and timestamps: written as quoted text, shape-checked
	clsJSON
	clsBytes
)

var classNames = [...]string{"text", "bool", "int", "decimal", "float", "date", "json", "bytes"}

func (c class) String() string { return classNames[c] }

// classOf reads a column's declared type (as the metadata reader reports it) and picks the conversion.
func classOf(d domain.Dialect, typeName string) class {
	t := strings.ToLower(strings.TrimSpace(typeName))
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(t, s) {
				return true
			}
		}
		return false
	}
	switch {
	case strings.HasSuffix(t, "[]") || strings.HasPrefix(t, "_") || has("range", "inet", "cidr"):
		return clsText // arrays, ranges and addresses travel as their text form
	case t == "tinyint(1)" && isMySQLFamily(d), has("bool"):
		return clsBool
	case has("interval"):
		return clsText
	case has("date", "time"): // date, datetime, time, timestamp, timestamptz
		return clsDate
	case has("json"):
		return clsJSON
	case has("blob", "bytea", "binary", "varbinary"):
		return clsBytes
	case d == domain.DialectSQLite:
		switch {
		case isIntName(t):
			return clsInt
		case has("char", "clob", "text"):
			return clsText
		case has("real", "floa", "doub"):
			return clsFloat
		case has("numeric", "decimal"):
			return clsDecimal
		}
		return clsText
	case has("numeric", "decimal", "money"):
		return clsDecimal
	case has("double", "float", "real"):
		return clsFloat
	case isIntName(t):
		return clsInt
	}
	return clsText
}

// isIntName is true for the integer types of every dialect (int, int4, bigint, mediumint unsigned, bigserial, ...) and not for
// types that only contain the letters (inet, interval, point).
func isIntName(t string) bool {
	if i := strings.IndexByte(t, '('); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "unsigned"))
	switch t {
	case "int", "integer", "tinyint", "smallint", "mediumint", "bigint", "int2", "int4", "int8", "serial", "smallserial", "bigserial", "serial2", "serial4", "serial8":
		return true
	}
	return strings.HasPrefix(t, "int ") // "int unsigned zerofill"
}

// convOpts are the number and date formats of a file.
type convOpts struct {
	DateFormat  string // a Go layout; empty means ISO shapes
	DecimalSep  string // "," for 1.234,56
	ThousandSep string
	dialect     domain.Dialect
}

// value is a field converted for one column.
type value struct {
	null bool
	cls  class
	text string
	raw  []byte
}

var dateShape = regexp.MustCompile(`^(?:-?infinity|\d{4}-\d{2}-\d{2}(?:[ T]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)?(?: ?(?:Z|[+-]\d{2}(?::?\d{2})?))?|\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?: ?(?:Z|[+-]\d{2}(?::?\d{2})?))?|\d{4}-\d{2}-\d{2} BC)$`)

func castErr(cls class, f Field) error {
	shown := f.Text
	if len(shown) > 40 {
		shown = shown[:40] + "..."
	}
	return errs.Newf(errs.InvalidArgument, "%q is not a valid %s value.", shown, cls)
}

// convert turns a field into a value of class cls.
func convert(f Field, cls class, o convOpts) (value, error) {
	if f.Null {
		return value{null: true, cls: cls}, nil
	}
	s := f.Text
	if !utf8.ValidString(s) {
		return value{}, errs.New(errs.InvalidArgument, "the text is not valid UTF-8 (name the file's encoding)")
	}
	switch cls {
	case clsText:
		return value{cls: cls, text: s}, nil
	case clsBool:
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "t", "yes", "y", "1", "on":
			return value{cls: cls, text: "true"}, nil
		case "false", "f", "no", "n", "0", "off":
			return value{cls: cls, text: "false"}, nil
		}
	case clsInt:
		n := cleanNumber(s, o)
		if isInteger(n) {
			return value{cls: cls, text: strings.TrimPrefix(n, "+")}, nil
		}
	case clsDecimal:
		n := cleanNumber(s, o)
		if numberLiteral(n) {
			return value{cls: cls, text: strings.TrimPrefix(n, "+")}, nil
		}
		if strings.EqualFold(n, "nan") {
			return value{cls: cls, text: "NaN"}, nil
		}
	case clsFloat:
		n := cleanNumber(s, o)
		if v, ok := specialFloat(n); ok {
			return value{cls: cls, text: v}, nil
		}
		if _, err := strconv.ParseFloat(n, 64); err == nil && numberLiteral(n) {
			return value{cls: cls, text: strings.TrimPrefix(n, "+")}, nil
		}
	case clsDate:
		if o.DateFormat != "" {
			if t, err := time.Parse(o.DateFormat, strings.TrimSpace(s)); err == nil {
				return value{cls: cls, text: canonicalTime(t, o.DateFormat)}, nil
			}
			break
		}
		if t := strings.TrimSpace(s); dateShape.MatchString(t) {
			return value{cls: cls, text: t}, nil
		}
	case clsJSON:
		if json.Valid([]byte(s)) {
			return value{cls: cls, text: s}, nil
		}
	case clsBytes:
		if raw, ok := parseHexBytes(s); ok {
			return value{cls: cls, raw: raw}, nil
		}
	}
	return value{}, castErr(cls, f)
}

// canonicalTime writes a parsed time in the ISO shape of the layout: date only, time only or both.
func canonicalTime(t time.Time, layout string) string {
	has := func(subs ...string) bool {
		for _, x := range subs {
			if strings.Contains(layout, x) {
				return true
			}
		}
		return false
	}
	hasDate := has("2006", "Jan", "01", "02", "_2")
	hasClock := has("15", "03", "04", "05", "PM")
	zone := has("Z07", "-07", "MST")
	switch {
	case hasDate && hasClock:
		out := t.Format("2006-01-02 15:04:05.999999999")
		if zone {
			out += t.Format("-07:00")
		}
		return out
	case hasClock:
		return t.Format("15:04:05.999999999")
	}
	return t.Format("2006-01-02")
}

func cleanNumber(s string, o convOpts) string {
	s = strings.TrimSpace(s)
	if o.ThousandSep != "" {
		s = strings.ReplaceAll(s, o.ThousandSep, "")
	}
	if o.DecimalSep != "" && o.DecimalSep != "." {
		s = strings.ReplaceAll(s, o.DecimalSep, ".")
	}
	return s
}

func isInteger(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i++
	}
	if i == len(s) {
		return false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func specialFloat(s string) (string, bool) {
	switch strings.ToLower(s) {
	case "nan":
		return "NaN", true
	case "inf", "+inf", "infinity", "+infinity":
		return "Infinity", true
	case "-inf", "-infinity":
		return "-Infinity", true
	}
	return "", false
}

// literal writes the value as a SQL literal.
func (v value) literal(d domain.Dialect, noBackslash bool) (string, error) {
	if v.null {
		return "NULL", nil
	}
	switch v.cls {
	case clsBool:
		if d == domain.DialectPostgres {
			return v.text, nil
		}
		if v.text == "true" {
			return "1", nil
		}
		return "0", nil
	case clsInt:
		return v.text, nil
	case clsDecimal:
		if numberLiteral(v.text) && d != domain.DialectSQLite {
			return v.text, nil
		}
	case clsFloat:
		switch v.text {
		case "NaN":
			return floatLiteral(d, math.NaN())
		case "Infinity":
			return floatLiteral(d, math.Inf(1))
		case "-Infinity":
			return floatLiteral(d, math.Inf(-1))
		}
		return v.text, nil
	case clsBytes:
		return bytesLiteral(d, v.raw), nil
	}
	return quoteString(d, v.text, noBackslash)
}

// copyText writes the value for PostgreSQL's COPY text format (tab separated, \N for NULL).
func (v value) copyText() string {
	if v.null {
		return `\N`
	}
	s := v.text
	if v.cls == clsBytes {
		s = `\x` + hex.EncodeToString(v.raw)
	}
	if !strings.ContainsAny(s, "\\\t\n\r") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	return r.Replace(s)
}
