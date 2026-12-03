package pg

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// qi quotes an identifier. Always quoting is safe for every name, including keywords.
func qi(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func qs(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func qname(schema, name string) string { return qi(schema) + "." + qi(name) }

// DDL rebuilds the CREATE statements of an object from the system catalogs.
func (m meta) DDL(ctx context.Context, ref domain.ObjectRef) (string, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	schema, err := m.schemaOrDefault(ctx, ref.Schema)
	if err != nil {
		return "", err
	}
	ref.Schema = schema
	var parts []string
	switch ref.Kind {
	case domain.KindTable, domain.KindView, domain.KindMaterializedView:
		parts, err = m.relationDDL(ctx, ref)
	case domain.KindSequence:
		parts, err = m.sequenceDDL(ctx, ref)
	case domain.KindFunction, domain.KindProcedure:
		parts, err = m.routineDDL(ctx, ref)
	case domain.KindTrigger:
		parts, err = m.oneDef(ctx, ref, `
			SELECT pg_get_triggerdef(t.oid, true) FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND t.tgname = $2 AND NOT t.tgisinternal AND ($3 = '' OR c.relname = $3)`)
	case domain.KindIndex:
		parts, err = m.oneDef(ctx, ref, `
			SELECT pg_get_indexdef(i.indexrelid, 0, true) FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid JOIN pg_class c ON c.oid = i.indrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND ic.relname = $2 AND ($3 = '' OR c.relname = $3)`)
	case domain.KindType:
		parts, err = m.typeDDL(ctx, ref)
	default:
		return "", errs.Newf(errs.NotSupported, "PostgreSQL has no DDL for kind %q.", ref.Kind)
	}
	if err != nil {
		return "", err
	}
	return strings.Join(parts, "\n\n"), nil
}

// oneDef runs a query that returns the definition text of the object, one row per match. Two matches are
// ambiguous (the same trigger or index name on two tables).
func (m meta) oneDef(ctx context.Context, ref domain.ObjectRef, sql string) ([]string, error) {
	var defs []string
	err := m.query(ctx, sql, []any{ref.Schema, ref.Name, ref.Table}, func(r pgx.Rows) error {
		var d string
		if err := r.Scan(&d); err != nil {
			return err
		}
		defs = append(defs, d+";")
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case len(defs) == 0:
		return nil, errs.Newf(errs.NotFound, "The %s %q does not exist in %q.", strings.ReplaceAll(string(ref.Kind), "_", " "), ref.Name, ref.Schema)
	case len(defs) > 1:
		return nil, errs.Newf(errs.InvalidArgument, "More than one %s is called %q.", ref.Kind, ref.Name).WithHint("Name the table it belongs to.")
	}
	return defs, nil
}

func (m meta) routineDDL(ctx context.Context, ref domain.ObjectRef) ([]string, error) {
	kind := map[domain.ObjectKind]string{domain.KindFunction: "f", domain.KindProcedure: "p"}[ref.Kind]
	var defs, args []string
	err := m.query(ctx, `
		SELECT pg_get_functiondef(p.oid), pg_get_function_identity_arguments(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = $1 AND p.proname = $2 AND p.prokind::text = $3 AND ($4 = '' OR pg_get_function_identity_arguments(p.oid) = $4)
		ORDER BY 2`, []any{ref.Schema, ref.Name, kind, ref.Args}, func(r pgx.Rows) error {
		var d, a string
		if err := r.Scan(&d, &a); err != nil {
			return err
		}
		defs, args = append(defs, strings.TrimRight(d, "\n")+";"), append(args, a)
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case len(defs) == 0:
		return nil, errs.Newf(errs.NotFound, "The %s %q does not exist in %q.", ref.Kind, ref.Name, ref.Schema)
	case len(defs) > 1:
		return nil, errs.Newf(errs.InvalidArgument, "%d %ss are called %q (%s).", len(defs), ref.Kind, ref.Name, strings.Join(args, " | ")).
			WithHint("Give the argument types, for example args=\"integer, text\".")
	}
	return defs, nil
}

func (m meta) sequenceDDL(ctx context.Context, ref domain.ObjectRef) ([]string, error) {
	var oid uint32
	if err := m.s.conn.QueryRow(ctx, `SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'S'`, ref.Schema, ref.Name).Scan(&oid); err != nil {
		if err == pgx.ErrNoRows {
			return nil, errs.Newf(errs.NotFound, "The sequence %q does not exist in %q.", ref.Name, ref.Schema)
		}
		return nil, mapErr(err, false)
	}
	return m.sequenceStatements(ctx, oid, ref.Schema, ref.Name, true)
}

// sequenceStatements writes CREATE SEQUENCE and, when the sequence belongs to a column, ALTER SEQUENCE ... OWNED BY.
// An identity column's sequence is created by the column, so withOwner is false for it.
func (m meta) sequenceStatements(ctx context.Context, oid uint32, schema, name string, withOwner bool) ([]string, error) {
	var typ string
	var start, inc, minv, maxv, cache int64
	var cycle bool
	if err := m.s.conn.QueryRow(ctx, `SELECT format_type(seqtypid, NULL), seqstart, seqincrement, seqmin, seqmax, seqcache, seqcycle
		FROM pg_sequence WHERE seqrelid = $1`, oid).Scan(&typ, &start, &inc, &minv, &maxv, &cache, &cycle); err != nil {
		return nil, mapErr(err, false)
	}
	cyc := "NO CYCLE"
	if cycle {
		cyc = "CYCLE"
	}
	out := []string{fmt.Sprintf("CREATE SEQUENCE %s\n    AS %s\n    START WITH %d\n    INCREMENT BY %d\n    MINVALUE %d\n    MAXVALUE %d\n    CACHE %d\n    %s;",
		qname(schema, name), typ, start, inc, minv, maxv, cache, cyc)}
	if withOwner {
		var tbl, col string
		var tschema string
		err := m.s.conn.QueryRow(ctx, `
			SELECT n.nspname, c.relname, a.attname FROM pg_depend d JOIN pg_class c ON c.oid = d.refobjid JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
			WHERE d.classid = 'pg_class'::regclass AND d.objid = $1 AND d.refclassid = 'pg_class'::regclass AND d.deptype = 'a'`, oid).Scan(&tschema, &tbl, &col)
		switch {
		case err == pgx.ErrNoRows:
		case err != nil:
			return nil, mapErr(err, false)
		default:
			out = append(out, fmt.Sprintf("ALTER SEQUENCE %s OWNED BY %s.%s;", qname(schema, name), qname(tschema, tbl), qi(col)))
		}
	}
	return out, nil
}

func (m meta) typeDDL(ctx context.Context, ref domain.ObjectRef) ([]string, error) {
	var oid, relid, basetype uint32
	var typtype, base, def string
	var notnull bool
	err := m.s.conn.QueryRow(ctx, `
		SELECT t.oid, t.typtype::text, t.typrelid, t.typbasetype, CASE WHEN t.typbasetype <> 0 THEN format_type(t.typbasetype, t.typtypmod) ELSE '' END,
		       t.typnotnull, COALESCE(t.typdefault, '')
		FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = $1 AND t.typname = $2`, ref.Schema, ref.Name).
		Scan(&oid, &typtype, &relid, &basetype, &base, &notnull, &def)
	if err == pgx.ErrNoRows {
		return nil, errs.Newf(errs.NotFound, "The type %q does not exist in %q.", ref.Name, ref.Schema)
	}
	if err != nil {
		return nil, mapErr(err, false)
	}
	name := qname(ref.Schema, ref.Name)
	var out []string
	switch typtype {
	case "e":
		var labels []string
		if err := m.query(ctx, `SELECT enumlabel FROM pg_enum WHERE enumtypid = $1 ORDER BY enumsortorder`, []any{oid}, func(r pgx.Rows) error {
			var l string
			err := r.Scan(&l)
			labels = append(labels, qs(l))
			return err
		}); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("CREATE TYPE %s AS ENUM (%s);", name, strings.Join(labels, ", ")))
	case "c":
		var cols []string
		if err := m.query(ctx, `SELECT attname, format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = $1 AND attnum > 0 AND NOT attisdropped ORDER BY attnum`,
			[]any{relid}, func(r pgx.Rows) error {
				var n, t string
				err := r.Scan(&n, &t)
				cols = append(cols, "    "+qi(n)+" "+t)
				return err
			}); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("CREATE TYPE %s AS (\n%s\n);", name, strings.Join(cols, ",\n")))
	case "d":
		s := "CREATE DOMAIN " + name + " AS " + base
		if def != "" {
			s += " DEFAULT " + def
		}
		if notnull {
			s += " NOT NULL"
		}
		if err := m.query(ctx, `SELECT conname, pg_get_constraintdef(oid, true) FROM pg_constraint WHERE contypid = $1 ORDER BY conname`, []any{oid}, func(r pgx.Rows) error {
			var n, d string
			err := r.Scan(&n, &d)
			s += "\n    CONSTRAINT " + qi(n) + " " + d
			return err
		}); err != nil {
			return nil, err
		}
		out = append(out, s+";")
	case "r":
		var sub string
		if err := m.s.conn.QueryRow(ctx, `SELECT format_type(rngsubtype, NULL) FROM pg_range WHERE rngtypid = $1`, oid).Scan(&sub); err != nil {
			return nil, mapErr(err, false)
		}
		out = append(out, fmt.Sprintf("CREATE TYPE %s AS RANGE (\n    SUBTYPE = %s\n);", name, sub))
	default:
		return nil, errs.Newf(errs.NotSupported, "DBView cannot write DDL for this kind of type (%s).", typtype)
	}
	return append(out, m.commentOn(ctx, "TYPE "+name, "pg_type", oid, 0)...), nil
}

// commentOn returns the COMMENT statement of an object, or nothing when it has no comment.
func (m meta) commentOn(ctx context.Context, target, catalog string, oid uint32, sub int) []string {
	var c string
	var err error
	if sub == 0 {
		err = m.s.conn.QueryRow(ctx, `SELECT COALESCE(obj_description($1::oid, $2::name), '')`, oid, catalog).Scan(&c)
	} else {
		err = m.s.conn.QueryRow(ctx, `SELECT COALESCE(col_description($1::oid, $2::int), '')`, oid, sub).Scan(&c)
	}
	if err != nil || c == "" {
		return nil
	}
	return []string{fmt.Sprintf("COMMENT ON %s IS %s;", target, qs(c))}
}

// relationDDL writes a table (with its owned sequences, indexes, comments and triggers), a view or a materialized view.
func (m meta) relationDDL(ctx context.Context, ref domain.ObjectRef) ([]string, error) {
	rel, err := m.relationOf(ctx, ref.Schema, ref.Name)
	if err != nil {
		return nil, err
	}
	d, err := m.table(ctx, ref)
	if err != nil {
		return nil, err
	}
	if d.Ref.Kind != ref.Kind {
		return nil, errs.Newf(errs.NotFound, "%q is a %s, not a %s.", ref.Name, strings.ReplaceAll(string(d.Ref.Kind), "_", " "), strings.ReplaceAll(string(ref.Kind), "_", " "))
	}
	name := qname(ref.Schema, ref.Name)
	var out []string
	switch rel.kind {
	case "v", "m":
		var def string
		if err := m.s.conn.QueryRow(ctx, `SELECT pg_get_viewdef($1::oid, true)`, rel.oid).Scan(&def); err != nil {
			return nil, mapErr(err, false)
		}
		def = strings.TrimRight(strings.TrimSpace(def), ";")
		if rel.kind == "v" {
			out = append(out, "CREATE VIEW "+name+" AS\n"+def+";")
		} else {
			out = append(out, "CREATE MATERIALIZED VIEW "+name+" AS\n"+def+"\nWITH NO DATA;")
		}
	case "r", "p", "f":
		if rel.kind == "f" {
			return nil, errs.New(errs.NotSupported, "DBView does not write DDL for a foreign table.")
		}
		seqs, err := m.ownedSequences(ctx, rel.oid, ref.Schema)
		if err != nil {
			return nil, err
		}
		for _, s := range seqs {
			out = append(out, s.create...)
		}
		create, err := m.createTable(ctx, rel, d, name)
		if err != nil {
			return nil, err
		}
		out = append(out, create)
		for _, s := range seqs {
			out = append(out, s.owned)
		}
	}
	// Indexes that no constraint owns; the constraint creates the others.
	err = m.query(ctx, `SELECT pg_get_indexdef(i.indexrelid, 0, true) FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid
		WHERE i.indrelid = $1 AND NOT ic.relispartition AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = i.indexrelid AND c.conrelid = i.indrelid)
		ORDER BY ic.relname`, []any{rel.oid}, func(r pgx.Rows) error {
		var s string
		err := r.Scan(&s)
		out = append(out, s+";")
		return err
	})
	if err != nil {
		return nil, err
	}
	err = m.query(ctx, `SELECT pg_get_triggerdef(oid, true) FROM pg_trigger WHERE tgrelid = $1 AND NOT tgisinternal ORDER BY tgname`, []any{rel.oid}, func(r pgx.Rows) error {
		var s string
		err := r.Scan(&s)
		out = append(out, s+";")
		return err
	})
	if err != nil {
		return nil, err
	}
	kw := map[string]string{"v": "VIEW", "m": "MATERIALIZED VIEW"}[rel.kind]
	if kw == "" {
		kw = "TABLE"
	}
	out = append(out, m.commentOn(ctx, kw+" "+name, "pg_class", rel.oid, 0)...)
	for _, c := range d.Columns {
		if c.Comment != "" {
			out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;", name, qi(c.Name), qs(c.Comment)))
		}
	}
	// A partitioned table is followed by its partitions.
	if rel.kind == "p" {
		var parts []string
		err = m.query(ctx, `SELECT n.nspname, c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE i.inhparent = $1 ORDER BY c.relname`, []any{rel.oid}, func(r pgx.Rows) error {
			var s, n string
			err := r.Scan(&s, &n)
			parts = append(parts, s+"\x00"+n)
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			s, n, _ := strings.Cut(p, "\x00")
			child, err := m.relationOf(ctx, s, n)
			if err != nil {
				return nil, err
			}
			stmt := fmt.Sprintf("CREATE TABLE %s PARTITION OF %s %s", qname(s, n), name, child.partBound)
			if child.partKey != "" {
				stmt += " PARTITION BY " + child.partKey
			}
			out = append(out, stmt+";")
		}
	}
	return out, nil
}

type ownedSeq struct {
	create []string
	owned  string
}

// ownedSequences finds the sequences a serial column uses (not the ones an identity column owns).
func (m meta) ownedSequences(ctx context.Context, relOID uint32, schema string) ([]ownedSeq, error) {
	type seqRow struct {
		oid          uint32
		schema, name string
		col          string
	}
	var rows []seqRow
	err := m.query(ctx, `
		SELECT s.oid, sn.nspname, s.relname, a.attname FROM pg_depend d JOIN pg_class s ON s.oid = d.objid AND s.relkind = 'S'
		JOIN pg_namespace sn ON sn.oid = s.relnamespace JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
		WHERE d.refobjid = $1 AND d.classid = 'pg_class'::regclass AND d.refclassid = 'pg_class'::regclass AND d.deptype = 'a'
		ORDER BY a.attnum`, []any{relOID}, func(r pgx.Rows) error {
		var x seqRow
		err := r.Scan(&x.oid, &x.schema, &x.name, &x.col)
		rows = append(rows, x)
		return err
	})
	if err != nil {
		return nil, err
	}
	var out []ownedSeq
	for _, x := range rows {
		stmts, err := m.sequenceStatements(ctx, x.oid, x.schema, x.name, false)
		if err != nil {
			return nil, err
		}
		out = append(out, ownedSeq{create: stmts, owned: ""})
		var tbl string
		if err := m.s.conn.QueryRow(ctx, `SELECT relname FROM pg_class WHERE oid = $1`, relOID).Scan(&tbl); err != nil {
			return nil, mapErr(err, false)
		}
		out[len(out)-1].owned = fmt.Sprintf("ALTER SEQUENCE %s OWNED BY %s.%s;", qname(x.schema, x.name), qname(schema, tbl), qi(x.col))
	}
	return out, nil
}

// createTable writes the CREATE TABLE statement: columns, then every constraint as the server defines it.
func (m meta) createTable(ctx context.Context, rel relation, d domain.TableDetail, name string) (string, error) {
	if rel.partBound != "" { // a partition takes its columns from the parent
		var sch, tbl string
		if err := m.s.conn.QueryRow(ctx, `SELECT pn.nspname, pc.relname FROM pg_inherits i JOIN pg_class pc ON pc.oid = i.inhparent
			JOIN pg_namespace pn ON pn.oid = pc.relnamespace WHERE i.inhrelid = $1`, rel.oid).Scan(&sch, &tbl); err != nil {
			return "", mapErr(err, false)
		}
		s := fmt.Sprintf("CREATE TABLE %s PARTITION OF %s %s", name, qname(sch, tbl), rel.partBound)
		if rel.partKey != "" {
			s += " PARTITION BY " + rel.partKey
		}
		return s + ";", nil
	}
	lines := make([]string, 0, len(d.Columns))
	for _, c := range d.Columns {
		l := "    " + qi(c.Name) + " " + c.TypeName
		switch {
		case c.Generated != nil:
			l += " GENERATED ALWAYS AS (" + c.Generated.Expression + ") STORED"
		case c.Identity == "always":
			l += " GENERATED ALWAYS AS IDENTITY"
		case c.Identity == "by default":
			l += " GENERATED BY DEFAULT AS IDENTITY"
		case c.Default != "":
			l += " DEFAULT " + c.Default
		}
		if !c.Nullable {
			l += " NOT NULL"
		}
		lines = append(lines, l)
	}
	err := m.query(ctx, `SELECT conname, pg_get_constraintdef(oid, true) FROM pg_constraint WHERE conrelid = $1 AND contype IN ('p', 'u', 'c', 'f', 'x')
		ORDER BY CASE contype WHEN 'p' THEN 0 WHEN 'u' THEN 1 WHEN 'c' THEN 2 ELSE 3 END, conname`, []any{rel.oid}, func(r pgx.Rows) error {
		var n, def string
		err := r.Scan(&n, &def)
		lines = append(lines, "    CONSTRAINT "+qi(n)+" "+def)
		return err
	})
	if err != nil {
		return "", err
	}
	s := "CREATE TABLE " + name + " (\n" + strings.Join(lines, ",\n") + "\n)"
	if rel.partKey != "" {
		s += " PARTITION BY " + rel.partKey
	}
	return s + ";", nil
}
