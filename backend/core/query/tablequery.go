package query

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// Limits of BuildTableQuery.
const (
	maxFilters      = 100
	maxFilterValues = 1000
	maxSorts        = 20
)

// TableFilter keeps rows whose column is one of Values, or NULL when IncludeNull is set. Values are JSON scalars.
type TableFilter struct {
	Column      string
	Values      []json.RawMessage
	IncludeNull bool
}

// TableSort orders the rows by one column.
type TableSort struct {
	Column string
	Desc   bool
}

// TableQueryRequest describes the SELECT of a paged table result.
type TableQueryRequest struct {
	Connection string
	Database   string
	Schema     string
	Table      string
	Filters    []TableFilter
	OrderBy    []TableSort
	Caller     guard.Caller
}

// TableQueryResult is the whole statement and its WHERE clause (empty without a filter).
type TableQueryResult struct {
	SQL   string `json:"sql"`
	Where string `json:"where"`
}

// BuildTableQuery turns structured filters into the SQL of a paged table result. Column names are checked against
// the table and quoted; values are escaped so they mean the same on every server setting. Nothing runs here.
func (s *Service) BuildTableQuery(ctx context.Context, req TableQueryRequest) (TableQueryResult, error) {
	if req.Connection == "" || req.Table == "" {
		return TableQueryResult{}, errs.New(errs.InvalidArgument, "A connection and a table are required.").WithDetail("field: table")
	}
	if len(req.Filters) > maxFilters || len(req.OrderBy) > maxSorts {
		return TableQueryResult{}, errs.Newf(errs.InvalidArgument, "Use at most %d filters and %d sort columns.", maxFilters, maxSorts).WithDetail("field: filters")
	}
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return TableQueryResult{}, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return TableQueryResult{}, err
	}
	if err := filterDialect(d); err != nil {
		return TableQueryResult{}, err
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, conn.ReadOnly())
	if err != nil {
		return TableQueryResult{}, err
	}
	defer func() { _ = sess.Close() }()
	detail, err := tableDetail(ctx, sess, req.Schema, req.Table)
	if err != nil {
		return TableQueryResult{}, err
	}

	var conds []string
	for _, f := range req.Filters {
		col, err := columnOf(detail, f.Column)
		if err != nil {
			return TableQueryResult{}, err
		}
		if len(f.Values) == 0 && !f.IncludeNull {
			return TableQueryResult{}, errs.Newf(errs.InvalidArgument, "The filter on %q has no values and no NULL.", f.Column).WithDetail("field: filters")
		}
		if len(f.Values) > maxFilterValues {
			return TableQueryResult{}, errs.Newf(errs.InvalidArgument, "A filter holds at most %d values.", maxFilterValues).WithDetail("field: filters")
		}
		ref := quoteIdent(d, col.Name)
		if d == domain.DialectPostgres && textOnly(col.TypeName) {
			ref = "CAST(" + ref + " AS text)" // json and xml have no equality operator
		}
		var parts []string
		if len(f.Values) > 0 {
			lits := make([]string, len(f.Values))
			for i, raw := range f.Values {
				if lits[i], err = filterLiteral(d, col, raw); err != nil {
					return TableQueryResult{}, err
				}
			}
			parts = append(parts, ref+" IN ("+strings.Join(lits, ", ")+")")
		}
		if f.IncludeNull {
			parts = append(parts, ref+" IS NULL")
		}
		if len(parts) == 2 {
			conds = append(conds, "("+parts[0]+" OR "+parts[1]+")")
		} else {
			conds = append(conds, parts[0])
		}
	}
	var order []string
	for _, o := range req.OrderBy {
		col, err := columnOf(detail, o.Column)
		if err != nil {
			return TableQueryResult{}, err
		}
		item := quoteIdent(d, col.Name)
		if o.Desc {
			item += " DESC"
		}
		order = append(order, item)
	}
	out := TableQueryResult{Where: strings.Join(conds, " AND ")}
	out.SQL = "SELECT * FROM " + qualify(d, req.Schema, req.Table)
	if out.Where != "" {
		out.SQL += " WHERE " + out.Where
	}
	if len(order) > 0 {
		out.SQL += " ORDER BY " + strings.Join(order, ", ")
	}
	// The statement is run later by Execute, which asks the Guard again; this check keeps a bug here from ever returning a write.
	if dec, err := guard.Check(req.Caller, c.Mode, d, out.SQL); err != nil || dec.Verdict != guard.Allow || len(dec.Statements) != 1 || !dec.Statements[0].Pageable {
		return TableQueryResult{}, errs.New(errs.Internal, "DBView built a table query the Guard does not treat as one read.")
	}
	return out, nil
}

func textOnly(typeName string) bool {
	t := strings.ToLower(typeName)
	return t == "json" || t == "xml"
}

var (
	numericTypeRe = regexp.MustCompile(`\b(tiny|small|medium|big)?int(eger)?[248]?\b|\bserial[248]?\b|\bbigserial\b|\bnumeric\b|\bdecimal\b|\bdec\b|\bfixed\b|\bfloat[48]?\b|\bdouble\b|\breal\b|\bnumber\b`)
	plainNumberRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

// filterLiteral writes one JSON scalar as a SQL literal for the column. Numbers and numeric-looking text on a
// numeric column are written bare; every other text is quoted and escaped.
func filterLiteral(d domain.Dialect, col domain.ColumnInfo, raw json.RawMessage) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep every digit of a big number
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", errs.Newf(errs.InvalidArgument, "A value for column %q is not JSON.", col.Name).WithDetail("field: filters")
	}
	switch x := v.(type) {
	case nil:
		return "", errs.Newf(errs.InvalidArgument, "Use includeNull for NULL in the filter on column %q.", col.Name).WithDetail("field: filters")
	case bool:
		if d == domain.DialectPostgres {
			return map[bool]string{true: "true", false: "false"}[x], nil
		}
		return map[bool]string{true: "1", false: "0"}[x], nil
	case json.Number:
		return x.String(), nil // the decoder only yields valid JSON numbers
	case string:
		if plainNumberRe.MatchString(x) && numericTypeRe.MatchString(strings.ToLower(col.TypeName)) {
			return x, nil
		}
		return quoteFilterText(d, x)
	}
	return "", errs.Newf(errs.InvalidArgument, "A value for column %q must be a string, a number or a boolean.", col.Name).WithDetail("field: filters")
}

// quoteFilterText writes text so it means the same whatever the server's backslash and NUL handling is.
func quoteFilterText(d domain.Dialect, s string) (string, error) {
	q := strings.ReplaceAll(s, "'", "''")
	switch d {
	case domain.DialectPostgres:
		if strings.IndexByte(s, 0) >= 0 {
			return "", errs.New(errs.NotSupported, "PostgreSQL text cannot hold a NUL character.").WithDetail("field: filters")
		}
		if strings.Contains(s, `\`) { // E'' reads a backslash the same way whatever standard_conforming_strings says
			return "E'" + strings.ReplaceAll(q, `\`, `\\`) + "'", nil
		}
		return "'" + q + "'", nil
	case domain.DialectMySQL, domain.DialectMariaDB:
		if strings.ContainsAny(s, "\\\x00\n\r\x1a") { // NO_BACKSLASH_ESCAPES changes these, so send the bytes
			return "CONVERT(X'" + hex.EncodeToString([]byte(s)) + "' USING utf8mb4)", nil
		}
		return "'" + q + "'", nil
	}
	parts := strings.Split(s, "\x00") // SQLite ends a literal at NUL
	for i, p := range parts {
		parts[i] = "'" + strings.ReplaceAll(p, "'", "''") + "'"
	}
	return strings.Join(parts, " || char(0) || "), nil
}
