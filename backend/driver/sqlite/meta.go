package sqlite

import (
	"context"
	"database/sql"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

type meta struct{ s *session }

// Catalogs: a SQLite connection is one file, so the one catalog is its path.
// Opening a session with that path as the database gives the same file back.
func (m meta) Catalogs(context.Context) ([]domain.Catalog, error) {
	return []domain.Catalog{{Name: m.s.path}}, nil
}

// Schemas are the attached databases: "main", "temp" (system) and any ATTACHed file.
func (m meta) Schemas(ctx context.Context) ([]domain.Schema, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	rows, err := m.s.conn.QueryContext(ctx, `SELECT name FROM pragma_database_list ORDER BY seq`)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Schema{}
	for rows.Next() {
		var sc domain.Schema
		if err := rows.Scan(&sc.Name); err != nil {
			return nil, mapErr(err, false)
		}
		sc.System = sc.Name == "temp"
		out = append(out, sc)
	}
	return out, mapErr(rows.Err(), false)
}

func (m meta) Objects(ctx context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	if !kind.Valid() {
		return nil, errs.Newf(errs.NotSupported, "SQLite cannot list objects of kind %q.", kind)
	}
	if schema == "" {
		schema = "main"
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var query string
	switch kind {
	case domain.KindTable, domain.KindView:
		listed := string(kind)
		// Virtual tables list as "virtual"; their shadow tables ("shadow") and SQLite's own tables are internal.
		query = `SELECT name, '' FROM pragma_table_list WHERE schema = ? AND (type = '` + listed + `' OR ('` + listed + `' = 'table' AND type = 'virtual'))
			AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`
	case domain.KindTrigger, domain.KindIndex:
		// Indexes SQLite makes for a UNIQUE or PRIMARY KEY constraint have no SQL and no name of their own.
		query = `SELECT name, tbl_name FROM ` + qi(schema) + `.sqlite_master WHERE type = '` + string(kind) + `' AND sql IS NOT NULL ORDER BY tbl_name, name`
	default:
		return []domain.ObjectRef{}, nil // no sequences, routines, materialized views or types in SQLite
	}
	var args []any
	if kind == domain.KindTable || kind == domain.KindView {
		args = []any{schema}
	}
	rows, err := m.s.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ObjectRef{}
	for rows.Next() {
		ref := domain.ObjectRef{Catalog: m.s.path, Schema: schema, Kind: kind}
		if err := rows.Scan(&ref.Name, &ref.Table); err != nil {
			return nil, mapErr(err, false)
		}
		out = append(out, ref)
	}
	return out, mapErr(rows.Err(), false)
}

func qi(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (m meta) Table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	if ref.Schema == "" {
		ref.Schema = "main"
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	return m.table(ctx, ref)
}

// table reads one table or view. The caller holds the session lock.
func (m meta) table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	// hidden: 0 normal, 1 hidden column of a virtual table, 2 virtual generated, 3 stored generated.
	rows, err := m.s.conn.QueryContext(ctx, `
		SELECT cid, name, type, "notnull", dflt_value, pk, hidden FROM pragma_table_xinfo(?, ?)
		WHERE hidden <> 1 ORDER BY cid`, ref.Name, ref.Schema)
	if err != nil {
		return domain.TableDetail{}, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	detail := domain.TableDetail{Ref: ref}
	pk := map[int]string{} // position in the key -> column
	generated := map[string]bool{}
	for rows.Next() {
		var c domain.ColumnInfo
		var cid, notNull, pkPos, hidden int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &c.Name, &c.TypeName, &notNull, &dflt, &pkPos, &hidden); err != nil {
			return domain.TableDetail{}, mapErr(err, false)
		}
		c.Position, c.Nullable, c.Default, c.TypeName = cid+1, notNull == 0, dflt.String, strings.ToLower(c.TypeName)
		if hidden >= 2 {
			c.Generated = &domain.Generated{Stored: hidden == 3}
			generated[c.Name] = true
		}
		detail.Columns = append(detail.Columns, c)
		if pkPos > 0 {
			pk[pkPos] = c.Name
		}
	}
	if err := rows.Err(); err != nil {
		return domain.TableDetail{}, mapErr(err, false)
	}
	_ = rows.Close()
	if len(detail.Columns) == 0 {
		return domain.TableDetail{}, errs.Newf(errs.NotFound, "Table %q does not exist in %q.", ref.Name, ref.Schema)
	}
	for i := 1; i <= len(pk); i++ {
		detail.PrimaryKey = append(detail.PrimaryKey, pk[i])
	}

	var kind, createSQL string
	var withoutRowid int
	err = m.s.conn.QueryRowContext(ctx, `SELECT t.type, t.wr, COALESCE(s.sql, '') FROM pragma_table_list t
		LEFT JOIN `+qi(ref.Schema)+`.sqlite_master s ON s.name = t.name AND s.type IN ('table', 'view')
		WHERE t.schema = ? AND t.name = ?`, ref.Schema, ref.Name).Scan(&kind, &withoutRowid, &createSQL)
	if err != nil {
		return domain.TableDetail{}, mapErr(err, false)
	}
	detail.Ref.Kind = domain.KindTable
	if kind == "view" {
		detail.Ref.Kind = domain.KindView
	}
	// A single INTEGER PRIMARY KEY is an alias of the rowid, so SQLite numbers it by itself.
	if len(detail.PrimaryKey) == 1 && withoutRowid == 0 && detail.Ref.Kind == domain.KindTable {
		for i, c := range detail.Columns {
			if c.Name == detail.PrimaryKey[0] && c.TypeName == "integer" {
				detail.Columns[i].AutoIncrement = true
			}
		}
	}
	defs := splitTopLevel(tableBody(createSQL))
	for i, c := range detail.Columns {
		if generated[c.Name] {
			detail.Columns[i].Generated.Expression = generatedExpr(defs, c.Name)
		}
	}
	for _, ck := range checksOf(defs) {
		detail.Checks = append(detail.Checks, domain.CheckConstraint{Name: ck.Name, Expression: ck.Expression})
	}

	if detail.Ref.Kind == domain.KindTable {
		if err := m.indexes(ctx, &detail); err != nil {
			return domain.TableDetail{}, err
		}
		if err := m.foreignKeys(ctx, &detail); err != nil {
			return domain.TableDetail{}, err
		}
	}
	detail.Normalize()
	return detail, nil
}

// indexes fills Indexes and Uniques from pragma_index_list, and the partial and expression parts from the CREATE INDEX text.
func (m meta) indexes(ctx context.Context, d *domain.TableDetail) error {
	type listed struct {
		name, origin string
		unique       bool
		partial      bool
	}
	var ls []listed
	rows, err := m.s.conn.QueryContext(ctx, `SELECT name, "unique", origin, partial FROM pragma_index_list(?, ?) ORDER BY seq DESC`, d.Ref.Name, d.Ref.Schema)
	if err != nil {
		return mapErr(err, false)
	}
	for rows.Next() {
		var l listed
		var u, p int
		if err := rows.Scan(&l.name, &u, &l.origin, &p); err != nil {
			_ = rows.Close()
			return mapErr(err, false)
		}
		l.unique, l.partial = u == 1, p == 1
		ls = append(ls, l)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return mapErr(err, false)
	}
	for _, l := range ls {
		ix := domain.IndexInfo{Name: l.name, Unique: l.unique, Primary: l.origin == "pk"}
		var sqlText string
		if l.origin == "c" {
			if err := m.s.conn.QueryRowContext(ctx, `SELECT COALESCE(sql, '') FROM `+qi(d.Ref.Schema)+`.sqlite_master WHERE type = 'index' AND name = ?`, l.name).Scan(&sqlText); err != nil {
				return mapErr(err, false)
			}
		}
		exprs := splitTopLevel(indexBody(sqlText))
		cols, err := m.s.conn.QueryContext(ctx, `SELECT seqno, name FROM pragma_index_xinfo(?, ?) WHERE "key" = 1 ORDER BY seqno`, l.name, d.Ref.Schema)
		if err != nil {
			return mapErr(err, false)
		}
		for cols.Next() {
			var seq int
			var name sql.NullString
			if err := cols.Scan(&seq, &name); err != nil {
				_ = cols.Close()
				return mapErr(err, false)
			}
			switch {
			case name.Valid:
				ix.Columns = append(ix.Columns, name.String)
			case seq < len(exprs): // an expression key part has no column name
				ix.Columns = append(ix.Columns, "("+trimKeyPart(exprs[seq])+")")
			default:
				ix.Columns = append(ix.Columns, "(expression)")
			}
		}
		err = cols.Err()
		_ = cols.Close()
		if err != nil {
			return mapErr(err, false)
		}
		if l.partial {
			ix.Where = whereOf(sqlText)
		}
		d.Indexes = append(d.Indexes, ix)
		if l.origin == "u" {
			name := l.name
			if strings.HasPrefix(name, "sqlite_autoindex_") {
				name = "" // SQLite names it, the user did not
			}
			d.Uniques = append(d.Uniques, domain.UniqueConstraint{Name: name, Columns: ix.Columns})
		}
	}
	return nil
}

func (m meta) foreignKeys(ctx context.Context, d *domain.TableDetail) error {
	rows, err := m.s.conn.QueryContext(ctx, `SELECT id, "table", "from", COALESCE("to", ''), on_update, on_delete FROM pragma_foreign_key_list(?, ?) ORDER BY id, seq`, d.Ref.Name, d.Ref.Schema)
	if err != nil {
		return mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	lastID := -1
	for rows.Next() {
		var id int
		var table, from, to, upd, del string
		if err := rows.Scan(&id, &table, &from, &to, &upd, &del); err != nil {
			return mapErr(err, false)
		}
		if id != lastID {
			lastID = id
			d.ForeignKeys = append(d.ForeignKeys, domain.ForeignKey{RefSchema: d.Ref.Schema, RefTable: table, OnUpdate: upd, OnDelete: del})
		}
		fk := &d.ForeignKeys[len(d.ForeignKeys)-1]
		fk.Columns = append(fk.Columns, from)
		if to != "" {
			fk.RefColumns = append(fk.RefColumns, to)
		}
	}
	if err := rows.Err(); err != nil {
		return mapErr(err, false)
	}
	_ = rows.Close()
	// "REFERENCES t" without columns means the primary key of t.
	for i := range d.ForeignKeys {
		fk := &d.ForeignKeys[i]
		if len(fk.RefColumns) > 0 {
			continue
		}
		keys, err := m.s.conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?) WHERE pk > 0 ORDER BY pk`, fk.RefTable, fk.RefSchema)
		if err != nil {
			return mapErr(err, false)
		}
		for keys.Next() {
			var c string
			if err := keys.Scan(&c); err != nil {
				_ = keys.Close()
				return mapErr(err, false)
			}
			fk.RefColumns = append(fk.RefColumns, c)
		}
		err = keys.Err()
		_ = keys.Close()
		if err != nil {
			return mapErr(err, false)
		}
	}
	return nil
}

// SearchColumns finds columns by name in tables and views.
func (m meta) SearchColumns(ctx context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error) {
	if schema == "" {
		schema = "main"
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	out := []domain.ColumnMatch{}
	rows, err := m.s.conn.QueryContext(ctx, `
		SELECT t.name, t.type, c.name FROM pragma_table_list t, pragma_table_info(t.name, t.schema) c
		WHERE t.schema = ? AND t.type IN ('table', 'view', 'virtual') AND t.name NOT LIKE 'sqlite\_%' ESCAPE '\'
		  AND instr(lower(c.name), lower(?)) > 0 ORDER BY t.name, c.cid LIMIT ?`, schema, text, limit)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		cm := domain.ColumnMatch{Object: domain.ObjectRef{Catalog: m.s.path, Schema: schema}}
		var typ string
		if err := rows.Scan(&cm.Object.Name, &typ, &cm.Column); err != nil {
			return nil, mapErr(err, false)
		}
		cm.Object.Kind = domain.KindTable
		if typ == "view" {
			cm.Object.Kind = domain.KindView
		}
		out = append(out, cm)
	}
	return out, mapErr(rows.Err(), false)
}
