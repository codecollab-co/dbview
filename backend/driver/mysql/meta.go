package mysql

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

type meta struct{ s *session }

// systemDatabases are MySQL's built-in databases.
var systemDatabases = map[string]bool{"mysql": true, "sys": true, "information_schema": true, "performance_schema": true}

func (m meta) Catalogs(ctx context.Context) ([]domain.Catalog, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	rows, err := m.s.conn.QueryContext(ctx, `SELECT SCHEMA_NAME AS n FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME`)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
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

// Schemas: MySQL has no level between a database and its tables, so the
// database itself is the one schema.
func (m meta) Schemas(ctx context.Context) ([]domain.Schema, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var db sql.NullString
	if err := m.s.conn.QueryRowContext(ctx, `SELECT DATABASE()`).Scan(&db); err != nil {
		return nil, mapErr(err, false)
	}
	if !db.Valid {
		return []domain.Schema{}, nil
	}
	return []domain.Schema{{Name: db.String, System: systemDatabases[db.String]}}, nil
}

func (m meta) Objects(ctx context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	var query string
	switch kind {
	case domain.KindTable:
		query = `SELECT TABLE_NAME AS n, '' AS t FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE IN ('BASE TABLE', 'SYSTEM VERSIONED') ORDER BY TABLE_NAME` // MariaDB lists a versioned table under its own type
	case domain.KindView:
		query = `SELECT TABLE_NAME AS n, '' AS t FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'VIEW' ORDER BY TABLE_NAME`
	case domain.KindSequence:
		if !m.s.mariadb {
			return []domain.ObjectRef{}, nil // MySQL has no sequences
		}
		query = `SELECT TABLE_NAME AS n, '' AS t FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'SEQUENCE' ORDER BY TABLE_NAME`
	case domain.KindFunction, domain.KindProcedure:
		query = `SELECT ROUTINE_NAME AS n, '' AS t FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_TYPE = '` +
			map[domain.ObjectKind]string{domain.KindFunction: "FUNCTION", domain.KindProcedure: "PROCEDURE"}[kind] + `' ORDER BY ROUTINE_NAME`
	case domain.KindTrigger:
		query = `SELECT TRIGGER_NAME AS n, EVENT_OBJECT_TABLE AS t FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? ORDER BY EVENT_OBJECT_TABLE, TRIGGER_NAME`
	case domain.KindIndex:
		query = `SELECT DISTINCT INDEX_NAME AS n, TABLE_NAME AS t FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME, INDEX_NAME <> 'PRIMARY', INDEX_NAME`
	case domain.KindMaterializedView, domain.KindType:
		return []domain.ObjectRef{}, nil // not in MySQL or MariaDB
	default:
		return nil, errs.Newf(errs.NotSupported, "MySQL cannot list objects of kind %q.", kind)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	schema, err := m.schemaOrDefault(ctx, schema)
	if err != nil {
		return nil, err
	}
	rows, err := m.s.conn.QueryContext(ctx, query, schema)
	if err != nil {
		return nil, mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ObjectRef{}
	for rows.Next() {
		ref := domain.ObjectRef{Schema: schema, Kind: kind}
		if err := rows.Scan(&ref.Name, &ref.Table); err != nil {
			return nil, mapErr(err, false)
		}
		out = append(out, ref)
	}
	return out, mapErr(rows.Err(), false)
}

// rows runs a query on the session connection and calls each for every row. The caller holds the session lock.
func (m meta) rows(ctx context.Context, query string, args []any, each func(*sql.Rows) error) error {
	rows, err := m.s.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return mapErr(err, false)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := each(rows); err != nil {
			return mapErr(err, false)
		}
	}
	return mapErr(rows.Err(), false)
}

func (m meta) Table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	return m.table(ctx, ref)
}

// table reads one table or view. The caller holds the session lock.
func (m meta) table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	schema, err := m.schemaOrDefault(ctx, ref.Schema)
	if err != nil {
		return domain.TableDetail{}, err
	}
	ref.Schema = schema
	detail := domain.TableDetail{Ref: ref}

	err = m.rows(ctx, `
		SELECT ORDINAL_POSITION AS p, COLUMN_NAME AS n, COLUMN_TYPE AS t, IS_NULLABLE = 'YES' AS nullable,
		       COALESCE(COLUMN_DEFAULT, '') AS d, COLUMN_COMMENT AS c, EXTRA AS x, COALESCE(GENERATION_EXPRESSION, '') AS g
		FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`, []any{schema, ref.Name}, func(r *sql.Rows) error {
		var c domain.ColumnInfo
		var extra, gen string
		if err := r.Scan(&c.Position, &c.Name, &c.TypeName, &c.Nullable, &c.Default, &c.Comment, &extra, &gen); err != nil {
			return err
		}
		extra = strings.ToLower(extra)
		c.AutoIncrement = strings.Contains(extra, "auto_increment")
		if m.s.mariadb && c.Default == "NULL" {
			// MariaDB stores the default as SQL text ('x', current_timestamp()) and the word NULL for "no default".
			c.Default = ""
		}
		if gen != "" && strings.Contains(extra, "generated") {
			c.Generated, c.Default = &domain.Generated{Expression: gen, Stored: strings.Contains(extra, "stored") || strings.Contains(extra, "persistent")}, ""
		}
		detail.Columns = append(detail.Columns, c)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}
	if len(detail.Columns) == 0 {
		return domain.TableDetail{}, errs.Newf(errs.NotFound, "Table %q does not exist in %q.", ref.Name, schema)
	}

	var typ string
	var engine, collation, charset, comment sql.NullString
	var rowsEst, data, index, created, updated sql.NullInt64
	err = m.s.conn.QueryRowContext(ctx, `
		SELECT t.TABLE_TYPE, t.ENGINE, t.TABLE_COLLATION, c.CHARACTER_SET_NAME, t.TABLE_COMMENT, t.TABLE_ROWS, t.DATA_LENGTH, t.INDEX_LENGTH,
		       CAST(UNIX_TIMESTAMP(t.CREATE_TIME) AS SIGNED), CAST(UNIX_TIMESTAMP(t.UPDATE_TIME) AS SIGNED)
		FROM information_schema.TABLES t
		LEFT JOIN information_schema.COLLATION_CHARACTER_SET_APPLICABILITY c ON c.COLLATION_NAME = t.TABLE_COLLATION
		WHERE t.TABLE_SCHEMA = ? AND t.TABLE_NAME = ?`, schema, ref.Name).
		Scan(&typ, &engine, &collation, &charset, &comment, &rowsEst, &data, &index, &created, &updated)
	if err != nil {
		return domain.TableDetail{}, mapErr(err, false)
	}
	if typ == "VIEW" {
		detail.Ref.Kind = domain.KindView
	} else {
		detail.Ref.Kind = domain.KindTable
		detail.Comment, detail.Engine, detail.Collation, detail.Charset = comment.String, engine.String, collation.String, charset.String
		st := &domain.TableStats{}
		st.RowEstimate, st.DataBytes, st.IndexBytes = nullInt(rowsEst), nullInt(data), nullInt(index)
		if created.Valid {
			t := time.Unix(created.Int64, 0).UTC()
			st.CreatedAt = &t
		}
		if updated.Valid {
			t := time.Unix(updated.Int64, 0).UTC()
			st.UpdatedAt = &t
		}
		detail.Stats = st
	}

	// Indexes. A functional index (MySQL 8) has an expression where the column name would be.
	idxQuery := `SELECT INDEX_NAME, SEQ_IN_INDEX, COALESCE(COLUMN_NAME, CONCAT('(', EXPRESSION, ')')), NON_UNIQUE = 0, INDEX_TYPE, IS_VISIBLE = 'YES'
		FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY INDEX_NAME = 'PRIMARY' DESC, INDEX_NAME, SEQ_IN_INDEX`
	if m.s.mariadb {
		idxQuery = `SELECT INDEX_NAME, SEQ_IN_INDEX, COLUMN_NAME, NON_UNIQUE = 0, INDEX_TYPE, IGNORED = 'NO'
			FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY INDEX_NAME = 'PRIMARY' DESC, INDEX_NAME, SEQ_IN_INDEX`
	}
	err = m.rows(ctx, idxQuery, []any{schema, ref.Name}, func(r *sql.Rows) error {
		var name, col, method string
		var seq int
		var unique, visible bool
		if err := r.Scan(&name, &seq, &col, &unique, &method, &visible); err != nil {
			return err
		}
		if seq == 1 {
			v := visible
			detail.Indexes = append(detail.Indexes, domain.IndexInfo{Name: name, Unique: unique, Primary: name == "PRIMARY", Method: strings.ToLower(method), Visible: &v})
		}
		ix := &detail.Indexes[len(detail.Indexes)-1]
		ix.Columns = append(ix.Columns, col)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}
	for _, ix := range detail.Indexes {
		// MariaDB adds a hidden row_end column to the key of a system-versioned table; it is not a column the user sees.
		if ix.Primary {
			detail.PrimaryKey = slices.DeleteFunc(slices.Clone(ix.Columns), func(c string) bool {
				return !slices.ContainsFunc(detail.Columns, func(ci domain.ColumnInfo) bool { return ci.Name == c })
			})
		}
	}

	err = m.rows(ctx, `
		SELECT k.CONSTRAINT_NAME, k.COLUMN_NAME, k.REFERENCED_TABLE_SCHEMA, k.REFERENCED_TABLE_NAME, k.REFERENCED_COLUMN_NAME, r.UPDATE_RULE, r.DELETE_RULE
		FROM information_schema.KEY_COLUMN_USAGE k
		JOIN information_schema.REFERENTIAL_CONSTRAINTS r ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME AND r.TABLE_NAME = k.TABLE_NAME
		WHERE k.TABLE_SCHEMA = ? AND k.TABLE_NAME = ? AND k.REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY k.CONSTRAINT_NAME, k.ORDINAL_POSITION`, []any{schema, ref.Name}, func(r *sql.Rows) error {
		var name, col, rs, rt, rc, upd, del string
		if err := r.Scan(&name, &col, &rs, &rt, &rc, &upd, &del); err != nil {
			return err
		}
		if n := len(detail.ForeignKeys); n == 0 || detail.ForeignKeys[n-1].Name != name {
			detail.ForeignKeys = append(detail.ForeignKeys, domain.ForeignKey{Name: name, RefSchema: rs, RefTable: rt, OnUpdate: upd, OnDelete: del})
		}
		fk := &detail.ForeignKeys[len(detail.ForeignKeys)-1]
		fk.Columns, fk.RefColumns = append(fk.Columns, col), append(fk.RefColumns, rc)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	err = m.rows(ctx, `
		SELECT k.CONSTRAINT_NAME, k.COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE k
		JOIN information_schema.TABLE_CONSTRAINTS c ON c.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND c.CONSTRAINT_NAME = k.CONSTRAINT_NAME AND c.TABLE_NAME = k.TABLE_NAME
		WHERE k.TABLE_SCHEMA = ? AND k.TABLE_NAME = ? AND c.CONSTRAINT_TYPE = 'UNIQUE' ORDER BY k.CONSTRAINT_NAME, k.ORDINAL_POSITION`, []any{schema, ref.Name}, func(r *sql.Rows) error {
		var name, col string
		if err := r.Scan(&name, &col); err != nil {
			return err
		}
		if n := len(detail.Uniques); n == 0 || detail.Uniques[n-1].Name != name {
			detail.Uniques = append(detail.Uniques, domain.UniqueConstraint{Name: name})
		}
		u := &detail.Uniques[len(detail.Uniques)-1]
		u.Columns = append(u.Columns, col)
		return nil
	})
	if err != nil {
		return domain.TableDetail{}, err
	}

	// CHECK constraints exist from MySQL 8.0.16 and MariaDB 10.2; an older server has no such table and no checks.
	err = m.rows(ctx, `
		SELECT c.CONSTRAINT_NAME, c.CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS c
		JOIN information_schema.TABLE_CONSTRAINTS t ON t.CONSTRAINT_SCHEMA = c.CONSTRAINT_SCHEMA AND t.CONSTRAINT_NAME = c.CONSTRAINT_NAME
		WHERE t.TABLE_SCHEMA = ? AND t.TABLE_NAME = ? AND t.CONSTRAINT_TYPE = 'CHECK' ORDER BY c.CONSTRAINT_NAME`, []any{schema, ref.Name}, func(r *sql.Rows) error {
		var ck domain.CheckConstraint
		if err := r.Scan(&ck.Name, &ck.Expression); err != nil {
			return err
		}
		detail.Checks = append(detail.Checks, ck)
		return nil
	})
	var me *gomysql.MySQLError
	if errors.As(err, &me) && (me.Number == 1146 || me.Number == 1109) {
		err = nil
	}
	if err != nil {
		return domain.TableDetail{}, err
	}
	detail.Normalize()
	return detail, nil
}

func nullInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

// SearchColumns finds columns by name.
func (m meta) SearchColumns(ctx context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	schema, err := m.schemaOrDefault(ctx, schema)
	if err != nil {
		return nil, err
	}
	out := []domain.ColumnMatch{}
	err = m.rows(ctx, `
		SELECT c.TABLE_NAME, c.COLUMN_NAME, t.TABLE_TYPE FROM information_schema.COLUMNS c
		JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
		WHERE c.TABLE_SCHEMA = ? AND LOCATE(LOWER(?), LOWER(c.COLUMN_NAME)) > 0
		ORDER BY c.TABLE_NAME, c.ORDINAL_POSITION LIMIT ?`, []any{schema, text, limit}, func(r *sql.Rows) error {
		cm := domain.ColumnMatch{Object: domain.ObjectRef{Schema: schema, Kind: domain.KindTable}}
		var typ string
		if err := r.Scan(&cm.Object.Name, &cm.Column, &typ); err != nil {
			return err
		}
		if typ == "VIEW" {
			cm.Object.Kind = domain.KindView
		}
		out = append(out, cm)
		return nil
	})
	return out, err
}

// schemaOrDefault returns schema, or the session's current database when empty.
// The caller holds the session lock.
func (m meta) schemaOrDefault(ctx context.Context, schema string) (string, error) {
	if schema != "" {
		return schema, nil
	}
	var cur sql.NullString
	if err := m.s.conn.QueryRowContext(ctx, `SELECT DATABASE()`).Scan(&cur); err != nil {
		return "", mapErr(err, false)
	}
	if !cur.Valid {
		return "", errs.New(errs.NotFound, "The connection has no default database.").WithHint("Pass a database name.")
	}
	return cur.String, nil
}
