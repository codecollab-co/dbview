package ddl

import (
	"context"
	"strings"
)

// pgOID is the oid of an ordinary or partitioned table; it is NULL when there is no such table.
func pgOID(schema, name string) string {
	return `(SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = ` +
		quoteString("postgres", schema) + ` AND c.relname = ` + quoteString("postgres", name) + ` AND c.relkind IN ('r','p'))`
}

var pgActions = map[string]string{"a": "NO ACTION", "r": "RESTRICT", "c": "CASCADE", "n": "SET NULL", "d": "SET DEFAULT"}

func inspectPG(ctx context.Context, r Reader, schema, name string) (Table, bool, error) {
	oid := pgOID(schema, name)
	head, err := r.Query(ctx, `SELECT COALESCE(obj_description(`+oid+`, 'pg_class'), '') WHERE `+oid+` IS NOT NULL`)
	if err != nil || len(head) == 0 {
		return Table{}, false, err
	}
	t := Table{Name: name, Comment: head[0].S(0), Columns: []Column{}}

	rows, err := r.Query(ctx, `SELECT a.attname::text, format_type(a.atttypid, a.atttypmod), a.attnotnull::text,
		CASE WHEN a.attgenerated = '' THEN COALESCE(pg_get_expr(d.adbin, d.adrelid), '') ELSE '' END,
		a.attidentity::text, COALESCE(col_description(a.attrelid, a.attnum), '')
		FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = `+oid+` AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`)
	if err != nil {
		return Table{}, false, err
	}
	for _, c := range rows {
		t.Columns = append(t.Columns, Column{Name: c.S(0), Native: c.S(1), NotNull: c.Bool(2), Default: c.S(3), Identity: c.S(4) != "", Comment: c.S(5)})
	}

	const cols = `(SELECT string_agg(a.attname::text, chr(31) ORDER BY k.ord) FROM unnest(%s) WITH ORDINALITY k(attnum, ord)
		JOIN pg_attribute a ON a.attrelid = %s AND a.attnum = k.attnum)`
	colsOf := func(arr, rel string) string { return sprintfCols(cols, arr, rel) }

	cons, err := r.Query(ctx, `SELECT c.conname::text, c.contype::text, `+colsOf("c.conkey", "c.conrelid")+`,
		CASE WHEN c.contype = 'c' THEN pg_get_expr(c.conbin, c.conrelid) ELSE '' END
		FROM pg_constraint c WHERE c.conrelid = `+oid+` AND c.contype IN ('p','u','c') ORDER BY c.conname`)
	if err != nil {
		return Table{}, false, err
	}
	for _, c := range cons {
		switch c.S(1) {
		case "p":
			t.PrimaryKey = &PrimaryKey{Name: c.S(0), Columns: splitList(c.S(2))}
		case "u":
			t.Uniques = append(t.Uniques, Unique{Name: c.S(0), Columns: splitList(c.S(2))})
		case "c":
			t.Checks = append(t.Checks, Check{Name: c.S(0), Expr: c.S(3)})
		}
	}

	fks, err := r.Query(ctx, `SELECT c.conname::text, `+colsOf("c.conkey", "c.conrelid")+`, rn.nspname::text, rc.relname::text, `+
		colsOf("c.confkey", "c.confrelid")+`, c.confdeltype::text, c.confupdtype::text
		FROM pg_constraint c JOIN pg_class rc ON rc.oid = c.confrelid JOIN pg_namespace rn ON rn.oid = rc.relnamespace
		WHERE c.conrelid = `+oid+` AND c.contype = 'f' ORDER BY c.conname`)
	if err != nil {
		return Table{}, false, err
	}
	for _, f := range fks {
		t.ForeignKeys = append(t.ForeignKeys, ForeignKey{Name: f.S(0), Columns: splitList(f.S(1)), RefSchema: f.S(2), RefTable: f.S(3),
			RefColumns: splitList(f.S(4)), OnDelete: pgActions[f.S(5)], OnUpdate: pgActions[f.S(6)]})
	}

	// Indexes that back a constraint are part of the constraint. An index with an expression or a predicate is Raw.
	idx, err := r.Query(ctx, `SELECT i.relname::text, x.indisunique::text, am.amname::text,
		(SELECT string_agg(a.attname::text, chr(31) ORDER BY k.ord) FROM unnest(x.indkey::int2[]) WITH ORDINALITY k(attnum, ord)
		   JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = k.attnum),
		(x.indexprs IS NOT NULL OR x.indpred IS NOT NULL OR x.indnkeyatts <> x.indnatts)::text, pg_get_indexdef(x.indexrelid)
		FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid JOIN pg_am am ON am.oid = i.relam
		WHERE x.indrelid = `+oid+` AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = x.indexrelid AND c.contype IN ('p','u','x'))
		ORDER BY i.relname`)
	if err != nil {
		return Table{}, false, err
	}
	for _, x := range idx {
		ix := Index{Name: x.S(0), Unique: x.Bool(1), Method: x.S(2), Columns: splitList(x.S(3))}
		if x.Bool(4) {
			ix.Raw = x.S(5)
		}
		t.Indexes = append(t.Indexes, ix)
	}
	return t, true, nil
}

func sprintfCols(format, arr, rel string) string {
	return strings.Replace(strings.Replace(format, "%s", arr, 1), "%s", rel, 1)
}

func dependentsPG(ctx context.Context, r Reader, schema, name string) ([]Dependency, error) {
	oid := `(SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = ` +
		quoteString("postgres", schema) + ` AND c.relname = ` + quoteString("postgres", name) + `)`
	var out []Dependency
	views, err := r.Query(ctx, `SELECT DISTINCT n.nspname::text, v.relname::text FROM pg_depend d
		JOIN pg_rewrite w ON w.oid = d.objid JOIN pg_class v ON v.oid = w.ev_class JOIN pg_namespace n ON n.oid = v.relnamespace
		WHERE d.refobjid = `+oid+` AND d.classid = 'pg_rewrite'::regclass AND v.oid <> d.refobjid ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		out = append(out, Dependency{Kind: "view", Name: v.S(0) + "." + v.S(1)})
	}
	fks, err := r.Query(ctx, `SELECT n.nspname::text, c.relname::text, k.conname::text FROM pg_constraint k
		JOIN pg_class c ON c.oid = k.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE k.confrelid = `+oid+` AND k.contype = 'f' AND k.conrelid <> k.confrelid ORDER BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	for _, f := range fks {
		out = append(out, Dependency{Kind: "foreign_key", Name: f.S(2), Detail: "on " + f.S(0) + "." + f.S(1)})
	}
	return out, nil
}
