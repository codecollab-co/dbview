package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// kindOf maps a MySQL column type name to a cell kind. A type missing here
// becomes CellOther and shows the server's own text, never a silent guess.
func kindOf(typeName string) domain.CellKind {
	name := strings.TrimPrefix(typeName, "UNSIGNED ")
	switch {
	case name == "TINYINT" || name == "SMALLINT" || name == "MEDIUMINT" || name == "INT" || name == "BIGINT" || name == "YEAR":
		return domain.CellInt
	case name == "FLOAT" || name == "DOUBLE":
		return domain.CellFloat
	case name == "DECIMAL":
		return domain.CellDecimal
	case name == "CHAR" || name == "VARCHAR" || name == "ENUM" || name == "SET" || strings.HasSuffix(name, "TEXT"):
		return domain.CellText
	case name == "BINARY" || name == "VARBINARY" || name == "BIT" || strings.HasSuffix(name, "BLOB"):
		return domain.CellBytes
	case name == "DATE" || name == "DATETIME" || name == "TIMESTAMP" || name == "TIME":
		return domain.CellTime
	case name == "JSON":
		return domain.CellJSON
	}
	return domain.CellOther
}

// watcher stops the running statement with KILL QUERY when its context ends.
type watcher struct {
	stopCh chan struct{}
	done   chan struct{}
	once   sync.Once
	// fired is set when the context ended and a kill was sent. Some statements
	// (SLEEP) end normally when killed, so a clean finish after a kill still
	// has to be reported as cancelled.
	fired atomic.Bool
}

func (s *session) watch(ctx context.Context) *watcher {
	w := &watcher{stopCh: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		select {
		case <-ctx.Done():
			w.fired.Store(true)
			s.kill()
		case <-w.stopCh:
		}
	}()
	return w
}

// stop ends the watcher and waits for a kill that is already under way, so it
// cannot land on the next statement.
func (w *watcher) stop() {
	w.once.Do(func() { close(w.stopCh) })
	<-w.done
}

// Query starts a statement. See driver.Session.Query for the contract.
func (s *session) Query(ctx context.Context, st driver.Statement) (driver.Cursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, errs.From(err)
	}
	if !s.mu.TryLock() {
		return nil, errs.New(errs.SessionBusy, "The session is still running another statement.").
			WithHint("Wait for it to finish or cancel it.")
	}
	args, err := bindArgs(st.Args)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w := s.watch(ctx)
	// The library gets a context that never ends: its own cancellation closes the
	// connection. The watcher cancels with KILL QUERY instead.
	rows, err := s.conn.QueryContext(context.Background(), st.SQL, args...)
	if err != nil {
		w.stop()
		s.mu.Unlock()
		return nil, queryErr(ctx, err)
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		_ = rows.Close()
		w.stop()
		s.mu.Unlock()
		return nil, queryErr(ctx, err)
	}
	cols := make([]domain.Column, len(types))
	for i, t := range types {
		name := t.DatabaseTypeName()
		cols[i] = domain.Column{Position: i + 1, Name: t.Name(), TypeName: strings.ToLower(name), Kind: kindOf(name)}
	}
	raws := make([]sql.RawBytes, len(cols))
	dest := make([]any, len(cols))
	for i := range raws {
		dest[i] = &raws[i]
	}
	return &cursor{s: s, rows: rows, w: w, ctx: ctx, cols: cols, raws: raws, dest: dest, sql: st.SQL}, nil
}

// queryErr prefers the caller's own cancellation over the server's wording for it.
func queryErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return errs.From(cerr)
	}
	return mapErr(err, false)
}

// WrapPage implements driver.Pager. The statement is parenthesised and limited from outside, never
// selected from: MariaDB drops the ORDER BY of a derived table that has no LIMIT of its own, and a
// derived table also rejects duplicate column names. MariaDB takes no WITH inside parentheses, so
// there the limit goes after the CTE list: WITH ... (SELECT ...) LIMIT.
func (s *session) WrapPage(sql string, limit, offset int) string {
	body := strings.TrimRight(sql, "; \t\r\n")
	head, query := "", body
	if s.mariadb {
		if at := mainSelect(body); at > 0 {
			head, query = body[:at], body[at:]
		}
	}
	return fmt.Sprintf("%s(%s\n) LIMIT %d OFFSET %d", head, query, limit, offset)
}

// mainSelect returns where the main SELECT of a WITH statement starts, or -1 when sql does not
// start with WITH. Common table expressions sit inside parentheses, so it is the first SELECT
// outside them. Strings, quoted names and comments are skipped.
func mainSelect(sql string) int {
	depth, first := 0, true
	for i := 0; i < len(sql); {
		switch c := sql[i]; {
		case c == '#' || strings.HasPrefix(sql[i:], "-- ") || strings.HasPrefix(sql[i:], "--\n"):
			i += strings.IndexByte(sql[i:]+"\n", '\n')
		case strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				return -1
			}
			i += end + 4
		case c == '\'' || c == '"' || c == '`':
			i++
			for i < len(sql) && sql[i] != c {
				if sql[i] == '\\' && c != '`' {
					i++
				}
				i++
			}
			i++
		case c == '(':
			depth++
			i++
		case c == ')':
			depth--
			i++
		case c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80:
			start := i
			for i < len(sql) && (sql[i] == '_' || sql[i] == '$' || sql[i] >= '0' && sql[i] <= '9' || sql[i] >= 'a' && sql[i] <= 'z' || sql[i] >= 'A' && sql[i] <= 'Z' || sql[i] >= 0x80) {
				i++
			}
			word := strings.ToUpper(sql[start:i])
			switch {
			case first && word != "WITH":
				return -1
			case !first && depth == 0 && word == "SELECT":
				return start
			}
			first = false
		default:
			i++
		}
	}
	return -1
}

type cursor struct {
	s        *session
	rows     *sql.Rows
	w        *watcher
	ctx      context.Context // the caller's context, to tell a cancel from a failure
	cols     []domain.Column
	raws     []sql.RawBytes
	dest     []any
	sql      string
	done     bool
	closed   bool
	affected int64
	counted  bool
}

func (c *cursor) Columns() []domain.Column { return c.cols }

func (c *cursor) Next(max int) ([]domain.Row, bool, error) {
	if c.done || c.closed {
		return nil, true, nil
	}
	out := make([]domain.Row, 0, min(max, 256))
	for len(out) < max {
		if !c.rows.Next() {
			return out, true, c.finish()
		}
		if err := c.rows.Scan(c.dest...); err != nil {
			c.done = true
			return out, true, queryErr(c.ctx, err)
		}
		row := make(domain.Row, len(c.raws))
		for i, raw := range c.raws {
			row[i] = toCell(c.cols[i].Kind, raw)
		}
		out = append(out, row)
	}
	return out, false, nil
}

// finish ends a statement that ran to completion (or failed).
func (c *cursor) finish() error {
	c.done = true
	err := c.rows.Err()
	_ = c.rows.Close()
	if err != nil {
		return queryErr(c.ctx, err)
	}
	if c.w.fired.Load() {
		return errs.From(c.ctx.Err())
	}
	if len(c.cols) == 0 && countsRows(c.sql) {
		var n int64
		if err := c.s.conn.QueryRowContext(context.Background(), `SELECT ROW_COUNT()`).Scan(&n); err == nil && n >= 0 {
			c.affected, c.counted = n, true
		}
	}
	return nil
}

// countsRows reports whether a statement without a result set reports affected rows.
func countsRows(sql string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(sql), " ")
	switch strings.ToUpper(word) {
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "WITH", "LOAD":
		return true
	}
	return false
}

func (c *cursor) RowsAffected() (int64, bool) { return c.affected, c.done && c.counted }

func (c *cursor) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	if !c.done {
		// Stop the statement on the server first; closing the rows would otherwise read every remaining row.
		c.s.kill()
	}
	_ = c.rows.Close()
	c.w.stop()
	c.s.mu.Unlock()
	return nil // abandoning a statement is not an error
}

// toCell converts one text-protocol value. A value that does not parse as its
// declared kind is kept as text rather than dropped.
func toCell(kind domain.CellKind, raw sql.RawBytes) domain.Cell {
	if raw == nil {
		return domain.Null()
	}
	switch kind {
	case domain.CellInt:
		if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
			return domain.Int(n)
		}
		return domain.Decimal(string(raw)) // an unsigned value above the int64 range keeps every digit
	case domain.CellFloat:
		if f, err := strconv.ParseFloat(string(raw), 64); err == nil {
			return domain.Float(f)
		}
	case domain.CellBytes:
		return domain.BytesCell(raw, domain.MaxCellBytes) // hex, like PostgreSQL's \x form
	}
	return domain.TextCell(kind, raw, domain.MaxCellBytes)
}

// bindArgs converts argument cells to the values the library binds.
func bindArgs(cells []domain.Cell) ([]any, error) {
	out := make([]any, len(cells))
	for i, c := range cells {
		switch c.Kind {
		case domain.CellNull:
		case domain.CellBool:
			out[i] = int64(0)
			if c.Bool {
				out[i] = int64(1)
			}
		case domain.CellInt:
			out[i] = c.Int
		case domain.CellFloat:
			if math.IsNaN(c.Float) || math.IsInf(c.Float, 0) {
				return nil, errs.New(errs.InvalidArgument, "MySQL cannot store NaN or infinity.")
			}
			out[i] = c.Float
		case domain.CellBytes:
			b, err := driver.HexBytes(c)
			if err != nil {
				return nil, err
			}
			out[i] = b
		default:
			out[i] = c.Text
		}
	}
	return out, nil
}
