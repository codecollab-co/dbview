package ddl

import (
	"context"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
)

var reNumericType = regexp.MustCompile(`^(tiny|small|medium|big)?int|^(decimal|numeric|float|double|real|bit|year)`)

func inspectMySQL(ctx context.Context, r Reader, schema, name string) (Table, bool, error) {
	d := r.Dialect
	s, n := quoteString(d, schema), quoteString(d, name)
	head, err := r.Query(ctx, `SELECT TABLE_COMMENT, ENGINE, TABLE_COLLATION FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = `+s+` AND TABLE_NAME = `+n+` AND TABLE_TYPE IN ('BASE TABLE', 'SYSTEM VERSIONED')`)
	if err != nil || len(head) == 0 {
		return Table{}, false, err
	}
	t := Table{Name: name, Comment: head[0].S(0), Engine: head[0].S(1), Collation: head[0].S(2), Columns: []Column{}}
	if i := strings.IndexByte(t.Collation, '_'); i > 0 {
		t.Charset = t.Collation[:i]
	}

	cols, err := r.Query(ctx, `SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, EXTRA, COLUMN_COMMENT
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = `+s+` AND TABLE_NAME = `+n+` ORDER BY ORDINAL_POSITION`)
	if err != nil {
		return Table{}, false, err
	}
	for _, c := range cols {
		extra := strings.ToLower(c.S(4))
		col := Column{Name: c.S(0), Native: c.S(1), NotNull: strings.EqualFold(c.S(2), "NO"), Identity: strings.Contains(extra, "auto_increment"), Comment: c.S(5)}
		if !strings.Contains(extra, "generated") || strings.Contains(extra, "default_generated") {
			col.Default = mysqlDefault(d, c, extra, col.Native)
		}
		t.Columns = append(t.Columns, col)
	}

	fkRows, err := r.Query(ctx, `SELECT k.CONSTRAINT_NAME, k.COLUMN_NAME, k.REFERENCED_TABLE_SCHEMA, k.REFERENCED_TABLE_NAME, k.REFERENCED_COLUMN_NAME,
		rc.UPDATE_RULE, rc.DELETE_RULE
		FROM information_schema.KEY_COLUMN_USAGE k JOIN information_schema.REFERENTIAL_CONSTRAINTS rc
		  ON rc.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND rc.CONSTRAINT_NAME = k.CONSTRAINT_NAME AND rc.TABLE_NAME = k.TABLE_NAME
		WHERE k.TABLE_SCHEMA = `+s+` AND k.TABLE_NAME = `+n+` AND k.REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY k.CONSTRAINT_NAME, k.ORDINAL_POSITION`)
	if err != nil {
		return Table{}, false, err
	}
	for _, f := range fkRows {
		if last := len(t.ForeignKeys) - 1; last >= 0 && t.ForeignKeys[last].Name == f.S(0) {
			t.ForeignKeys[last].Columns = append(t.ForeignKeys[last].Columns, f.S(1))
			t.ForeignKeys[last].RefColumns = append(t.ForeignKeys[last].RefColumns, f.S(4))
			continue
		}
		t.ForeignKeys = append(t.ForeignKeys, ForeignKey{Name: f.S(0), Columns: []string{f.S(1)}, RefSchema: f.S(2), RefTable: f.S(3),
			RefColumns: []string{f.S(4)}, OnUpdate: f.S(5), OnDelete: f.S(6)})
	}

	stats, err := r.Query(ctx, `SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME, INDEX_TYPE, SUB_PART FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = `+s+` AND TABLE_NAME = `+n+` ORDER BY INDEX_NAME, SEQ_IN_INDEX`)
	if err != nil {
		return Table{}, false, err
	}
	type idx struct {
		Index
		primary, opaque bool
	}
	var order []*idx
	byName := map[string]*idx{}
	for _, st := range stats {
		x := byName[st.S(0)]
		if x == nil {
			x = &idx{Index: Index{Name: st.S(0), Unique: st.S(1) == "0"}, primary: st.S(0) == "PRIMARY"}
			if m := strings.ToUpper(st.S(3)); m == "FULLTEXT" || m == "SPATIAL" {
				x.opaque = true
			}
			byName[st.S(0)] = x
			order = append(order, x)
		}
		if st.Null(2) || !st.Null(4) { // an expression part, or a prefix length
			x.opaque = true
		}
		x.Columns = append(x.Columns, st.S(2))
	}
	implicit := map[string]ForeignKey{}
	for _, f := range t.ForeignKeys {
		implicit[f.Name] = f
	}
	for _, x := range order {
		switch {
		case x.primary:
			t.PrimaryKey = &PrimaryKey{Name: "PRIMARY", Columns: x.Columns}
		case x.opaque:
			x.Raw = "INDEX " + quoteIdent(d, x.Name) + " (" + quoteList(d, x.Columns) + ")"
			t.Indexes = append(t.Indexes, x.Index)
		case x.Unique:
			t.Uniques = append(t.Uniques, Unique{Name: x.Name, Columns: x.Columns})
		default:
			if f, ok := implicit[x.Name]; ok && eqStrings(f.Columns, x.Columns) {
				continue // the server made it for the foreign key
			}
			t.Indexes = append(t.Indexes, x.Index)
		}
	}

	chk, err := r.Query(ctx, `SELECT cc.CONSTRAINT_NAME, cc.CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS cc
		JOIN information_schema.TABLE_CONSTRAINTS tc ON tc.CONSTRAINT_SCHEMA = cc.CONSTRAINT_SCHEMA AND tc.CONSTRAINT_NAME = cc.CONSTRAINT_NAME
		WHERE tc.TABLE_SCHEMA = `+s+` AND tc.TABLE_NAME = `+n+` AND tc.CONSTRAINT_TYPE = 'CHECK' ORDER BY cc.CONSTRAINT_NAME`)
	if err != nil {
		return Table{}, false, err
	}
	for _, c := range chk {
		if d == domain.DialectMariaDB && strings.HasPrefix(strings.ToLower(c.S(1)), "json_valid(") {
			continue // MariaDB adds it for a JSON column
		}
		t.Checks = append(t.Checks, Check{Name: c.S(0), Expr: c.S(1)})
	}
	return t, true, nil
}

// mysqlDefault turns the catalog's default into SQL text. MySQL stores a literal unquoted and marks an expression
// DEFAULT_GENERATED; MariaDB stores SQL text, with the word NULL for "no default".
func mysqlDefault(d domain.Dialect, c Row, extra, typ string) string {
	if c.Null(3) {
		return ""
	}
	v := c.S(3)
	if d == domain.DialectMariaDB {
		if strings.EqualFold(v, "NULL") {
			return ""
		}
		return v
	}
	if strings.Contains(extra, "default_generated") || reNumericType.MatchString(strings.ToLower(typ)) {
		return v
	}
	return quoteString(d, v)
}

func dependentsMySQL(ctx context.Context, r Reader, schema, name string) ([]Dependency, error) {
	d := r.Dialect
	var out []Dependency
	views, err := r.Query(ctx, `SELECT TABLE_NAME FROM information_schema.VIEWS WHERE TABLE_SCHEMA = `+quoteString(d, schema)+
		` AND VIEW_DEFINITION LIKE `+quoteString(d, "%`"+likeEscape(name)+"`%")+` ORDER BY TABLE_NAME`)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		out = append(out, Dependency{Kind: "view", Name: schema + "." + v.S(0)})
	}
	fks, err := r.Query(ctx, `SELECT TABLE_SCHEMA, TABLE_NAME, CONSTRAINT_NAME FROM information_schema.KEY_COLUMN_USAGE
		WHERE REFERENCED_TABLE_SCHEMA = `+quoteString(d, schema)+` AND REFERENCED_TABLE_NAME = `+quoteString(d, name)+
		` AND NOT (TABLE_SCHEMA = REFERENCED_TABLE_SCHEMA AND TABLE_NAME = REFERENCED_TABLE_NAME) GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	for _, f := range fks {
		out = append(out, Dependency{Kind: "foreign_key", Name: f.S(2), Detail: "on " + f.S(0) + "." + f.S(1)})
	}
	return out, nil
}
