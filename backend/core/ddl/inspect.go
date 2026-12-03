package ddl

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
)

// Inspector reads the current structure of one table. It is the port the diff depends on: the default implementation
// asks the catalogs through a session, and the metadata reader of the `meta` agent can stand in for it later.
// exists is false (and the error nil) when the table is not there.
type Inspector interface {
	Table(ctx context.Context, r Reader, schema, name string) (t Table, exists bool, err error)
	// Dependents lists what reads or references the table: views, triggers and foreign keys of other tables.
	Dependents(ctx context.Context, r Reader, schema, name string) ([]Dependency, error)
}

// Dependency is an object that depends on the one being changed.
type Dependency struct {
	Kind   string `json:"kind"` // view, trigger, foreign_key
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// Reader runs the catalog queries of an inspector on a read-only session.
type Reader struct {
	Sess    driver.Session
	Dialect domain.Dialect
}

// Row is one result row with null-aware accessors.
type Row []domain.Cell

// S returns column i as text; a NULL is "".
func (r Row) S(i int) string {
	if i >= len(r) || r[i].Kind == domain.CellNull {
		return ""
	}
	return r[i].String()
}

// Null reports whether column i is NULL.
func (r Row) Null(i int) bool { return i >= len(r) || r[i].Kind == domain.CellNull }

// Bool reads the spellings of true that the supported servers use.
func (r Row) Bool(i int) bool {
	switch strings.ToLower(r.S(i)) {
	case "t", "true", "1", "yes", "y":
		return true
	}
	return false
}

// Int reads column i as an integer; anything unreadable is 0.
func (r Row) Int(i int) int {
	n := 0
	for _, c := range r.S(i) {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// Query reads every row of a read statement.
func (r Reader) Query(ctx context.Context, sql string) ([]Row, error) {
	cur, err := r.Sess.Query(ctx, driver.Statement{SQL: sql})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []Row
	for done := false; !done; {
		var rows []domain.Row
		if rows, done, err = cur.Next(500); err != nil {
			return nil, err
		}
		for _, row := range rows {
			out = append(out, Row(row))
		}
	}
	return out, nil
}

// One reads the first column of the first row ("" when there is none).
func (r Reader) One(ctx context.Context, sql string) (string, error) {
	rows, err := r.Query(ctx, sql)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].S(0), nil
}

// defaultSchema is the schema unqualified names live in.
func (r Reader) defaultSchema(ctx context.Context) (string, error) {
	switch r.Dialect {
	case domain.DialectPostgres:
		return r.One(ctx, "SELECT current_schema()")
	case domain.DialectSQLite:
		return "main", nil
	}
	return r.One(ctx, "SELECT DATABASE()")
}

// sqlInspector is the default Inspector: catalog queries per dialect.
type sqlInspector struct{}

func (sqlInspector) Table(ctx context.Context, r Reader, schema, name string) (Table, bool, error) {
	switch r.Dialect {
	case domain.DialectPostgres:
		return inspectPG(ctx, r, schema, name)
	case domain.DialectSQLite:
		return inspectSQLite(ctx, r, schema, name)
	}
	return inspectMySQL(ctx, r, schema, name)
}

func (sqlInspector) Dependents(ctx context.Context, r Reader, schema, name string) ([]Dependency, error) {
	switch r.Dialect {
	case domain.DialectPostgres:
		return dependentsPG(ctx, r, schema, name)
	case domain.DialectSQLite:
		return dependentsSQLite(ctx, r, schema, name)
	}
	return dependentsMySQL(ctx, r, schema, name)
}

// likeEscape makes s safe inside a LIKE pattern that uses backslash as the escape character.
func likeEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// splitList splits the \x1f-joined lists the catalog queries aggregate.
func splitList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x1f")
}
