package sqlite

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// DDL returns the text SQLite keeps in sqlite_master. A table comes with its indexes and triggers, because
// they are part of what recreates it; asking for an index or a trigger gives only that one.
func (m meta) DDL(ctx context.Context, ref domain.ObjectRef) (string, error) {
	if ref.Schema == "" {
		ref.Schema = "main"
	}
	var query string
	switch ref.Kind {
	case domain.KindTable, domain.KindView:
		query = `SELECT sql FROM ` + qi(ref.Schema) + `.sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL
			ORDER BY CASE type WHEN 'table' THEN 0 WHEN 'view' THEN 0 WHEN 'index' THEN 1 ELSE 2 END, name`
	case domain.KindIndex, domain.KindTrigger:
		query = `SELECT sql FROM ` + qi(ref.Schema) + `.sqlite_master WHERE name = ? AND type = '` + string(ref.Kind) + `' AND sql IS NOT NULL`
	default:
		return "", errs.Newf(errs.NotSupported, "SQLite has no %ss.", strings.ReplaceAll(string(ref.Kind), "_", " "))
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	rows, err := m.s.conn.QueryContext(ctx, query, ref.Name)
	if err != nil {
		return "", mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	var parts []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", mapErr(err, false)
		}
		parts = append(parts, strings.TrimRight(strings.TrimSpace(s), ";")+";")
	}
	if err := rows.Err(); err != nil {
		return "", mapErr(err, false)
	}
	if len(parts) == 0 {
		return "", errs.Newf(errs.NotFound, "The %s %q does not exist in %q.", ref.Kind, ref.Name, ref.Schema)
	}
	return strings.Join(parts, "\n\n"), nil
}
