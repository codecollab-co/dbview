// Package ddl plans and applies schema changes. Everything is a plan first: a list of statements with risk
// notes, computed from the current structure and the structure the user wants. Apply runs a plan through the
// Guard, stops at the first failure and says what already ran.
//
// The package reads the current structure itself (inspect_*.go) through a read-only session, behind the small
// Inspector port, so the `meta` agent's richer TableDetail can replace it later without touching the diff.
package ddl

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Action says what a Spec asks for.
type Action string

// The actions.
const (
	CreateDatabase Action = "create_database"
	DropDatabase   Action = "drop_database"
	CreateSchema   Action = "create_schema"
	DropSchema     Action = "drop_schema"
	CreateTable    Action = "create_table"
	AlterTable     Action = "alter_table"
	DropTable      Action = "drop_table"
	TruncateTable  Action = "truncate_table"
	RenameTable    Action = "rename_table"
	CopyTable      Action = "copy_table"
	CreateView     Action = "create_view"
	ReplaceView    Action = "replace_view"
	DropView       Action = "drop_view"
	CreateRoutine  Action = "create_routine"
	ReplaceRoutine Action = "replace_routine"
	DropRoutine    Action = "drop_routine"
)

// Actions lists every action, for help text and validation.
var Actions = []Action{CreateDatabase, DropDatabase, CreateSchema, DropSchema, CreateTable, AlterTable, DropTable, TruncateTable,
	RenameTable, CopyTable, CreateView, ReplaceView, DropView, CreateRoutine, ReplaceRoutine, DropRoutine}

// RoutineKind names what a routine action works on.
type RoutineKind string

// The routine kinds.
const (
	Function  RoutineKind = "function"
	Procedure RoutineKind = "procedure"
	Trigger   RoutineKind = "trigger"
)

// Spec is one request for a schema change. Which fields apply depends on Action; the others must be empty.
type Spec struct {
	Action Action `json:"action"`
	// Database opens the session on another database of the server (default: the connection's own).
	Database string `json:"database,omitempty"`
	// Schema is the PostgreSQL schema or SQLite attached name. In MySQL and MariaDB a schema is a database: it names
	// the database that holds the object.
	Schema string `json:"schema,omitempty"`
	// Name is the object: database, schema, table, view or routine. For create_table and alter_table the name is Table.Name.
	Name    string `json:"name,omitempty"`
	NewName string `json:"newName,omitempty"` // rename_table, copy_table
	// Table is the wanted definition for create_table and alter_table.
	Table *Table `json:"table,omitempty"`
	// WithData makes copy_table copy the rows too.
	WithData bool `json:"withData,omitempty"`
	// Cascade adds CASCADE to a drop (PostgreSQL only).
	Cascade bool `json:"cascade,omitempty"`
	// IfNotExists adds IF NOT EXISTS to a create.
	IfNotExists bool `json:"ifNotExists,omitempty"`
	// Charset and Collation are for create_database in MySQL and MariaDB; PostgreSQL takes Charset as its encoding.
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	// Definition is the SELECT of a view, or the full CREATE text of a routine or trigger.
	Definition string      `json:"definition,omitempty"`
	Routine    RoutineKind `json:"routine,omitempty"`
	// OnTable is the table of a trigger (PostgreSQL needs it to drop one). Arguments are the argument types of a
	// PostgreSQL function or procedure, as listed, for example "integer, text".
	OnTable   string `json:"onTable,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// Table is a table as it is, or as it should be.
type Table struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
	// Engine, Charset and Collation are for MySQL and MariaDB. Empty means "do not care" when comparing.
	Engine      string       `json:"engine,omitempty"`
	Charset     string       `json:"charset,omitempty"`
	Collation   string       `json:"collation,omitempty"`
	Columns     []Column     `json:"columns"`
	PrimaryKey  *PrimaryKey  `json:"primaryKey,omitempty"`
	Uniques     []Unique     `json:"uniques,omitempty"`
	Checks      []Check      `json:"checks,omitempty"`
	ForeignKeys []ForeignKey `json:"foreignKeys,omitempty"`
	Indexes     []Index      `json:"indexes,omitempty"`
}

// Column is one column. Give a portable Type from the picker (with Length, Precision, Scale where it takes them),
// or Native to write the type exactly as the server spells it. A column is nullable unless NotNull is set.
type Column struct {
	Name string `json:"name"`
	// From renames: the column that is called From now becomes Name.
	From      string `json:"from,omitempty"`
	Type      string `json:"type,omitempty"`
	Length    int    `json:"length,omitempty"`
	Precision int    `json:"precision,omitempty"`
	Scale     int    `json:"scale,omitempty"`
	// Native is the server's own type text. When a table is read from the database it always holds the type; for a
	// wanted column it wins over Type.
	Native  string `json:"native,omitempty"`
	NotNull bool   `json:"notNull,omitempty"`
	// Default is SQL text, used as written: 0, 'abc', now(), CURRENT_TIMESTAMP.
	Default  string `json:"default,omitempty"`
	Identity bool   `json:"identity,omitempty"` // PostgreSQL identity, MySQL AUTO_INCREMENT, SQLite AUTOINCREMENT
	Comment  string `json:"comment,omitempty"`
}

// PrimaryKey is the primary key. Name is used where the server lets it be named (PostgreSQL).
type PrimaryKey struct {
	Name    string   `json:"name,omitempty"`
	Columns []string `json:"columns"`
}

// Unique is a unique constraint.
type Unique struct {
	Name    string   `json:"name,omitempty"`
	Columns []string `json:"columns"`
	auto    bool
}

// Check is a CHECK constraint; Expr is the SQL condition.
type Check struct {
	Name string `json:"name,omitempty"`
	Expr string `json:"expr"`
	auto bool
}

// ForeignKey is a foreign key. RefSchema empty means the table's own schema. OnDelete and OnUpdate are NO ACTION,
// RESTRICT, CASCADE, SET NULL or SET DEFAULT; empty means NO ACTION.
type ForeignKey struct {
	Name       string   `json:"name,omitempty"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema,omitempty"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
	OnDelete   string   `json:"onDelete,omitempty"`
	OnUpdate   string   `json:"onUpdate,omitempty"`
	auto       bool
}

// Index is a plain or unique index. Method is a PostgreSQL access method (btree when empty). An index DBView cannot
// model (expression, partial, prefix length, full text) is read with Raw set to its definition and is left alone.
type Index struct {
	Name    string   `json:"name,omitempty"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique,omitempty"`
	Method  string   `json:"method,omitempty"`
	Raw     string   `json:"raw,omitempty"`
	auto    bool
}

// UnmarshalJSON refuses unknown fields so a typo in a definition file is an error, not a silent no-op.
func (s *Spec) UnmarshalJSON(b []byte) error {
	type plain Spec
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return errs.Wrap(errs.InvalidArgument, "The definition is not valid: "+err.Error(), err).
			WithHint("Check the field names against `dbview ddl plan --help`.")
	}
	*s = Spec(p)
	return nil
}

// validIdent checks a name that will be quoted into SQL. Quoting makes every character safe except the ones a
// lexer or a server cannot carry, so those are refused: empty names, NUL and control characters.
func validIdent(what, name string) error {
	if strings.TrimSpace(name) == "" {
		return errs.Newf(errs.InvalidArgument, "%s needs a name.", what).WithDetail("field: name")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errs.Newf(errs.InvalidArgument, "The %s name contains control characters.", what).WithDetail("field: name")
	}
	if len(name) > 255 {
		return errs.Newf(errs.InvalidArgument, "The %s name is longer than 255 bytes.", what).WithDetail("field: name")
	}
	return nil
}

var fkActions = map[string]bool{"": true, "NO ACTION": true, "RESTRICT": true, "CASCADE": true, "SET NULL": true, "SET DEFAULT": true}

// validate checks a wanted table for mistakes that no server would accept and that a diff could not repair.
func (t *Table) validate(d domain.Dialect) error {
	if err := validIdent("table", t.Name); err != nil {
		return err
	}
	if len(t.Columns) == 0 {
		return errs.New(errs.InvalidArgument, "A table needs at least one column.").WithDetail("field: columns")
	}
	cols := map[string]bool{}
	for _, c := range t.Columns {
		if err := validIdent("column", c.Name); err != nil {
			return err
		}
		if cols[c.Name] {
			return errs.Newf(errs.InvalidArgument, "The column %q appears twice.", c.Name).WithDetail("field: columns")
		}
		cols[c.Name] = true
		if c.Native == "" && c.Type == "" {
			return errs.Newf(errs.InvalidArgument, "The column %q has no type.", c.Name).WithDetail("field: columns.type").
				WithHint("Pick a portable type (see `dbview ddl types`) or give the native type.")
		}
		if c.Native == "" {
			if _, ok := portable[c.Type]; !ok {
				return errs.Newf(errs.InvalidArgument, "The column %q has an unknown type %q.", c.Name, c.Type).WithDetail("field: columns.type").
					WithHint("Run `dbview ddl types` for the list, or give the native type.")
			}
		}
		if c.Length < 0 || c.Precision < 0 || c.Scale < 0 || c.Scale > c.Precision && c.Precision > 0 {
			return errs.Newf(errs.InvalidArgument, "The column %q has an invalid length, precision or scale.", c.Name).WithDetail("field: columns")
		}
		if strings.ContainsAny(c.Native, ";") || strings.Contains(c.Native, "--") || strings.Contains(c.Native, "/*") {
			return errs.Newf(errs.InvalidArgument, "The native type of %q must be a type name, not a statement.", c.Name).WithDetail("field: columns.native")
		}
		if d == domain.DialectSQLite && c.Comment != "" {
			continue // dropped with a warning when the plan is built
		}
	}
	has := func(field string, names []string) error {
		if len(names) == 0 {
			return errs.Newf(errs.InvalidArgument, "A %s needs at least one column.", field).WithDetail("field: " + field)
		}
		for _, n := range names {
			if !cols[n] {
				return errs.Newf(errs.InvalidArgument, "The %s uses the column %q, which the table does not have.", field, n).WithDetail("field: " + field)
			}
		}
		return nil
	}
	if t.PrimaryKey != nil {
		if err := has("primary key", t.PrimaryKey.Columns); err != nil {
			return err
		}
	}
	for _, u := range t.Uniques {
		if err := has("unique constraint", u.Columns); err != nil {
			return err
		}
	}
	for _, ix := range t.Indexes {
		if err := has("index", ix.Columns); err != nil {
			return err
		}
	}
	for _, c := range t.Checks {
		if strings.TrimSpace(c.Expr) == "" {
			return errs.New(errs.InvalidArgument, "A check constraint needs an expression.").WithDetail("field: checks")
		}
	}
	for _, f := range t.ForeignKeys {
		if err := has("foreign key", f.Columns); err != nil {
			return err
		}
		if f.RefTable == "" || len(f.RefColumns) != len(f.Columns) {
			return errs.New(errs.InvalidArgument, "A foreign key needs a referenced table and as many referenced columns as columns.").WithDetail("field: foreignKeys")
		}
		if !fkActions[strings.ToUpper(f.OnDelete)] || !fkActions[strings.ToUpper(f.OnUpdate)] {
			return errs.New(errs.InvalidArgument, "A foreign key action must be NO ACTION, RESTRICT, CASCADE, SET NULL or SET DEFAULT.").WithDetail("field: foreignKeys")
		}
	}
	return nil
}
