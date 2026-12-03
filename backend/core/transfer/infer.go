package transfer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/codecollab-co/dbview/core/domain"
)

// kind is a type inferred from file contents.
type kind uint8

const (
	kNone kind = iota // only empty values so far
	kBool
	kInt
	kBigint
	kDecimal
	kFloat
	kDate
	kTimestamp
	kJSON
	kText
)

var kindNames = [...]string{"unknown", "bool", "int", "bigint", "decimal", "float", "date", "timestamp", "json", "text"}

func (k kind) String() string { return kindNames[k] }

var (
	dateOnly = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	dateTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?( ?(?:Z|[+-]\d{2}(?::?\d{2})?))?$`)
)

// inferred is the type of one column.
type inferred struct {
	Kind      kind
	Precision int  // decimal digits in total
	Scale     int  // decimal digits after the point
	MaxLen    int  // longest text, in characters
	Zone      bool // timestamps carry an offset
}

// colStats collects what the values of one column look like.
type colStats struct {
	inferred
	Count, Nulls int
	Samples      []string
}

// merge combines the kind so far with the kind of a new value.
func merge(a, b kind) kind {
	switch {
	case a == b || b == kNone:
		return a
	case a == kNone:
		return b
	}
	lo, hi := min(a, b), max(a, b)
	switch {
	case lo == kInt && hi == kBigint, lo == kInt && hi == kDecimal, lo == kBigint && hi == kDecimal:
		return hi
	case (lo == kInt || lo == kBigint || lo == kDecimal) && hi == kFloat:
		return kFloat
	case lo == kDate && hi == kTimestamp:
		return kTimestamp
	}
	return kText
}

// add looks at one value.
func (c *colStats) add(f Field, o convOpts) {
	c.Count++
	if f.Null {
		c.Nulls++
		return
	}
	s := f.Text
	if n := len([]rune(s)); n > c.MaxLen {
		c.MaxLen = n
	}
	if len(c.Samples) < 3 {
		c.Samples = append(c.Samples, s)
	}
	k, prec, scale, zone := classify(s, o)
	c.Kind = merge(c.Kind, k)
	c.Precision, c.Scale = max(c.Precision, prec), max(c.Scale, scale)
	c.Zone = c.Zone || zone
}

// classify decides the kind of one non-null value.
func classify(s string, o convOpts) (k kind, precision, scale int, zone bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return kText, 0, 0, false
	}
	switch strings.ToLower(t) {
	case "true", "false":
		return kBool, 0, 0, false
	}
	n := cleanNumber(t, o)
	switch {
	case isInteger(n):
		digits := strings.TrimLeft(n, "+-")
		if len(digits) > 1 && digits[0] == '0' {
			return kText, 0, 0, false // 007 is a code, not a number
		}
		v, err := strconv.ParseInt(n, 10, 64)
		switch {
		case err != nil:
			return kDecimal, len(digits), 0, false
		case v > 2147483647 || v < -2147483648:
			return kBigint, 0, 0, false
		}
		return kInt, 0, 0, false
	case numberLiteral(n) && !strings.ContainsAny(n, "eE"):
		whole, frac, _ := strings.Cut(strings.TrimLeft(n, "+-"), ".")
		if len(whole) > 1 && whole[0] == '0' {
			return kText, 0, 0, false
		}
		return kDecimal, len(whole) + len(frac), len(frac), false
	case numberLiteral(n):
		if _, err := strconv.ParseFloat(n, 64); err == nil {
			return kFloat, 0, 0, false
		}
	}
	if o.DateFormat != "" {
		if _, err := time.Parse(o.DateFormat, t); err == nil {
			if strings.Contains(o.DateFormat, "15") || strings.Contains(o.DateFormat, "03") || strings.Contains(o.DateFormat, "04") {
				return kTimestamp, 0, 0, false
			}
			return kDate, 0, 0, false
		}
		return kText, 0, 0, false
	}
	switch {
	case dateOnly.MatchString(t):
		return kDate, 0, 0, false
	case dateTime.MatchString(t):
		m := dateTime.FindStringSubmatch(t)
		return kTimestamp, 0, 0, m[1] != ""
	case (t[0] == '{' || t[0] == '[') && json.Valid([]byte(t)):
		return kJSON, 0, 0, false
	}
	return kText, 0, 0, false
}

// looksLikeHeader guesses whether the first row of a file is a header: every cell is non-empty text
// that is not a number, a date or a boolean, and the cells are different.
func looksLikeHeader(first []Field, rest [][]Field, o convOpts) bool {
	seen := map[string]bool{}
	for _, f := range first {
		t := strings.TrimSpace(f.Text)
		if f.Null || t == "" || seen[t] {
			return false
		}
		seen[t] = true
		if k, _, _, _ := classify(t, o); k != kText && k != kJSON {
			return false
		}
	}
	if len(rest) == 0 {
		return true
	}
	// A header over data that is also all plain text cannot be told from a data row; call it a header when
	// the first row is shaped like names (no spaces around, short).
	typed := false
	for _, r := range rest {
		for _, f := range r {
			if k, _, _, _ := classify(f.Text, o); !f.Null && k != kText {
				typed = true
			}
		}
	}
	if typed {
		return true
	}
	for _, f := range first {
		if len(f.Text) > 64 {
			return false
		}
	}
	return true
}

// ---- table creation

// TableColumn is a column of a table to create.
type TableColumn struct {
	Name     string
	Type     string // a type name of the dialect
	Nullable bool
}

// NewTable describes a table to create.
type NewTable struct {
	Schema, Name string
	Columns      []TableColumn
	PrimaryKey   []string
}

// TableCreator writes CREATE TABLE statements. The ddl package will provide one; until then basicCreator does the job.
type TableCreator interface {
	CreateTable(d domain.Dialect, t NewTable) (string, error)
}

type basicCreator struct{}

func (basicCreator) CreateTable(d domain.Dialect, t NewTable) (string, error) {
	if err := sqlDialect(d); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("CREATE TABLE " + qualify(d, t.Schema, t.Name) + " (\n")
	for i, c := range t.Columns {
		b.WriteString("  " + quoteIdent(d, c.Name) + " " + c.Type)
		if !c.Nullable {
			b.WriteString(" NOT NULL")
		}
		if i < len(t.Columns)-1 || len(t.PrimaryKey) > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	if len(t.PrimaryKey) > 0 {
		keys := make([]string, len(t.PrimaryKey))
		for i, k := range t.PrimaryKey {
			keys[i] = quoteIdent(d, k)
		}
		b.WriteString("  PRIMARY KEY (" + strings.Join(keys, ", ") + ")\n")
	}
	b.WriteString(")")
	return b.String(), nil
}

// sqlType names the column type for an inferred type.
func sqlType(d domain.Dialect, t inferred) string {
	mysql := isMySQLFamily(d)
	switch t.Kind {
	case kBool:
		switch {
		case d == domain.DialectPostgres:
			return "boolean"
		case mysql:
			return "tinyint(1)"
		}
		return "BOOLEAN"
	case kInt:
		if d == domain.DialectSQLite {
			return "INTEGER"
		}
		return "integer"
	case kBigint:
		if d == domain.DialectSQLite {
			return "INTEGER"
		}
		return "bigint"
	case kDecimal:
		p, s := max(t.Precision, 1), t.Scale
		switch {
		case d == domain.DialectSQLite:
			return "NUMERIC"
		case mysql && p > 65, d == domain.DialectPostgres && p > 1000:
			return "double"
		case mysql:
			return "decimal(" + strconv.Itoa(max(p, s+1)) + "," + strconv.Itoa(s) + ")"
		}
		return "numeric(" + strconv.Itoa(max(p, s+1)) + "," + strconv.Itoa(s) + ")"
	case kFloat:
		switch {
		case d == domain.DialectPostgres:
			return "double precision"
		case mysql:
			return "double"
		}
		return "REAL"
	case kDate:
		if d == domain.DialectSQLite {
			return "DATE"
		}
		return "date"
	case kTimestamp:
		switch {
		case d == domain.DialectPostgres && t.Zone:
			return "timestamptz"
		case d == domain.DialectPostgres:
			return "timestamp"
		case mysql:
			return "datetime(6)"
		}
		return "DATETIME"
	case kJSON:
		switch {
		case d == domain.DialectPostgres:
			return "jsonb"
		case mysql:
			return "json"
		}
		return "JSON"
	}
	switch { // text, and columns with no value at all
	case d == domain.DialectSQLite:
		return "TEXT"
	case mysql && t.MaxLen <= 255:
		return "varchar(255)"
	case mysql && t.MaxLen <= 16000:
		return "text"
	case mysql:
		return "longtext"
	}
	return "text"
}

// columnName makes a friendly lower-case name from a header: letters, digits and underscores.
func columnName(header string, pos int) string {
	var b strings.Builder
	under := true
	for _, r := range strings.TrimSpace(header) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			under = false
		} else if !under {
			b.WriteByte('_')
			under = true
		}
	}
	name := strings.TrimRight(b.String(), "_")
	switch {
	case name == "":
		return "column_" + strconv.Itoa(pos)
	case unicode.IsDigit([]rune(name)[0]):
		name = "c_" + name
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return name
}
