package pg

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

type meta struct{ s *session }

func (m meta) Catalogs(ctx context.Context) ([]domain.Catalog, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	rows, err := m.s.conn.Query(ctx, `SELECT datname FROM pg_database WHERE datallowconn AND NOT datistemplate ORDER BY datname`)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer rows.Close()
	out := []domain.Catalog{}
	for rows.Next() {
		var c domain.Catalog
		if err := rows.Scan(&c.Name); err != nil {
			return nil, mapErr(err, false)
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err(), false)
}

func (m meta) Schemas(ctx context.Context) ([]domain.Schema, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	rows, err := m.s.conn.Query(ctx, `
		SELECT nspname FROM pg_namespace
		WHERE nspname NOT LIKE 'pg\_toast%' AND nspname NOT LIKE 'pg\_temp%'
		ORDER BY nspname`)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer rows.Close()
	out := []domain.Schema{}
	for rows.Next() {
		var s domain.Schema
		if err := rows.Scan(&s.Name); err != nil {
			return nil, mapErr(err, false)
		}
		s.System = s.Name == "information_schema" || strings.HasPrefix(s.Name, "pg_")
		out = append(out, s)
	}
	return out, mapErr(rows.Err(), false)
}

// query runs sql and calls each for every row. The caller holds the session lock.
func (m meta) query(ctx context.Context, sql string, args []any, each func(pgx.Rows) error) error {
	rows, err := m.s.conn.Query(ctx, sql, args...)
	if err != nil {
		return mapErr(err, false)
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return mapErr(err, false)
		}
	}
	return mapErr(rows.Err(), false)
}

func (m meta) Objects(ctx context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	schema, err := m.schemaOrDefault(ctx, schema)
	if err != nil {
		return nil, err
	}
	var sql string
	args := []any{schema}
	switch kind {
	case domain.KindTable, domain.KindView, domain.KindMaterializedView, domain.KindSequence:
		args = append(args, relkinds[kind])
		sql = `SELECT c.relname, '', '' FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND c.relkind::text = ANY($2) ORDER BY c.relname`
	case domain.KindFunction, domain.KindProcedure:
		args = append(args, map[domain.ObjectKind]string{domain.KindFunction: "f", domain.KindProcedure: "p"}[kind])
		// Functions that belong to an extension are not the user's own objects.
		sql = `SELECT p.proname, pg_get_function_identity_arguments(p.oid), '' FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
			WHERE n.nspname = $1 AND p.prokind::text = $2
			AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e')
			ORDER BY p.proname, 2`
	case domain.KindTrigger:
		sql = `SELECT t.tgname, '', c.relname FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND NOT t.tgisinternal ORDER BY c.relname, t.tgname`
	case domain.KindIndex:
		sql = `SELECT ic.relname, '', c.relname FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid
			JOIN pg_class c ON c.oid = i.indrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 ORDER BY c.relname, ic.relname`
	case domain.KindType:
		// Enums, standalone composites, domains and ranges; the row type of a table is not a type of its own.
		sql = `SELECT t.typname, '', '' FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
			WHERE n.nspname = $1 AND (t.typtype IN ('e', 'd', 'r', 'm') OR (t.typtype = 'c' AND EXISTS
				(SELECT 1 FROM pg_class c WHERE c.oid = t.typrelid AND c.relkind = 'c')))
			AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_type'::regclass AND d.objid = t.oid AND d.deptype = 'e')
			ORDER BY t.typname`
	default:
		return nil, errs.Newf(errs.NotSupported, "PostgreSQL cannot list objects of kind %q.", kind)
	}
	out := []domain.ObjectRef{}
	err = m.query(ctx, sql, args, func(r pgx.Rows) error {
		ref := domain.ObjectRef{Schema: schema, Kind: kind}
		if err := r.Scan(&ref.Name, &ref.Args, &ref.Table); err != nil {
			return err
		}
		out = append(out, ref)
		return nil
	})
	return out, err
}

// relkinds lists the pg_class.relkind letters for each relation kind.
var relkinds = map[domain.ObjectKind][]string{
	domain.KindTable:            {"r", "p", "f"}, // table, partitioned table, foreign table
	domain.KindView:             {"v"},
	domain.KindMaterializedView: {"m"},
	domain.KindSequence:         {"S"},
}

func (m meta) Table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	return m.table(ctx, ref)
}

// relation is one row of pg_class.
type relation struct {
	oid     uint32
	kind    string
	comment string
	owner   string
	am      string
	rows    float64
	// partitioned and partition tell the DDL builder how the table is laid out.
	partKey, partBound string
}

// relationOf finds a table, view or materialized view; a missing one is NOT_FOUND.
func (m meta) relationOf(ctx context.Context, schema, name string) (relation, error) {
	var r relation
	// regclass resolves the name and fails with 42P01 (NOT_FOUND) when it does not exist.
	err := m.s.conn.QueryRow(ctx, `
		SELECT c.oid, c.relkind::text, COALESCE(obj_description(c.oid, 'pg_class'), ''), pg_get_userbyid(c.relowner),
		       COALESCE(am.amname, ''), c.reltuples::float8,
		       CASE WHEN c.relkind = 'p' THEN pg_get_partkeydef(c.oid) ELSE '' END,
		       CASE WHEN c.relispartition THEN pg_get_expr(c.relpartbound, c.oid) ELSE '' END
		FROM pg_class c LEFT JOIN pg_am am ON am.oid = c.relam
		WHERE c.oid = (quote_ident($1) || '.' || quote_ident($2))::regclass`, schema, name).
		Scan(&r.oid, &r.kind, &r.comment, &r.owner, &r.am, &r.rows, &r.partKey, &r.partBound)
	if err != nil {
		return relation{}, mapErr(err, false)
	}
	return r, nil
}

// table reads one table or view. The caller holds the session lock.
func (m meta) table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	schema, err := m.schemaOrDefault(ctx, ref.Schema)
	if err != nil {
		return domain.TableDetail{}, err
	}
	ref.Schema = schema
	rel, err := m.relationOf(ctx, schema, ref.Name)
	if err != nil {
		return domain.TableDetail{}, err
	}
	switch rel.kind {
	case "v":
		ref.Kind = domain.KindView
	case "m":
		ref.Kind = domain.KindMaterializedView
	case "S", "i", "I", "c", "t":
		return domain.TableDetail{}, errs.Newf(errs.NotFound, "%q is not a table or a view.", ref.Name)
	default:
		ref.Kind = domain.KindTable
	}
	d := domain.TableDetail{Ref: ref, Comment: rel.comment, Owner: rel.owner}
	if rel.kind == "r" || rel.kind == "m" {
		d.Engine = rel.am // the table access method: heap
	}

	// The column default of a generated column is its expression, so it is split out below.
	err = m.query(ctx, `
		SELECT a.attnum, a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		       COALESCE(pg_get_expr(d.adbin, d.adrelid), ''), COALESCE(col_description(a.attrelid, a.attnum), ''),
		       a.attidentity::text, a.attgenerated::text
		FROM pg_attribute a
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, []any{rel.oid}, func(r pgx.Rows) error {
		var c domain.ColumnInfo
		var identity, generated string
		if err := r.Scan(&c.Position, &c.Name, &c.TypeName, &c.Nullable, &c.Default, &c.Comment, &identity, &generated); err != nil {
			return err
		}
		switch identity {
		case "a":
			c.Identity, c.AutoIncrement = "always", true
		case "d":
			c.Identity, c.AutoIncrement = "by default", true
		}
		if generated != "" {
			c.Generated, c.Default = &domain.Generated{Expression: c.Default, Stored: generated == "s"}, ""
		} else if strings.HasPrefix(c.Default, "nextval(") {
			c.AutoIncrement = true // serial
		}
		d.Columns = append(d.Columns, c)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	// Indexes. Key columns come first in the index; with INCLUDE the rest follow. A plain column
	// is its name, an expression is its text.
	err = m.query(ctx, `
		SELECT ic.relname, i.indisunique, i.indisprimary, am.amname, COALESCE(pg_get_expr(i.indpred, i.indrelid, true), ''),
		       ARRAY(SELECT CASE WHEN i.indkey[k - 1] = 0 THEN pg_get_indexdef(i.indexrelid, k, true)
		                    ELSE (SELECT attname FROM pg_attribute WHERE attrelid = i.indrelid AND attnum = i.indkey[k - 1]) END
		             FROM generate_series(1, i.indnkeyatts::int) k ORDER BY k),
		       ARRAY(SELECT (SELECT attname FROM pg_attribute WHERE attrelid = i.indrelid AND attnum = i.indkey[k - 1])
		             FROM generate_series(i.indnkeyatts::int + 1, i.indnatts::int) k ORDER BY k)
		FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid JOIN pg_am am ON am.oid = ic.relam
		WHERE i.indrelid = $1 ORDER BY i.indisprimary DESC, ic.relname`, []any{rel.oid}, func(r pgx.Rows) error {
		var ix domain.IndexInfo
		if err := r.Scan(&ix.Name, &ix.Unique, &ix.Primary, &ix.Method, &ix.Where, &ix.Columns, &ix.Include); err != nil {
			return err
		}
		if len(ix.Include) == 0 {
			ix.Include = nil
		}
		d.Indexes = append(d.Indexes, ix)
		if ix.Primary {
			d.PrimaryKey = ix.Columns
		}
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	err = m.query(ctx, `
		SELECT con.conname,
		       ARRAY(SELECT a.attname FROM unnest(con.conkey) WITH ORDINALITY k(n, o)
		             JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.n ORDER BY k.o),
		       rn.nspname, rc.relname,
		       ARRAY(SELECT a.attname FROM unnest(con.confkey) WITH ORDINALITY k(n, o)
		             JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.n ORDER BY k.o),
		       con.confupdtype::text, con.confdeltype::text, con.condeferrable, con.condeferred
		FROM pg_constraint con JOIN pg_class rc ON rc.oid = con.confrelid JOIN pg_namespace rn ON rn.oid = rc.relnamespace
		WHERE con.conrelid = $1 AND con.contype = 'f' ORDER BY con.conname`, []any{rel.oid}, func(r pgx.Rows) error {
		var fk domain.ForeignKey
		var upd, del string
		if err := r.Scan(&fk.Name, &fk.Columns, &fk.RefSchema, &fk.RefTable, &fk.RefColumns, &upd, &del, &fk.Deferrable, &fk.InitiallyDeferred); err != nil {
			return err
		}
		fk.OnUpdate, fk.OnDelete = fkAction(upd), fkAction(del)
		d.ForeignKeys = append(d.ForeignKeys, fk)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	err = m.query(ctx, `
		SELECT con.conname, con.contype::text,
		       ARRAY(SELECT a.attname FROM unnest(con.conkey) WITH ORDINALITY k(n, o)
		             JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.n ORDER BY k.o),
		       pg_get_constraintdef(con.oid, true)
		FROM pg_constraint con WHERE con.conrelid = $1 AND con.contype IN ('u', 'c') ORDER BY con.conname`, []any{rel.oid}, func(r pgx.Rows) error {
		var name, typ, def string
		var cols []string
		if err := r.Scan(&name, &typ, &cols, &def); err != nil {
			return err
		}
		if typ == "u" {
			d.Uniques = append(d.Uniques, domain.UniqueConstraint{Name: name, Columns: cols})
		} else {
			d.Checks = append(d.Checks, domain.CheckConstraint{Name: name, Expression: strings.TrimPrefix(def, "CHECK ")})
		}
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	if rel.kind == "r" || rel.kind == "m" || rel.kind == "p" {
		st := &domain.TableStats{}
		var data, index int64
		if err := m.s.conn.QueryRow(ctx, `SELECT pg_table_size($1), pg_indexes_size($1)`, rel.oid).Scan(&data, &index); err != nil {
			return domain.TableDetail{}, mapErr(err, false)
		}
		st.DataBytes, st.IndexBytes = &data, &index
		if rel.rows >= 0 { // -1 means the table was never analyzed
			n := int64(rel.rows)
			st.RowEstimate = &n
		}
		d.Stats = st
	}
	d.Normalize()
	return d, nil
}

func fkAction(c string) string {
	switch c {
	case "r":
		return "RESTRICT"
	case "c":
		return "CASCADE"
	case "n":
		return "SET NULL"
	case "d":
		return "SET DEFAULT"
	}
	return "NO ACTION"
}

// SearchColumns finds columns by name in tables, views and materialized views.
func (m meta) SearchColumns(ctx context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	out := []domain.ColumnMatch{}
	err := m.query(ctx, `
		SELECT n.nspname, c.relname, c.relkind::text, a.attname
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE a.attnum > 0 AND NOT a.attisdropped AND c.relkind IN ('r', 'p', 'f', 'v', 'm')
		  AND strpos(lower(a.attname), lower($1)) > 0
		  AND (CASE WHEN $2 = '' THEN n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%' ELSE n.nspname = $2 END)
		ORDER BY n.nspname, c.relname, a.attnum LIMIT $3`, []any{text, schema, limit}, func(r pgx.Rows) error {
		var cm domain.ColumnMatch
		var kind string
		if err := r.Scan(&cm.Object.Schema, &cm.Object.Name, &kind, &cm.Column); err != nil {
			return err
		}
		cm.Object.Kind = domain.KindTable
		switch kind {
		case "v":
			cm.Object.Kind = domain.KindView
		case "m":
			cm.Object.Kind = domain.KindMaterializedView
		}
		out = append(out, cm)
		return nil
	})
	return out, err
}

// schemaOrDefault returns schema, or the session's current schema when empty.
// The caller holds the session lock.
func (m meta) schemaOrDefault(ctx context.Context, schema string) (string, error) {
	if schema != "" {
		return schema, nil
	}
	var cur *string
	if err := m.s.conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&cur); err != nil {
		return "", mapErr(err, false)
	}
	if cur == nil {
		return "", errs.New(errs.NotFound, "The connection has no default schema.").WithHint("Pass a schema name.")
	}
	return *cur, nil
}
