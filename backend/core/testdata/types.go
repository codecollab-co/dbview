// Package testdata fills a table with made-up rows. Every value is a pure function of the seed and the row
// number, so the same seed gives the same data, a preview shows exactly what a run will write, and a stopped
// run continues from its checkpoint without keeping any state. Rows go in through the import write path
// (COPY on PostgreSQL, multi-row INSERT elsewhere) as a task of the task engine.
package testdata

import (
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// Limits and defaults.
const (
	KindTestData     = "testdata" // the task kind
	MaxRows          = 1_000_000
	PreviewRows      = 20
	DefaultNullRatio = 0.1
	maxParentKeys    = 100_000
)

// Generator names a rule may ask for. "auto" (or empty) lets the type and the column name choose.
var generators = map[string]bool{
	"auto": true, "skip": true, "const": true, "sequence": true, "int": true, "decimal": true, "float": true, "bool": true,
	"text": true, "word": true, "sentence": true, "name": true, "firstName": true, "lastName": true, "username": true,
	"email": true, "phone": true, "city": true, "country": true, "address": true, "url": true, "ip": true, "uuid": true,
	"date": true, "timestamp": true, "time": true, "json": true, "bytes": true, "enum": true, "fk": true,
}

// ColumnRule overrides what the generator does for one column.
type ColumnRule struct {
	Column    string   `json:"column"`
	Generator string   `json:"generator,omitempty"`
	Min       string   `json:"min,omitempty"`
	Max       string   `json:"max,omitempty"`
	Values    []string `json:"values,omitempty"` // enum
	Value     string   `json:"value,omitempty"`  // const
	NullRatio *float64 `json:"nullRatio,omitempty"`
}

// Spec asks for rows in one table. It is also the task's stored input.
type Spec struct {
	Connection domain.ConnectionID `json:"connection"`
	Database   string              `json:"database,omitempty"`
	Schema     string              `json:"schema,omitempty"`
	Table      string              `json:"table"`
	Rows       int64               `json:"rows"`
	Seed       int64               `json:"seed"`
	// NullRatio is the share of NULL in nullable columns that are not keys (nil: DefaultNullRatio).
	NullRatio *float64         `json:"nullRatio,omitempty"`
	Columns   []ColumnRule     `json:"columns,omitempty"`
	Approved  bool             `json:"approved,omitempty"`
	Caller    guard.CallerType `json:"caller"`
}

// PreviewColumn says what one written column gets.
type PreviewColumn struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Generator string `json:"generator"`
	Nullable  bool   `json:"nullable"`
	Unique    bool   `json:"unique"`
	Note      string `json:"note,omitempty"`
}

// Skipped is a column the run leaves out of the INSERT.
type Skipped struct {
	Column string `json:"column"`
	Reason string `json:"reason"`
}

// Preview is the plan and the first rows of a run. Sample cells are nil for NULL.
type Preview struct {
	Seed     int64           `json:"seed"`
	Rows     int64           `json:"rows"`
	Columns  []PreviewColumn `json:"columns"`
	Sample   [][]*string     `json:"sample"`
	Skipped  []Skipped       `json:"skipped"`
	Warnings []string        `json:"warnings"`
}

// Result is the summary stored on a finished task.
type Result struct {
	Rows     int64    `json:"rows"`
	Written  int64    `json:"written"`
	Seed     int64    `json:"seed"`
	Mode     string   `json:"mode"` // copy or insert
	Columns  []string `json:"columns"`
	Warnings []string `json:"warnings"`
}

func invalid(field, format string, args ...any) error {
	return errs.Newf(errs.InvalidArgument, format, args...).WithDetail("field: " + field)
}

// check validates the parts of a Spec that need no database.
func (s *Spec) check() error {
	if strings.TrimSpace(s.Table) == "" {
		return invalid("table", "A table is required.")
	}
	if s.Rows < 1 || s.Rows > MaxRows {
		return invalid("rows", "The number of rows must be between 1 and %d.", MaxRows)
	}
	if s.NullRatio != nil && (*s.NullRatio < 0 || *s.NullRatio > 1) {
		return invalid("nullRatio", "The null ratio is a number from 0 to 1.")
	}
	seen := map[string]bool{}
	for _, r := range s.Columns {
		if r.Column == "" {
			return invalid("columns", "A column rule needs the column name.")
		}
		if seen[r.Column] {
			return invalid("columns", "Column %q has two rules.", r.Column)
		}
		seen[r.Column] = true
		if r.Generator != "" && !generators[r.Generator] {
			return invalid("columns", "Column %q: %q is not a generator.", r.Column, r.Generator)
		}
		if r.NullRatio != nil && (*r.NullRatio < 0 || *r.NullRatio > 1) {
			return invalid("columns", "Column %q: the null ratio is a number from 0 to 1.", r.Column)
		}
		if r.Generator == "enum" && len(r.Values) == 0 {
			return invalid("columns", "Column %q: the enum generator needs values.", r.Column)
		}
	}
	return nil
}

func (s *Spec) nullRatio() float64 {
	if s.NullRatio == nil {
		return DefaultNullRatio
	}
	return *s.NullRatio
}
