package mysql

import (
	"context"
	"database/sql"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func qi(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }

// DDL returns the text of SHOW CREATE for the object. The server writes it, so it is the exact statement.
func (m meta) DDL(ctx context.Context, ref domain.ObjectRef) (string, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	schema, err := m.schemaOrDefault(ctx, ref.Schema)
	if err != nil {
		return "", err
	}
	ref.Schema = schema
	var what string
	var col int // the column of the SHOW CREATE result that holds the statement
	switch ref.Kind {
	case domain.KindTable:
		what, col = "TABLE", 1
	case domain.KindView:
		what, col = "VIEW", 1
	case domain.KindFunction:
		what, col = "FUNCTION", 2
	case domain.KindProcedure:
		what, col = "PROCEDURE", 2
	case domain.KindTrigger:
		what, col = "TRIGGER", 2
	case domain.KindSequence:
		if !m.s.mariadb {
			return "", noKind(ref.Kind, "MySQL")
		}
		what, col = "SEQUENCE", 1
	case domain.KindIndex:
		return m.indexDDL(ctx, ref)
	default:
		return "", noKind(ref.Kind, map[bool]string{true: "MariaDB", false: "MySQL"}[m.s.mariadb])
	}
	rows, err := m.s.conn.QueryContext(ctx, "SHOW CREATE "+what+" "+qi(schema)+"."+qi(ref.Name))
	if err != nil {
		return "", mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return "", mapErr(err, false)
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", mapErr(err, false)
		}
		return "", errs.Newf(errs.NotFound, "The %s %q does not exist in %q.", ref.Kind, ref.Name, schema)
	}
	vals := make([]sql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", mapErr(err, false)
	}
	if col >= len(vals) || !vals[col].Valid {
		// The server hides the body of a routine from an account that may not read it.
		return "", errs.Newf(errs.PermissionDenied, "The server did not return the definition of %q.", ref.Name).
			WithHint("The account needs the privilege to read this object's definition.")
	}
	return strings.TrimRight(vals[col].String, "; \n") + ";", nil
}

func noKind(k domain.ObjectKind, product string) error {
	return errs.Newf(errs.NotSupported, "%s has no %s.", product, strings.ReplaceAll(string(k), "_", " ")+"s")
}

// indexDDL writes CREATE INDEX from the table's index list, because the server has no SHOW CREATE INDEX.
func (m meta) indexDDL(ctx context.Context, ref domain.ObjectRef) (string, error) {
	tables := []string{ref.Table}
	if ref.Table == "" {
		tables = tables[:0]
		err := m.rows(ctx, `SELECT DISTINCT TABLE_NAME FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? AND INDEX_NAME = ?`, []any{ref.Schema, ref.Name}, func(r *sql.Rows) error {
			var t string
			err := r.Scan(&t)
			tables = append(tables, t)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	switch len(tables) {
	case 0:
		return "", errs.Newf(errs.NotFound, "The index %q does not exist in %q.", ref.Name, ref.Schema)
	case 1:
	default:
		return "", errs.Newf(errs.InvalidArgument, "More than one table has an index called %q.", ref.Name).WithHint("Name the table it belongs to.")
	}
	d, err := m.table(ctx, domain.ObjectRef{Schema: ref.Schema, Name: tables[0], Kind: domain.KindTable})
	if err != nil {
		return "", err
	}
	for _, ix := range d.Indexes {
		if ix.Name != ref.Name {
			continue
		}
		if ix.Primary {
			return "", errs.New(errs.NotSupported, "The primary key is part of CREATE TABLE.").WithHint("Ask for the DDL of the table.")
		}
		cols := make([]string, len(ix.Columns))
		for i, c := range ix.Columns {
			cols[i] = qi(c)
			if strings.HasPrefix(c, "(") { // a functional key part is written as an expression
				cols[i] = c
			}
		}
		kind := ""
		switch {
		case ix.Method == "fulltext" || ix.Method == "spatial":
			kind = strings.ToUpper(ix.Method) + " "
		case ix.Unique:
			kind = "UNIQUE "
		}
		s := "CREATE " + kind + "INDEX " + qi(ix.Name) + " ON " + qi(ref.Schema) + "." + qi(tables[0]) + " (" + strings.Join(cols, ", ") + ")"
		if ix.Method == "hash" || ix.Method == "btree" || ix.Method == "rtree" {
			s += " USING " + strings.ToUpper(ix.Method)
		}
		return s + ";", nil
	}
	return "", errs.Newf(errs.NotFound, "The index %q does not exist on %q.", ref.Name, tables[0])
}
