package domain

import "time"

// ObjectKind names a kind of database object.
type ObjectKind string

// Object kinds. A database lists the kinds it has; the others come back as an empty list.
const (
	KindTable            ObjectKind = "table"
	KindView             ObjectKind = "view"
	KindMaterializedView ObjectKind = "materialized_view"
	KindSequence         ObjectKind = "sequence"
	KindFunction         ObjectKind = "function"
	KindProcedure        ObjectKind = "procedure"
	KindTrigger          ObjectKind = "trigger"
	KindIndex            ObjectKind = "index"
	KindType             ObjectKind = "type"
)

// ObjectKinds lists every kind, in the order the explorer shows them.
var ObjectKinds = []ObjectKind{
	KindTable, KindView, KindMaterializedView, KindSequence, KindFunction, KindProcedure, KindTrigger, KindIndex, KindType,
}

// Valid reports whether k is a kind the metadata reader knows.
func (k ObjectKind) Valid() bool {
	for _, v := range ObjectKinds {
		if k == v {
			return true
		}
	}
	return false
}

// ObjectRef points at one object. Catalog is the database name.
type ObjectRef struct {
	Catalog string     `json:"catalog,omitempty"`
	Schema  string     `json:"schema,omitempty"`
	Name    string     `json:"name"`
	Kind    ObjectKind `json:"kind"`
	// Table is the table a trigger or an index belongs to.
	Table string `json:"table,omitempty"`
	// Args tells overloaded functions and procedures apart: the identity arguments, as PostgreSQL writes them ("integer, text").
	Args string `json:"args,omitempty"`
}

// Catalog is a database on the server.
type Catalog struct {
	Name string `json:"name"`
}

// Schema is a namespace inside a database. System marks built-in ones.
type Schema struct {
	Name   string `json:"name"`
	System bool   `json:"system"`
}

// Generated describes a computed column.
type Generated struct {
	Expression string `json:"expression"`
	// Stored is true when the value is written to disk, false when it is computed on read.
	Stored bool `json:"stored"`
}

// ColumnInfo describes one column of a table or view.
type ColumnInfo struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	TypeName string `json:"typeName"`
	Nullable bool   `json:"nullable"`
	Default  string `json:"default,omitempty"`
	Comment  string `json:"comment,omitempty"`
	// AutoIncrement is true when the server fills the column with the next number: AUTO_INCREMENT,
	// serial, an identity column, or a SQLite rowid alias.
	AutoIncrement bool `json:"autoIncrement,omitempty"`
	// Identity is "always" or "by default" for a PostgreSQL identity column.
	Identity  string     `json:"identity,omitempty"`
	Generated *Generated `json:"generated,omitempty"`
}

// IndexInfo describes one index. Columns are in key order; an expression index lists the expression text.
type IndexInfo struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary"`
	// Method is the access method (btree, hash, gin, ...); empty when the database has no choice.
	Method string `json:"method,omitempty"`
	// Where is the predicate of a partial index.
	Where string `json:"where,omitempty"`
	// Include lists the non-key columns a covering index carries.
	Include []string `json:"include,omitempty"`
	// Visible is nil when the database cannot hide an index from the planner.
	Visible *bool `json:"visible,omitempty"`
}

// ForeignKey describes one foreign key. OnUpdate and OnDelete are NO ACTION, RESTRICT, CASCADE, SET NULL or SET DEFAULT.
type ForeignKey struct {
	Name       string   `json:"name,omitempty"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema,omitempty"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
	OnUpdate   string   `json:"onUpdate,omitempty"`
	OnDelete   string   `json:"onDelete,omitempty"`
	Deferrable bool     `json:"deferrable,omitempty"`
	// InitiallyDeferred is true when the check waits for the end of the transaction by default.
	InitiallyDeferred bool `json:"initiallyDeferred,omitempty"`
}

// UniqueConstraint is a UNIQUE constraint.
type UniqueConstraint struct {
	Name    string   `json:"name,omitempty"`
	Columns []string `json:"columns"`
}

// CheckConstraint is a CHECK constraint.
type CheckConstraint struct {
	Name       string `json:"name,omitempty"`
	Expression string `json:"expression"`
}

// TableStats are the numbers the server keeps about a table. They are estimates, and a field the server
// does not keep is nil.
type TableStats struct {
	RowEstimate *int64     `json:"rowEstimate,omitempty"`
	DataBytes   *int64     `json:"dataBytes,omitempty"`
	IndexBytes  *int64     `json:"indexBytes,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// TableDetail is the structure of a table or view. A field the database does not have is empty or absent.
type TableDetail struct {
	Ref         ObjectRef          `json:"ref"`
	Columns     []ColumnInfo       `json:"columns"`
	PrimaryKey  []string           `json:"primaryKey"`
	Indexes     []IndexInfo        `json:"indexes"`
	ForeignKeys []ForeignKey       `json:"foreignKeys"`
	Uniques     []UniqueConstraint `json:"uniques"`
	Checks      []CheckConstraint  `json:"checks"`
	Comment     string             `json:"comment,omitempty"`
	Owner       string             `json:"owner,omitempty"`
	Engine      string             `json:"engine,omitempty"`
	Charset     string             `json:"charset,omitempty"`
	Collation   string             `json:"collation,omitempty"`
	Stats       *TableStats        `json:"stats,omitempty"`
}

// Normalize replaces nil slices by empty ones, so the JSON has lists and never null.
func (t *TableDetail) Normalize() {
	if t.Columns == nil {
		t.Columns = []ColumnInfo{}
	}
	if t.PrimaryKey == nil {
		t.PrimaryKey = []string{}
	}
	if t.Indexes == nil {
		t.Indexes = []IndexInfo{}
	}
	if t.ForeignKeys == nil {
		t.ForeignKeys = []ForeignKey{}
	}
	if t.Uniques == nil {
		t.Uniques = []UniqueConstraint{}
	}
	if t.Checks == nil {
		t.Checks = []CheckConstraint{}
	}
	for i := range t.Indexes {
		if t.Indexes[i].Columns == nil {
			t.Indexes[i].Columns = []string{}
		}
	}
}

// ColumnMatch is a column whose name matched a search.
type ColumnMatch struct {
	Object ObjectRef `json:"object"`
	Column string    `json:"column"`
}
