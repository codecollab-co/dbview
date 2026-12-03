package pg

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// kindByOID maps PostgreSQL type ids to cell kinds. It is explicit on purpose:
// a type missing here becomes CellOther and shows the server's own text, never
// a silent guess. Results are requested in text format, so the text of every
// value is exactly what psql would print.
var kindByOID = map[uint32]domain.CellKind{
	16:   domain.CellBool,    // bool
	18:   domain.CellText,    // "char"
	19:   domain.CellText,    // name
	20:   domain.CellInt,     // int8
	21:   domain.CellInt,     // int2
	23:   domain.CellInt,     // int4
	25:   domain.CellText,    // text
	26:   domain.CellInt,     // oid
	114:  domain.CellJSON,    // json
	142:  domain.CellText,    // xml
	700:  domain.CellFloat,   // float4
	701:  domain.CellFloat,   // float8
	1042: domain.CellText,    // bpchar
	1043: domain.CellText,    // varchar
	1082: domain.CellTime,    // date
	1083: domain.CellTime,    // time
	1114: domain.CellTime,    // timestamp
	1184: domain.CellTime,    // timestamptz
	1186: domain.CellTime,    // interval
	1266: domain.CellTime,    // timetz
	1700: domain.CellDecimal, // numeric
	2950: domain.CellText,    // uuid
	3802: domain.CellJSON,    // jsonb
	17:   domain.CellBytes,   // bytea
}

// Query starts a statement. See driver.Session.Query for the contract.
func (s *session) Query(ctx context.Context, st driver.Statement) (driver.Cursor, error) {
	if !s.mu.TryLock() {
		return nil, errs.New(errs.SessionBusy, "The session is still running another statement.").
			WithHint("Wait for it to finish or cancel it.")
	}
	// The cursor owns the cancel function: Close uses it to stop an unfinished statement without reading the rest.
	qctx, cancel := context.WithCancel(ctx)
	// QueryExecModeExec: one round trip, text results, no cached statements. Cached
	// statements break with "cached plan must not change result type" after DDL.
	args := make([]any, len(st.Args)+1)
	args[0] = pgx.QueryExecModeExec
	for i, a := range st.Args {
		args[i+1] = driver.TextArg(a)
	}
	rows, err := s.conn.Query(qctx, st.SQL, args...)
	if err != nil {
		cancel()
		s.mu.Unlock()
		return nil, mapErr(err, false)
	}
	cols, oids := s.describe(rows.FieldDescriptions())
	return &cursor{s: s, rows: rows, cancel: cancel, cols: cols, oids: oids, ctx: ctx}, nil
}

// pseudoTypes names the built-in types pgx has no codec for, so a column shows "void" instead of "oid:2278".
var pseudoTypes = map[uint32]string{705: "unknown", 2249: "record", 2278: "void"}

// describe builds the column list from the result's field descriptions.
func (s *session) describe(fds []pgconn.FieldDescription) ([]domain.Column, []uint32) {
	cols := make([]domain.Column, len(fds))
	oids := make([]uint32, len(fds))
	for i, fd := range fds {
		kind, ok := kindByOID[fd.DataTypeOID]
		if !ok {
			kind = domain.CellOther
		}
		name := "oid:" + strconv.FormatUint(uint64(fd.DataTypeOID), 10)
		if t, found := s.conn.TypeMap().TypeForOID(fd.DataTypeOID); found {
			name = t.Name
		} else if known, ok := pseudoTypes[fd.DataTypeOID]; ok {
			name = known
		}
		cols[i] = domain.Column{Position: i + 1, Name: fd.Name, TypeName: name, Kind: kind}
		oids[i] = fd.DataTypeOID
	}
	return cols, oids
}

// WrapPage implements driver.Pager.
func (s *session) WrapPage(sql string, limit, offset int) string {
	return fmt.Sprintf("SELECT * FROM (%s) AS _dbview_page LIMIT %d OFFSET %d", strings.TrimRight(sql, "; \t\r\n"), limit, offset)
}

type cursor struct {
	s      *session
	rows   pgx.Rows
	cancel context.CancelFunc
	ctx    context.Context // the caller's context, to tell a cancel from a failure
	cols   []domain.Column
	oids   []uint32
	done   bool
	closed bool
	tag    pgconn.CommandTag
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
		raw := c.rows.RawValues()
		row := make(domain.Row, len(raw))
		for i, v := range raw {
			row[i] = toCell(c.cols[i].Kind, v)
		}
		out = append(out, row)
	}
	return out, false, nil
}

// finish ends a statement that ran to completion (or failed).
func (c *cursor) finish() error {
	c.done = true
	c.rows.Close()
	c.tag = c.rows.CommandTag()
	err := c.rows.Err()
	if err == nil {
		return nil
	}
	if cerr := c.ctx.Err(); cerr != nil {
		return errs.From(cerr) // the caller cancelled or its deadline passed: report that, not the server's wording
	}
	return mapErr(err, false)
}

func (c *cursor) RowsAffected() (int64, bool) {
	if !c.done || (!c.tag.Insert() && !c.tag.Update() && !c.tag.Delete() && !strings.HasPrefix(c.tag.String(), "MERGE") && !strings.HasPrefix(c.tag.String(), "COPY")) {
		return 0, false
	}
	return c.tag.RowsAffected(), true
}

func (c *cursor) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	if !c.done {
		// Stop the statement on the server first; Close would otherwise read every remaining row.
		c.cancel()
	}
	c.rows.Close()
	c.cancel()
	c.s.mu.Unlock()
	return nil // abandoning a statement is not an error
}

// toCell converts one text-format value. A value that does not parse as its
// declared kind is kept as text rather than dropped.
func toCell(kind domain.CellKind, raw []byte) domain.Cell {
	if raw == nil {
		return domain.Null()
	}
	switch kind {
	case domain.CellBool:
		return domain.Bool(len(raw) > 0 && raw[0] == 't')
	case domain.CellInt:
		if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
			return domain.Int(n)
		}
	case domain.CellFloat:
		if f, err := strconv.ParseFloat(string(raw), 64); err == nil {
			return domain.Float(f)
		}
	case domain.CellBytes:
		// Text format is \x followed by hex; two hex digits per byte.
		size := int64(0)
		if len(raw) >= 2 {
			size = int64(len(raw)-2) / 2
		}
		cell := domain.TextCell(domain.CellBytes, raw, 2*domain.MaxCellBytes+2)
		cell.Size = size
		return cell
	}
	return domain.TextCell(kind, raw, domain.MaxCellBytes)
}
