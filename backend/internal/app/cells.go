package app

import (
	"context"
	"io"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

// Origin says where an execution came from: its connection, database, schema and statement. Count and cell
// reads use it to open their own session, so they never wait for the session that holds the result.
func (e *Execution) Origin() (c domain.Connection, catalog, schema, sql string) {
	si := e.sess.Info()
	return e.conn, si.Catalog, si.Schema, e.sql
}

// PageSize is the page size of the execution (the chunk the UI reads for a streamed one).
func (e *Execution) PageSize() int { return e.pageSize }

// Columns returns the result columns, with their source tables where known.
func (e *Execution) Columns() []domain.Column {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]domain.Column(nil), e.cols...)
}

// RowAt returns one row of the result: from the buffer for a streamed result, by reading its page again for a
// paged one. A row that was dropped to save memory is NOT_SUPPORTED, a row past the end is NOT_FOUND.
func (e *Execution) RowAt(ctx context.Context, row int) (domain.Row, error) {
	if row < 0 {
		return nil, errs.New(errs.InvalidArgument, "The row number starts at 0.").WithDetail("field: row")
	}
	var pg Page
	var err error
	if e.mode == "paged" {
		pg, err = e.GetPage(ctx, row/e.pageSize+1)
	} else {
		pg, err = e.Fetch(ctx, row, 1)
	}
	if err != nil {
		return nil, err
	}
	i := row - pg.FirstRow
	if i < 0 || i >= len(pg.Rows) {
		return nil, errs.New(errs.NotFound, "The result has no such row.").WithDetail("field: row")
	}
	return pg.Rows[i], nil
}

// ReadCell writes the whole value of one cell of an execution to w, reading it again from the table when the
// result only holds a shortened copy. It runs on its own read-only session.
func (a *App) ReadCell(ctx context.Context, ex *Execution, row, col int, w io.Writer) (query.CellRead, error) {
	r, err := ex.RowAt(ctx, row)
	if err != nil {
		return query.CellRead{}, err
	}
	cols := ex.Columns()
	c, catalog, schema, _ := ex.Origin()
	dialect, err := a.Connections.Dialect(c)
	if err != nil {
		return query.CellRead{}, err
	}
	if col < 0 || col >= len(r) {
		return query.CellRead{}, errs.New(errs.InvalidArgument, "That column is not in the result.").WithDetail("field: col")
	}
	if !r[col].Truncated { // the result holds all of it: no second session needed
		return query.ReadFullCell(ctx, nil, c, dialect, cols, r, col, w)
	}
	sess, err := a.Connections.Open(ctx, c, catalog, schema, conn.ReadOnly())
	if err != nil {
		return query.CellRead{}, err
	}
	defer func() { _ = sess.Close() }()
	return query.ReadFullCell(ctx, sess, c, dialect, cols, r, col, w)
}
