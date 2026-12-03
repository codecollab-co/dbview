package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// kindOf guesses a column's kind from its declared type with SQLite's own
// affinity rules. SQLite stores any value in any column, so this is only a hint
// for alignment; every cell carries the kind of its actual value.
func kindOf(decl string) domain.CellKind {
	d := strings.ToUpper(decl)
	switch {
	case d == "":
		return domain.CellOther
	case d == "JSON":
		return domain.CellJSON
	case strings.Contains(d, "DATE") || strings.Contains(d, "TIME"):
		return domain.CellTime
	case strings.Contains(d, "INT"):
		return domain.CellInt
	case strings.Contains(d, "CHAR") || strings.Contains(d, "CLOB") || strings.Contains(d, "TEXT"):
		return domain.CellText
	case strings.Contains(d, "BLOB"):
		return domain.CellBytes
	case strings.Contains(d, "REAL") || strings.Contains(d, "FLOA") || strings.Contains(d, "DOUB"):
		return domain.CellFloat
	}
	return domain.CellOther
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
	rows, err := s.conn.QueryContext(ctx, st.SQL, args...)
	if err != nil {
		s.mu.Unlock()
		return nil, queryErr(ctx, err)
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		_ = rows.Close()
		s.mu.Unlock()
		return nil, queryErr(ctx, err)
	}
	cols := make([]domain.Column, len(types))
	for i, t := range types {
		decl := t.DatabaseTypeName()
		typeName := strings.ToLower(decl)
		if typeName == "" { // an aggregate or any expression has no declared type
			typeName = "expression"
		}
		cols[i] = domain.Column{Position: i + 1, Name: t.Name(), TypeName: typeName, Kind: kindOf(decl)}
	}
	vals := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	return &cursor{s: s, rows: rows, ctx: ctx, cols: cols, vals: vals, dest: dest, sql: st.SQL}, nil
}

// queryErr prefers the caller's own cancellation over the library's wording for it.
func queryErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return errs.From(cerr)
	}
	return mapErr(err, false)
}

// WrapPage implements driver.Pager.
func (s *session) WrapPage(sql string, limit, offset int) string {
	return fmt.Sprintf("SELECT * FROM (%s) AS _dbview_page LIMIT %d OFFSET %d", strings.TrimRight(sql, "; \t\r\n"), limit, offset)
}

type cursor struct {
	s        *session
	rows     *sql.Rows
	ctx      context.Context // the caller's context, to tell a cancel from a failure
	cols     []domain.Column
	vals     []any
	dest     []any
	sql      string
	done     bool
	closed   bool
	affected int64
	counted  bool
	// pending is set when Next gave up on a read that was still running; see Next.
	pending chan struct{}
}

func (c *cursor) Columns() []domain.Column { return c.cols }

// cancelGrace is how long Next waits for an interrupted read to end before returning anyway.
const cancelGrace = 250 * time.Millisecond

type batch struct {
	rows []domain.Row
	done bool
	err  error
}

// Next reads on its own goroutine so that a cancel is answered at once. The
// library can interrupt a statement only until its first row is ready; a later
// step (a selective scan over a big table, say) cannot be stopped, so waiting for
// it would leave the Stop button dead for as long as the scan takes. When the
// context ends first, Next returns CANCELLED and the read finishes in the
// background; the session stays busy (SESSION_BUSY) until it has.
func (c *cursor) Next(max int) ([]domain.Row, bool, error) {
	// pending first: after a give-up the background read still owns done.
	if c.pending != nil || c.done || c.closed {
		return nil, true, nil
	}
	got := make(chan batch, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		var b batch
		b.rows, b.done, b.err = c.read(max)
		got <- b
	}()
	select {
	case b := <-got:
		return b.rows, b.done, b.err
	case <-c.ctx.Done():
		// A read between rows notices the cancel by itself; give it a moment before giving up on it.
		grace := time.NewTimer(cancelGrace)
		defer grace.Stop()
		select {
		case <-got:
		case <-grace.C:
			c.pending = finished
		}
		return nil, true, errs.From(c.ctx.Err())
	}
}

func (c *cursor) read(max int) ([]domain.Row, bool, error) {
	out := make([]domain.Row, 0, min(max, 256))
	for len(out) < max {
		if !c.rows.Next() {
			return out, true, c.finish()
		}
		if err := c.rows.Scan(c.dest...); err != nil {
			c.done = true
			return out, true, queryErr(c.ctx, err)
		}
		row := make(domain.Row, len(c.vals))
		for i, v := range c.vals {
			row[i] = toCell(c.cols[i].Kind, v)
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
	if len(c.cols) == 0 && countsRows(c.sql) {
		var n int64
		if err := c.s.conn.QueryRowContext(context.Background(), `SELECT changes()`).Scan(&n); err == nil {
			c.affected, c.counted = n, true
		}
	}
	return nil
}

// countsRows reports whether a statement without a result set reports changed rows.
// changes() keeps its last value across other statements, so it is read only after these.
func countsRows(sql string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(sql), " ")
	switch strings.ToUpper(word) {
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "WITH":
		return true
	}
	return false
}

func (c *cursor) RowsAffected() (int64, bool) {
	if c.pending != nil {
		return 0, false
	}
	return c.affected, c.done && c.counted
}

func (c *cursor) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	release := func() {
		_ = c.rows.Close() // stops the statement; unread rows are never fetched
		c.s.mu.Unlock()
	}
	if c.pending != nil {
		go func() { <-c.pending; release() }()
	} else {
		release()
	}
	return nil // abandoning a statement is not an error
}

// toCell converts one value by its actual type.
func toCell(colKind domain.CellKind, v any) domain.Cell {
	switch x := v.(type) {
	case nil:
		return domain.Null()
	case int64:
		return domain.Int(x)
	case float64:
		return domain.Float(x)
	case bool:
		return domain.Bool(x)
	case string:
		kind := domain.CellText
		if colKind == domain.CellJSON {
			kind = domain.CellJSON
		}
		return domain.TextCell(kind, []byte(x), domain.MaxCellBytes)
	case []byte:
		return domain.BytesCell(x, domain.MaxCellBytes)
	case time.Time:
		// The library turns text in DATE, DATETIME and TIMESTAMP columns into a time,
		// so the stored text form is lost; show it the way SQLite writes times.
		return domain.Cell{Kind: domain.CellTime, Text: formatTime(x)}
	}
	return domain.Cell{Kind: domain.CellOther, Text: fmt.Sprint(v)}
}

func formatTime(t time.Time) string {
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 && t.Location() == time.UTC {
		return t.Format("2006-01-02")
	}
	if t.Location() == time.UTC {
		return t.Format("2006-01-02 15:04:05.999999999")
	}
	return t.Format("2006-01-02 15:04:05.999999999-07:00")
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
