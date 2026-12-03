package dataedit

import (
	"context"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Column is one column of the edited table.
type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Default  string `json:"default,omitempty"`
	// Identity columns are filled by the server when omitted; Always means a value may never be given.
	Identity bool `json:"identity,omitempty"`
	// Generated columns are computed by the server and cannot be written.
	Generated bool `json:"generated,omitempty"`
	Always    bool `json:"always,omitempty"`
}

// Writable reports whether a value can be set on the column.
func (c Column) Writable() bool { return !c.Generated && !c.Always }

// TableInfo is what the editor needs to know about a table: columns and the keys that identify one row.
type TableInfo struct {
	Ref        domain.ObjectRef `json:"ref"`
	Columns    []Column         `json:"columns"`
	PrimaryKey []string         `json:"primaryKey"`
	// UniqueKeys are unique indexes over NOT NULL columns only (a nullable column lets two rows look alike).
	UniqueKeys [][]string `json:"uniqueKeys"`
}

func (t TableInfo) column(name string) (Column, bool) {
	for _, c := range t.Columns {
		if c.Name == name {
			return c, true
		}
	}
	return Column{}, false
}

// BestKey returns the primary key, else the first unique key; nil when the table has none.
func (t TableInfo) BestKey() []string {
	if len(t.PrimaryKey) > 0 {
		return t.PrimaryKey
	}
	if len(t.UniqueKeys) > 0 {
		return t.UniqueKeys[0]
	}
	return nil
}

// IsUnique reports whether cols are exactly (as a set) the primary key or a unique key, or contain one.
func (t TableInfo) IsUnique(cols []string) bool {
	have := map[string]bool{}
	for _, c := range cols {
		have[c] = true
	}
	covers := func(key []string) bool {
		if len(key) == 0 {
			return false
		}
		for _, k := range key {
			if !have[k] {
				return false
			}
		}
		return true
	}
	if covers(t.PrimaryKey) {
		return true
	}
	for _, k := range t.UniqueKeys {
		if covers(k) {
			return true
		}
	}
	return false
}

// collect runs a read statement and returns every row.
func collect(ctx context.Context, sess driver.Session, sql string, args ...domain.Cell) ([]domain.Row, error) {
	cur, err := sess.Query(ctx, driver.Statement{SQL: sql, Args: args})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var out []domain.Row
	for {
		rows, done, err := cur.Next(500)
		out = append(out, rows...)
		if err != nil {
			return nil, err
		}
		if done {
			return out, nil
		}
	}
}

func notEditable(ref domain.ObjectRef, why string) error {
	return errs.Newf(errs.NotSupported, "%s cannot be edited: %s.", ref.Name, why).
		WithHint("Only base tables can be edited.")
}

// Describe reads the columns and keys of a table through the session. An empty ref.Schema means the session's
// default schema. A view, or a table that does not exist, is refused.
func Describe(ctx context.Context, sess driver.Session, d domain.Dialect, ref domain.ObjectRef) (TableInfo, error) {
	if !supported(d) {
		return TableInfo{}, unsupported(d)
	}
	if ref.Name == "" {
		return TableInfo{}, errs.New(errs.InvalidArgument, "The table needs a name.").WithDetail("field: table")
	}
	var info TableInfo
	var err error
	switch d {
	case domain.DialectPostgres:
		info, err = describePG(ctx, sess, ref)
	case domain.DialectSQLite:
		info, err = describeSQLite(ctx, sess, ref)
	default:
		info, err = describeMySQL(ctx, sess, ref)
	}
	if err != nil {
		return TableInfo{}, err
	}
	if len(info.Columns) == 0 {
		return TableInfo{}, errs.Newf(errs.NotFound, "There is no table %s.", QuoteTable(d, ref)).
			WithHint("Check the name, the schema and the database.")
	}
	return info, nil
}

func str(c domain.Cell) string { return c.String() }

func describePG(ctx context.Context, sess driver.Session, ref domain.ObjectRef) (TableInfo, error) {
	qualified := QuoteTable(domain.DialectPostgres, ref)
	rels, err := collect(ctx, sess, `SELECT c.oid::bigint, n.nspname, c.relname, c.relkind::text FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.oid = to_regclass($1)`, domain.Text(qualified))
	if err != nil {
		return TableInfo{}, err
	}
	if len(rels) == 0 {
		return TableInfo{}, nil
	}
	oid, schema, name, kind := rels[0][0], str(rels[0][1]), str(rels[0][2]), str(rels[0][3])
	if kind != "r" && kind != "p" {
		return TableInfo{}, notEditable(ref, "it is not a base table")
	}
	info := TableInfo{Ref: domain.ObjectRef{Catalog: ref.Catalog, Schema: schema, Name: name, Kind: domain.KindTable}}
	cols, err := collect(ctx, sess, `SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
			COALESCE(pg_get_expr(d.adbin, d.adrelid), ''), a.attidentity::text, a.attgenerated::text
		FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = $1::bigint::oid AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, oid)
	if err != nil {
		return TableInfo{}, err
	}
	for _, r := range cols {
		ident, gen := str(r[4]), str(r[5])
		c := Column{Name: str(r[0]), Type: str(r[1]), Nullable: r[2].Bool, Default: str(r[3]),
			Identity: ident != "", Always: ident == "a", Generated: gen != ""}
		if strings.HasPrefix(c.Default, "nextval(") {
			c.Identity = true // serial: the server fills it, a value may still be given
		}
		info.Columns = append(info.Columns, c)
	}
	keys, err := collect(ctx, sess, `SELECT i.indisprimary,
			(SELECT string_agg(a.attname, chr(31) ORDER BY k.ord) FROM unnest(i.indkey) WITH ORDINALITY k(attnum, ord)
			 JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum),
			(SELECT bool_and(a.attnotnull) FROM unnest(i.indkey) k(attnum) JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum)
		FROM pg_index i WHERE i.indrelid = $1::bigint::oid AND i.indisunique AND i.indisvalid AND i.indpred IS NULL
		AND i.indexprs IS NULL AND 0 <> ALL (i.indkey::int2[]) ORDER BY i.indisprimary DESC, i.indexrelid`, oid)
	if err != nil {
		return TableInfo{}, err
	}
	for _, r := range keys {
		cols := strings.Split(str(r[1]), "\x1f")
		switch {
		case r[0].Bool:
			info.PrimaryKey = cols
		case r[2].Bool:
			info.UniqueKeys = append(info.UniqueKeys, cols)
		}
	}
	return info, nil
}

func describeMySQL(ctx context.Context, sess driver.Session, ref domain.ObjectRef) (TableInfo, error) {
	schema := domain.Text(ref.Schema)
	where := `TABLE_SCHEMA = COALESCE(NULLIF(?, ''), DATABASE()) AND TABLE_NAME = ?`
	tabs, err := collect(ctx, sess, `SELECT TABLE_SCHEMA, TABLE_TYPE FROM information_schema.TABLES WHERE `+where, schema, domain.Text(ref.Name))
	if err != nil {
		return TableInfo{}, err
	}
	if len(tabs) == 0 {
		return TableInfo{}, nil
	}
	if t := str(tabs[0][1]); t != "BASE TABLE" && t != "SYSTEM VERSIONED" {
		return TableInfo{}, notEditable(ref, "it is not a base table")
	}
	info := TableInfo{Ref: domain.ObjectRef{Catalog: ref.Catalog, Schema: str(tabs[0][0]), Name: ref.Name, Kind: domain.KindTable}}
	cols, err := collect(ctx, sess, `SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, EXTRA
		FROM information_schema.COLUMNS WHERE `+where+` ORDER BY ORDINAL_POSITION`, schema, domain.Text(ref.Name))
	if err != nil {
		return TableInfo{}, err
	}
	for _, r := range cols {
		extra := strings.ToLower(str(r[4]))
		def := ""
		if r[3].Kind != domain.CellNull && str(r[3]) != "NULL" { // MariaDB writes "NULL" for no default
			def = str(r[3])
		}
		info.Columns = append(info.Columns, Column{Name: str(r[0]), Type: strings.ToLower(str(r[1])), Nullable: str(r[2]) == "YES", Default: def,
			Identity: strings.Contains(extra, "auto_increment"), Generated: strings.Contains(extra, "generated") && !strings.Contains(extra, "default_generated")})
	}
	nn := map[string]bool{}
	for _, c := range info.Columns {
		nn[c.Name] = !c.Nullable
	}
	idx, err := collect(ctx, sess, `SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME, SUB_PART FROM information_schema.STATISTICS
		WHERE `+where+` AND NON_UNIQUE = 0 ORDER BY INDEX_NAME, SEQ_IN_INDEX`, schema, domain.Text(ref.Name))
	if err != nil {
		return TableInfo{}, err
	}
	type key struct {
		cols    []string
		partial bool
	}
	byName := map[string]*key{}
	var order []string
	for _, r := range idx {
		n := str(r[0])
		k := byName[n]
		if k == nil {
			k = &key{}
			byName[n] = k
			order = append(order, n)
		}
		if r[2].Kind == domain.CellNull || r[3].Kind != domain.CellNull {
			k.partial = true // a functional or prefix index does not identify a row by its whole value
			continue
		}
		k.cols = append(k.cols, str(r[2]))
	}
	for _, n := range order {
		k := byName[n]
		if k.partial || len(k.cols) == 0 {
			continue
		}
		if n == "PRIMARY" {
			info.PrimaryKey = k.cols
			continue
		}
		ok := true
		for _, c := range k.cols {
			ok = ok && nn[c]
		}
		if ok {
			info.UniqueKeys = append(info.UniqueKeys, k.cols)
		}
	}
	return info, nil
}

func describeSQLite(ctx context.Context, sess driver.Session, ref domain.ObjectRef) (TableInfo, error) {
	schema := ref.Schema
	if schema == "" {
		schema = "main"
	}
	q := QuoteIdent(domain.DialectSQLite, schema)
	tabs, err := collect(ctx, sess, `SELECT type FROM `+q+`.sqlite_master WHERE name = ? COLLATE NOCASE AND type IN ('table','view')`, domain.Text(ref.Name))
	if err != nil {
		return TableInfo{}, err
	}
	if len(tabs) == 0 {
		return TableInfo{}, nil
	}
	if str(tabs[0][0]) != "table" {
		return TableInfo{}, notEditable(ref, "it is not a base table")
	}
	info := TableInfo{Ref: domain.ObjectRef{Catalog: ref.Catalog, Schema: ref.Schema, Name: ref.Name, Kind: domain.KindTable}}
	cols, err := collect(ctx, sess, `PRAGMA `+q+`.table_xinfo(`+QuoteIdent(domain.DialectSQLite, ref.Name)+`)`)
	if err != nil {
		return TableInfo{}, err
	}
	type pk struct {
		pos  int
		name string
	}
	var pks []pk
	nn := map[string]bool{}
	for _, r := range cols {
		name, typ := str(r[1]), str(r[2])
		hidden := int(r[6].Int)
		if hidden == 1 { // a virtual-table column
			continue
		}
		c := Column{Name: name, Type: typ, Nullable: r[3].Int == 0, Generated: hidden == 2 || hidden == 3}
		if r[4].Kind != domain.CellNull {
			c.Default = str(r[4])
		}
		if p := int(r[5].Int); p > 0 {
			pks = append(pks, pk{p, name})
			c.Nullable = false // SQLite lets a primary key hold NULL unless NOT NULL is said; a key here never matches NULL
		}
		nn[name] = !c.Nullable || r[3].Int == 1
		info.Columns = append(info.Columns, c)
	}
	for i := range pks { // order by position in the key
		for j := i + 1; j < len(pks); j++ {
			if pks[j].pos < pks[i].pos {
				pks[i], pks[j] = pks[j], pks[i]
			}
		}
	}
	for _, p := range pks {
		info.PrimaryKey = append(info.PrimaryKey, p.name)
	}
	if len(pks) == 1 {
		for i, c := range info.Columns { // INTEGER PRIMARY KEY is the rowid: the server fills it
			if c.Name == pks[0].name && strings.EqualFold(c.Type, "INTEGER") {
				info.Columns[i].Identity = true
			}
		}
	}
	list, err := collect(ctx, sess, `PRAGMA `+q+`.index_list(`+QuoteIdent(domain.DialectSQLite, ref.Name)+`)`)
	if err != nil {
		return TableInfo{}, err
	}
	for _, r := range list {
		if r[2].Int != 1 || str(r[3]) == "pk" || r[4].Int == 1 { // unique, not the primary key, not partial
			continue
		}
		ic, err := collect(ctx, sess, `PRAGMA `+q+`.index_info(`+QuoteIdent(domain.DialectSQLite, str(r[1]))+`)`)
		if err != nil {
			return TableInfo{}, err
		}
		var cols []string
		ok := true
		for _, c := range ic {
			if c[2].Kind == domain.CellNull {
				ok = false // an expression
				break
			}
			cols = append(cols, str(c[2]))
			ok = ok && nn[str(c[2])]
		}
		if ok && len(cols) > 0 {
			info.UniqueKeys = append(info.UniqueKeys, cols)
		}
	}
	return info, nil
}

// itoa avoids importing strconv in every file.
func itoa(n int) string { return strconv.Itoa(n) }
