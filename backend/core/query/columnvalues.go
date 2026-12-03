package query

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// Limits of ColumnValues.
const (
	DefaultValuesLimit = 200
	MaxValuesLimit     = 1000
)

// ColumnValuesRequest asks for the distinct values of one column. Give a Table (a table or view, in Schema) or an
// SQL text (one SELECT whose result is the source), not both.
type ColumnValuesRequest struct {
	Connection string
	Database   string
	Schema     string
	Table      string
	SQL        string
	Column     string
	Search     string // keeps values whose text contains it, ignoring case
	Limit      int    // default DefaultValuesLimit, at most MaxValuesLimit
	Caller     guard.Caller
	Timeout    time.Duration
}

// ValueCount is one distinct value and how many rows hold it.
type ValueCount struct {
	Value domain.Cell `json:"value"`
	Count int64       `json:"count"`
}

// ColumnValuesResult lists the most frequent values first. NullCount ignores the search.
type ColumnValuesResult struct {
	Values     []ValueCount `json:"values"`
	NullCount  int64        `json:"nullCount"`
	HasMore    bool         `json:"hasMore"`
	Limit      int          `json:"limit"`
	DurationMs int64        `json:"durationMs"`
}

// ColumnValues reads the distinct values of a column with their counts. It runs on its own read-only session
// and builds the SELECT itself: identifiers are quoted and the search text is a bound value. Cancelling ctx
// stops the statement on the server.
func (s *Service) ColumnValues(ctx context.Context, req ColumnValuesRequest) (ColumnValuesResult, error) {
	limit := req.Limit
	switch {
	case limit == 0:
		limit = DefaultValuesLimit
	case limit < 0 || limit > MaxValuesLimit:
		return ColumnValuesResult{}, errs.Newf(errs.InvalidArgument, "The limit must be between 1 and %d.", MaxValuesLimit).WithDetail("field: limit")
	}
	if req.Timeout < 0 {
		return ColumnValuesResult{}, errs.New(errs.InvalidArgument, "The timeout cannot be negative.").WithDetail("field: timeout")
	}
	if req.Column == "" {
		return ColumnValuesResult{}, errs.New(errs.InvalidArgument, "A column is required.").WithDetail("field: column")
	}
	if (req.Table == "") == (req.SQL == "") {
		return ColumnValuesResult{}, errs.New(errs.InvalidArgument, "Give a table or a SQL text, not both and not neither.").WithDetail("field: table")
	}
	if req.Connection == "" {
		return ColumnValuesResult{}, errs.New(errs.InvalidArgument, "A connection is required.").WithDetail("field: connection")
	}
	c, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return ColumnValuesResult{}, err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return ColumnValuesResult{}, err
	}
	if err := filterDialect(d); err != nil {
		return ColumnValuesResult{}, err
	}
	var source string
	if req.SQL != "" {
		st, _, err := s.single(ctx, req.Connection, req.Caller, req.SQL, "Listing values")
		if err != nil {
			return ColumnValuesResult{}, err
		}
		if !st.Pageable {
			return ColumnValuesResult{}, errs.New(errs.InvalidArgument, "Values come from a SELECT, WITH, VALUES or TABLE statement.").WithDetail("field: sql")
		}
		// The newline keeps a trailing line comment in the user's SQL from swallowing the closing parenthesis.
		source = "(" + st.SQL + "\n) AS dbview_src"
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, conn.ReadOnly())
	if err != nil {
		return ColumnValuesResult{}, err
	}
	defer func() { _ = sess.Close() }()
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	if req.Table != "" {
		detail, err := tableDetail(ctx, sess, req.Schema, req.Table)
		if err != nil {
			return ColumnValuesResult{}, err
		}
		if _, err := columnOf(detail, req.Column); err != nil {
			return ColumnValuesResult{}, err
		}
		source = qualify(d, req.Schema, req.Table) + " AS dbview_src"
	}
	start := s.now()
	col := "dbview_src." + quoteIdent(d, req.Column)
	out := ColumnValuesResult{Limit: limit, Values: []ValueCount{}}

	var nulls []domain.Row
	if _, nulls, err = helperRows(ctx, sess, c, d, "SELECT COUNT(*) FROM "+source+" WHERE "+col+" IS NULL"); err != nil {
		return ColumnValuesResult{}, err
	}
	if len(nulls) == 1 && len(nulls[0]) == 1 {
		if out.NullCount, err = cellInt(nulls[0][0]); err != nil {
			return ColumnValuesResult{}, err
		}
	}

	group := col
	for attempt := 0; ; attempt++ {
		sql, args := valuesSQL(d, group, source, req.Search, limit+1)
		_, rows, err := helperRows(ctx, sess, c, d, sql, args...)
		if err != nil {
			// PostgreSQL cannot group json or xml (no equality or ordering operator): group on their text form instead.
			if attempt == 0 && d == domain.DialectPostgres && (strings.Contains(err.Error(), "equality operator") || strings.Contains(err.Error(), "ordering operator")) {
				group = "CAST(" + col + " AS text)"
				continue
			}
			return ColumnValuesResult{}, err
		}
		for _, r := range rows {
			if len(r) != 2 {
				return ColumnValuesResult{}, errs.New(errs.Internal, "The server returned a value list in an unexpected shape.")
			}
			n, err := cellInt(r[1])
			if err != nil {
				return ColumnValuesResult{}, err
			}
			out.Values = append(out.Values, ValueCount{Value: r[0], Count: n})
		}
		break
	}
	if len(out.Values) > limit {
		out.Values, out.HasMore = out.Values[:limit], true
	}
	out.DurationMs = s.now().Sub(start).Milliseconds()
	return out, nil
}

// valuesSQL builds the grouped SELECT. The search is a bound value; % _ and the escape character are literal in it.
func valuesSQL(d domain.Dialect, group, source, search string, limit int) (string, []domain.Cell) {
	text := "TEXT"
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		text = "CHAR"
	}
	var args []domain.Cell
	where := group + " IS NOT NULL"
	if search != "" {
		ph := "?"
		if d == domain.DialectPostgres {
			ph = "$1"
		}
		where += " AND LOWER(CAST(" + group + " AS " + text + ")) LIKE LOWER(" + ph + ") ESCAPE '!'"
		args = append(args, domain.Text("%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)+"%"))
	}
	return "SELECT " + group + " AS dbview_value, COUNT(*) AS dbview_count FROM " + source + " WHERE " + where +
		" GROUP BY " + group + " ORDER BY dbview_count DESC, dbview_value LIMIT " + strconv.Itoa(limit), args
}

// filterDialect says whether the value list and the table filter work on d: they bind values or write literals,
// which the JDBC bridge (SQL Server, Oracle) cannot do yet.
func filterDialect(d domain.Dialect) error {
	switch d {
	case domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite:
		return nil
	}
	return errs.Newf(errs.NotSupported, "Column values and table filters are not available for %s databases yet.", d).
		WithHint("Filter with a WHERE clause in the query instead.")
}

// tableDetail reads a table, or a view when there is no such table.
func tableDetail(ctx context.Context, sess driver.Session, schema, name string) (domain.TableDetail, error) {
	ref := domain.ObjectRef{Schema: schema, Name: name, Kind: domain.KindTable}
	detail, err := sess.Meta().Table(ctx, ref)
	if errs.CodeOf(err) == errs.NotFound {
		ref.Kind = domain.KindView
		if d2, err2 := sess.Meta().Table(ctx, ref); err2 == nil {
			return d2, nil
		}
	}
	return detail, err
}

// columnOf finds a column of a table by its exact name.
func columnOf(t domain.TableDetail, name string) (domain.ColumnInfo, error) {
	for _, c := range t.Columns {
		if c.Name == name {
			return c, nil
		}
	}
	return domain.ColumnInfo{}, errs.Newf(errs.InvalidArgument, "The table %q has no column %q.", t.Ref.Name, name).WithDetail("field: column")
}

func quoteIdent(d domain.Dialect, name string) string {
	if d == domain.DialectMySQL || d == domain.DialectMariaDB {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func qualify(d domain.Dialect, schema, name string) string {
	if schema == "" {
		return quoteIdent(d, name)
	}
	return quoteIdent(d, schema) + "." + quoteIdent(d, name)
}
