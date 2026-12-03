package ddl

import (
	"regexp"
	"slices"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// normalize prepares a wanted table for comparing and rendering. It returns a copy with native types spelled out,
// primary key columns marked NOT NULL and every constraint and index named (auto marks the names made here, so
// they match an existing constraint by structure instead of by name).
func normalize(d domain.Dialect, schema string, in Table) (Table, []string, error) {
	t := in
	t.Columns = slices.Clone(in.Columns)
	t.Uniques = slices.Clone(in.Uniques)
	t.Checks = slices.Clone(in.Checks)
	t.ForeignKeys = slices.Clone(in.ForeignKeys)
	t.Indexes = slices.Clone(in.Indexes)
	if in.PrimaryKey != nil {
		pk := *in.PrimaryKey
		t.PrimaryKey = &pk
	}
	var warn []string
	if !mysqlFamily(d) && (t.Engine != "" || t.Charset != "" || t.Collation != "") {
		return t, nil, errs.New(errs.InvalidArgument, "Engine, charset and collation apply to MySQL and MariaDB tables only.").WithDetail("field: engine")
	}
	if d != domain.DialectPostgres {
		for _, ix := range t.Indexes {
			if ix.Method != "" && ix.Raw == "" {
				return t, nil, errs.New(errs.InvalidArgument, "An index method applies to PostgreSQL only.").WithDetail("field: indexes.method")
			}
		}
	}
	if d == domain.DialectSQLite {
		commented := t.Comment != ""
		t.Comment = ""
		for i := range t.Columns {
			commented = commented || t.Columns[i].Comment != ""
			t.Columns[i].Comment = ""
		}
		if commented {
			warn = append(warn, "SQLite cannot store comments, so the table and column comments are ignored.")
		}
	}

	pkCols := map[string]bool{}
	if t.PrimaryKey != nil {
		for _, c := range t.PrimaryKey.Columns {
			pkCols[c] = true
		}
	}
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Native == "" {
			n, err := nativeType(d, *c)
			if err != nil {
				return t, nil, err
			}
			c.Native = n
		}
		if pkCols[c.Name] {
			c.NotNull = true
		}
		if c.Identity && d == domain.DialectSQLite {
			if t.PrimaryKey == nil || len(t.PrimaryKey.Columns) != 1 || t.PrimaryKey.Columns[0] != c.Name {
				return t, nil, errs.New(errs.InvalidArgument, "In SQLite an auto-increment column must be the whole primary key.").WithDetail("field: columns.identity")
			}
			c.Native = "INTEGER"
		}
	}

	if mysqlFamily(d) { // a unique constraint and a unique index are the same thing there
		kept := t.Indexes[:0:0]
		for _, ix := range t.Indexes {
			if ix.Unique && ix.Raw == "" {
				t.Uniques = append(t.Uniques, Unique{Name: ix.Name, Columns: ix.Columns, auto: ix.Name == ""})
				continue
			}
			kept = append(kept, ix)
		}
		t.Indexes = kept
	}
	for i := range t.Uniques {
		if u := &t.Uniques[i]; u.Name == "" {
			u.Name, u.auto = autoName("uq", t.Name, u.Columns...), true
		}
	}
	for i := range t.Indexes {
		if x := &t.Indexes[i]; x.Name == "" {
			x.Name, x.auto = autoName("ix", t.Name, x.Columns...), true
		}
	}
	for i := range t.Checks {
		if c := &t.Checks[i]; c.Name == "" {
			c.Name, c.auto = autoName("ck", t.Name, canonExpr(c.Expr)), true
		}
	}
	for i := range t.ForeignKeys {
		f := &t.ForeignKeys[i]
		f.RefColumns = slices.Clone(f.RefColumns)
		if f.Name == "" {
			f.Name, f.auto = autoName("fk", t.Name, f.Columns...), true
		}
		f.OnDelete, f.OnUpdate = upperAction(f.OnDelete), upperAction(f.OnUpdate)
		if f.RefSchema == schema || d == domain.DialectSQLite {
			f.RefSchema = ""
		}
	}
	return t, warn, nil
}

// normalizeActual puts a table read from the server in the same shape normalize gives a wanted one.
func normalizeActual(d domain.Dialect, schema string, t Table) Table {
	t.Columns = slices.Clone(t.Columns)
	pk := map[string]bool{}
	if t.PrimaryKey != nil {
		for _, c := range t.PrimaryKey.Columns {
			pk[c] = true
		}
	}
	for i := range t.Columns {
		if pk[t.Columns[i].Name] {
			t.Columns[i].NotNull = true
		}
	}
	t.ForeignKeys = slices.Clone(t.ForeignKeys)
	for i := range t.ForeignKeys {
		f := &t.ForeignKeys[i]
		f.OnDelete, f.OnUpdate = upperAction(f.OnDelete), upperAction(f.OnUpdate)
		if f.RefSchema == schema || d == domain.DialectSQLite {
			f.RefSchema = ""
		}
	}
	return t
}

var (
	reLiteral  = regexp.MustCompile(`(?i)^(-?[0-9][0-9.]*([eE][-+]?[0-9]+)?|'([^']|'')*'|null|true|false|current_(timestamp|date|time)(\([0-9]*\))?)$`)
	reTemporal = regexp.MustCompile(`(?i)^(timestamp)`)
)

// defaultSQL writes a default clause value. MySQL and SQLite want an expression in parentheses; a literal stays bare.
func defaultSQL(d domain.Dialect, s string) string {
	s = strings.TrimSpace(s)
	if d == domain.DialectPostgres || reLiteral.MatchString(s) || len(s) > 1 && s[0] == '(' && s[len(s)-1] == ')' && balanced(s[1:len(s)-1]) {
		return s
	}
	return "(" + s + ")"
}

// colSQL writes one column definition.
func colSQL(d domain.Dialect, c Column, inlinePK bool) string {
	var b strings.Builder
	b.WriteString(quoteIdent(d, c.Name) + " " + c.Native)
	switch d {
	case domain.DialectPostgres:
		if c.Identity {
			b.WriteString(" GENERATED BY DEFAULT AS IDENTITY")
		}
		if c.NotNull {
			b.WriteString(" NOT NULL")
		}
		if c.Default != "" {
			b.WriteString(" DEFAULT " + defaultSQL(d, c.Default))
		}
	case domain.DialectSQLite:
		if inlinePK {
			b.WriteString(" PRIMARY KEY AUTOINCREMENT")
		}
		if c.NotNull {
			b.WriteString(" NOT NULL")
		}
		if c.Default != "" {
			b.WriteString(" DEFAULT " + defaultSQL(d, c.Default))
		}
	default:
		if c.NotNull {
			b.WriteString(" NOT NULL")
		} else if reTemporal.MatchString(c.Native) {
			b.WriteString(" NULL") // without it an older server gives the first TIMESTAMP column a default and ON UPDATE
		}
		if c.Default != "" {
			b.WriteString(" DEFAULT " + defaultSQL(d, c.Default))
		}
		if c.Identity {
			b.WriteString(" AUTO_INCREMENT")
		}
		if c.Comment != "" {
			b.WriteString(" COMMENT " + quoteString(d, c.Comment))
		}
	}
	return b.String()
}

func refTable(d domain.Dialect, schema string, f ForeignKey) string {
	if d == domain.DialectSQLite {
		return quoteIdent(d, f.RefTable)
	}
	if f.RefSchema != "" {
		schema = f.RefSchema
	}
	return qualified(d, schema, f.RefTable)
}

func fkSQL(d domain.Dialect, schema string, f ForeignKey) string {
	s := "CONSTRAINT " + quoteIdent(d, f.Name) + " FOREIGN KEY (" + quoteList(d, f.Columns) + ") REFERENCES " +
		refTable(d, schema, f) + " (" + quoteList(d, f.RefColumns) + ")"
	if a := upperAction(f.OnDelete); a != "NO ACTION" {
		s += " ON DELETE " + a
	}
	if a := upperAction(f.OnUpdate); a != "NO ACTION" {
		s += " ON UPDATE " + a
	}
	return s
}

func pkSQL(d domain.Dialect, p PrimaryKey) string {
	s := "PRIMARY KEY (" + quoteList(d, p.Columns) + ")"
	if d == domain.DialectPostgres && p.Name != "" {
		return "CONSTRAINT " + quoteIdent(d, p.Name) + " " + s
	}
	return s
}

func uniqueSQL(d domain.Dialect, u Unique) string {
	return "CONSTRAINT " + quoteIdent(d, u.Name) + " UNIQUE (" + quoteList(d, u.Columns) + ")"
}

func checkSQL(d domain.Dialect, c Check) string {
	return "CONSTRAINT " + quoteIdent(d, c.Name) + " CHECK (" + c.Expr + ")"
}

func indexSQL(d domain.Dialect, schema, table string, x Index) string {
	s := "CREATE "
	if x.Unique {
		s += "UNIQUE "
	}
	s += "INDEX " + quoteIdent(d, x.Name)
	switch d {
	case domain.DialectSQLite:
		s = strings.Replace(s, "INDEX "+quoteIdent(d, x.Name), "INDEX "+qualified(d, schema, x.Name), 1)
		return s + " ON " + quoteIdent(d, table) + " (" + quoteList(d, x.Columns) + ")"
	case domain.DialectPostgres:
		s += " ON " + qualified(d, schema, table)
		if x.Method != "" && !strings.EqualFold(x.Method, "btree") {
			s += " USING " + x.Method
		}
		return s + " (" + quoteList(d, x.Columns) + ")"
	}
	return s + " ON " + qualified(d, schema, table) + " (" + quoteList(d, x.Columns) + ")"
}

func tableOptionsSQL(d domain.Dialect, t Table) string {
	if !mysqlFamily(d) {
		return ""
	}
	var parts []string
	if t.Engine != "" {
		parts = append(parts, "ENGINE="+t.Engine)
	}
	if t.Charset != "" {
		parts = append(parts, "DEFAULT CHARSET="+t.Charset)
	}
	if t.Collation != "" {
		parts = append(parts, "COLLATE="+t.Collation)
	}
	if t.Comment != "" {
		parts = append(parts, "COMMENT="+quoteString(d, t.Comment))
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// identPart accepts the values that go into table options unquoted, so they cannot carry SQL.
var reWord = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func checkOptionWords(t Table) error {
	for _, w := range []string{t.Engine, t.Charset, t.Collation} {
		if w != "" && !reWord.MatchString(w) {
			return errs.Newf(errs.InvalidArgument, "%q is not a valid engine, charset or collation name.", w).WithDetail("field: engine")
		}
	}
	return nil
}

// createSteps renders CREATE TABLE and everything that goes with it.
func createSteps(d domain.Dialect, schema string, t Table, ifNotExists bool) []Step {
	var lines []string
	inlinePK := false
	for _, c := range t.Columns {
		inline := d == domain.DialectSQLite && c.Identity
		inlinePK = inlinePK || inline
		lines = append(lines, colSQL(d, c, inline))
	}
	if t.PrimaryKey != nil && !inlinePK {
		lines = append(lines, pkSQL(d, *t.PrimaryKey))
	}
	for _, u := range t.Uniques {
		lines = append(lines, uniqueSQL(d, u))
	}
	for _, c := range t.Checks {
		lines = append(lines, checkSQL(d, c))
	}
	for _, f := range t.ForeignKeys {
		lines = append(lines, fkSQL(d, schema, f))
	}
	head := "CREATE TABLE "
	if ifNotExists {
		head += "IF NOT EXISTS "
	}
	steps := []Step{{
		SQL:     head + qualified(d, schema, t.Name) + " (\n  " + strings.Join(lines, ",\n  ") + "\n)" + tableOptionsSQL(d, t),
		Purpose: "Create the table " + t.Name + ".",
	}}
	for _, x := range t.Indexes {
		if x.Raw == "" {
			steps = append(steps, Step{SQL: indexSQL(d, schema, t.Name, x), Purpose: "Create the index " + x.Name + "."})
		}
	}
	if d == domain.DialectPostgres {
		if t.Comment != "" {
			steps = append(steps, Step{SQL: "COMMENT ON TABLE " + qualified(d, schema, t.Name) + " IS " + quoteString(d, t.Comment), Purpose: "Set the table comment."})
		}
		for _, c := range t.Columns {
			if c.Comment != "" {
				steps = append(steps, Step{SQL: "COMMENT ON COLUMN " + qualified(d, schema, t.Name) + "." + quoteIdent(d, c.Name) + " IS " + quoteString(d, c.Comment),
					Purpose: "Set the comment of column " + c.Name + "."})
			}
		}
	}
	return steps
}
