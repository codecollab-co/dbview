package dataedit

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Op is the kind of one staged change.
type Op string

// The kinds of change.
const (
	OpUpdate Op = "update"
	OpInsert Op = "insert"
	OpDelete Op = "delete"
)

// Change is one staged edit. Values are JSON: null is NULL, "" is the empty string, numbers keep every digit,
// bytes are "\x" plus hex, and {"$default": true} asks for the column's default.
type Change struct {
	Op Op `json:"op"`
	// Key holds the values of the key columns that find the row (update and delete).
	Key map[string]json.RawMessage `json:"key,omitempty"`
	// Old holds the values the caller last saw in other columns of the row. They go into the WHERE clause, so a
	// row someone else changed in the meantime is not overwritten.
	Old map[string]json.RawMessage `json:"old,omitempty"`
	// Set holds the new values (update) or the whole row (insert; omitted columns take their default).
	Set map[string]json.RawMessage `json:"set,omitempty"`
}

type colVal struct {
	col     Column
	val     domain.Cell
	useDflt bool
}

// staged is a Change read against the table: names found, values typed.
type staged struct {
	op            Op
	key, old, set []colVal
}

// compile checks a change against the table and types its values. keyCols are the columns that find a row.
func compile(d domain.Dialect, info TableInfo, keyCols []string, ch Change) (staged, error) {
	var s staged
	s.op = ch.Op
	read := func(m map[string]json.RawMessage, what string, forWrite bool) ([]colVal, error) {
		names := make([]string, 0, len(m))
		for n := range m {
			names = append(names, n)
		}
		sortStrings(names)
		out := make([]colVal, 0, len(m))
		for _, n := range names {
			col, ok := info.column(n)
			if !ok {
				return nil, errs.Newf(errs.InvalidArgument, "The table has no column %q.", n).WithDetail("field: " + n)
			}
			if forWrite && !col.Writable() {
				why := "is computed by the database"
				if col.Always {
					why = "is an identity column that the database always fills"
				}
				return nil, errs.Newf(errs.InvalidArgument, "Column %q %s, so it cannot be set.", n, why).WithDetail("field: " + n)
			}
			cell, dflt, err := Coerce(d, n, col.Type, m[n])
			if err != nil {
				return nil, err
			}
			if dflt && !forWrite {
				return nil, errs.Newf(errs.InvalidArgument, "The default of column %q cannot be used to find a row.", n).WithDetail("field: " + n)
			}
			if cell.Kind == domain.CellNull && forWrite && !col.Nullable && !dflt {
				return nil, errs.Newf(errs.InvalidArgument, "Column %q does not accept NULL.", n).WithDetail("field: " + n)
			}
			out = append(out, colVal{col: col, val: cell, useDflt: dflt})
		}
		return out, nil
	}
	var err error
	switch ch.Op {
	case OpInsert:
		if len(ch.Key) > 0 || len(ch.Old) > 0 {
			return s, errs.New(errs.InvalidArgument, "An insert has only values to set, no key.").WithDetail("field: key")
		}
		s.set, err = read(ch.Set, "set", true)
		return s, err
	case OpUpdate, OpDelete:
		if len(keyCols) == 0 {
			return s, errs.New(errs.NoPrimaryKey, "This table has no key that finds one row.").
				WithHint("Pick the columns that identify a row and accept the risk, or add a primary key.")
		}
		for _, k := range keyCols {
			if _, ok := ch.Key[k]; !ok {
				return s, errs.Newf(errs.InvalidArgument, "The change needs a value for key column %q.", k).WithDetail("field: key." + k)
			}
		}
		if len(ch.Key) != len(keyCols) {
			return s, errs.New(errs.InvalidArgument, "The key has columns that are not part of the key used for this table.").
				WithDetail("field: key").WithHint("The key columns are: " + strings.Join(keyCols, ", ") + ".")
		}
		if s.key, err = read(ch.Key, "key", false); err != nil {
			return s, err
		}
		if s.old, err = read(ch.Old, "old", false); err != nil {
			return s, err
		}
		for _, o := range s.old {
			if _, inKey := ch.Key[o.col.Name]; inKey {
				return s, errs.Newf(errs.InvalidArgument, "Column %q is in both key and old.", o.col.Name).WithDetail("field: old." + o.col.Name)
			}
		}
		if ch.Op == OpDelete {
			if len(ch.Set) > 0 {
				return s, errs.New(errs.InvalidArgument, "A delete has no values to set.").WithDetail("field: set")
			}
			return s, nil
		}
		if len(ch.Set) == 0 {
			return s, errs.New(errs.InvalidArgument, "An update needs at least one value to set.").WithDetail("field: set")
		}
		if d == domain.DialectSQLite {
			for n, raw := range ch.Set {
				if strings.Contains(string(raw), defaultKey) {
					return s, errs.Newf(errs.NotSupported, "SQLite cannot set column %q back to its default.", n).WithHint("Write the value itself.")
				}
			}
		}
		s.set, err = read(ch.Set, "set", true)
		return s, err
	}
	return s, errs.Newf(errs.InvalidArgument, "The change kind must be update, insert or delete, not %q.", string(ch.Op)).WithDetail("field: op")
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// noop reports an update that would set every column to the value the caller said it already has.
func (s staged) noop() bool {
	if s.op != OpUpdate || len(s.old) == 0 {
		return false
	}
	for _, v := range s.set {
		var old *colVal
		for i := range s.old {
			if s.old[i].col.Name == v.col.Name {
				old = &s.old[i]
			}
		}
		if old == nil || v.useDflt || old.val.Kind != v.val.Kind || old.val.String() != v.val.String() {
			return false
		}
	}
	return true
}

// Statement is one SQL statement of a commit, with the values it binds.
type Statement struct {
	Change int    `json:"change"` // index of the staged change
	Op     Op     `json:"op"`
	SQL    string `json:"sql"`
	// Args are the values bound to the placeholders, in order.
	Args []domain.Cell `json:"args"`
	// Display is the statement with the values written in, for reading and copying. It is never executed.
	Display string `json:"display"`
	// Expect is the number of rows the statement must change.
	Expect int `json:"expect"`
	// find selects the rows the statement targets (update and delete): CountSQL counts them, LockSQL reads and
	// locks up to two of them, both with the same arguments.
	CountSQL string        `json:"-"`
	LockSQL  string        `json:"-"`
	FindArgs []domain.Cell `json:"-"`
}

// binder turns a value into text at its place in a statement: a placeholder (and remembers the value) or a literal.
type binder struct {
	d     domain.Dialect
	exec  bool
	args  []domain.Cell
	count int
}

func (b *binder) bind(c domain.Cell) string {
	if !b.exec {
		return Literal(b.d, c)
	}
	b.count++
	b.args = append(b.args, c)
	return placeholder(b.d, b.count)
}

// eq writes `col = value`, or `col IS NULL`, comparing the way each type allows.
// eq compares a column with a value. exact is for old values: MySQL and MariaDB compare text with the column's
// collation (case-insensitive, trailing spaces ignored), which would hide a concurrent change, so text is compared
// byte for byte and by length. Key columns keep the plain comparison so the index is used.
func (b *binder) eq(v colVal, exact bool) string {
	name := QuoteIdent(b.d, v.col.Name)
	if v.val.Kind == domain.CellNull {
		return name + " IS NULL"
	}
	t := strings.ToLower(v.col.Type)
	switch {
	case exact && (b.d == domain.DialectMySQL || b.d == domain.DialectMariaDB) && v.val.Kind == domain.CellText &&
		(strings.Contains(t, "char") || strings.Contains(t, "text")):
		return "(CONVERT(" + name + " USING utf8mb4) COLLATE utf8mb4_bin = " + b.bind(v.val) +
			" AND CHAR_LENGTH(" + name + ") = " + strconv.Itoa(utf8.RuneCountInString(v.val.Text)) + ")"
	case b.d == domain.DialectPostgres && (t == "json" || t == "xml"):
		return name + "::text = " + b.bind(v.val) // these types have no equality operator
	case b.d == domain.DialectMySQL && t == "json":
		return name + " = CAST(" + b.bind(v.val) + " AS JSON)"
	}
	return name + " = " + b.bind(v.val)
}

func (b *binder) where(key, old []colVal) string {
	parts := make([]string, 0, len(key)+len(old))
	for _, v := range key {
		parts = append(parts, b.eq(v, false))
	}
	for _, v := range old {
		parts = append(parts, b.eq(v, true))
	}
	return strings.Join(parts, " AND ")
}

// build writes the statements for staged changes. exec chooses placeholders (true) or literals (false).
func build(d domain.Dialect, ref domain.ObjectRef, s staged, exec bool) (sql string, args []domain.Cell, find, lock string, findArgs []domain.Cell) {
	tbl := QuoteTable(d, ref)
	b := &binder{d: d, exec: exec}
	switch s.op {
	case OpInsert:
		var cols, vals []string
		for _, v := range s.set {
			if v.useDflt {
				continue // an omitted column takes its default
			}
			cols = append(cols, QuoteIdent(d, v.col.Name))
			vals = append(vals, b.bind(v.val))
		}
		switch {
		case len(cols) > 0:
			sql = "INSERT INTO " + tbl + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(vals, ", ") + ")"
		case d == domain.DialectMySQL || d == domain.DialectMariaDB:
			sql = "INSERT INTO " + tbl + " () VALUES ()"
		default:
			sql = "INSERT INTO " + tbl + " DEFAULT VALUES"
		}
		return sql, b.args, "", "", nil
	case OpUpdate:
		sets := make([]string, 0, len(s.set))
		for _, v := range s.set {
			val := "DEFAULT"
			if !v.useDflt {
				val = b.bind(v.val)
			}
			sets = append(sets, QuoteIdent(d, v.col.Name)+" = "+val)
		}
		w := b.where(s.key, s.old)
		sql = "UPDATE " + tbl + " SET " + strings.Join(sets, ", ") + " WHERE " + w
	default:
		w := b.where(s.key, s.old)
		sql = "DELETE FROM " + tbl + " WHERE " + w
	}
	// The same WHERE again for counting and locking, with its own numbering.
	fb := &binder{d: d, exec: exec}
	w := fb.where(s.key, s.old)
	find = "SELECT COUNT(*) FROM " + tbl + " WHERE " + w
	lock = "SELECT 1 FROM " + tbl + " WHERE " + w + " LIMIT 2"
	if d != domain.DialectSQLite {
		lock += " FOR UPDATE"
	}
	return sql, b.args, find, lock, fb.args
}
