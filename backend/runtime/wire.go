package runtime

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// The wire forms below exist because a few core types do not survive JSON: a
// Cell prints as a plain value and loses its kind, Verdict and Kind print as
// names and cannot be read back, a Secret prints as a placeholder, and the
// failure of a TestReport is hidden.

type wireError struct {
	Code       errs.Code `json:"code"`
	Message    string    `json:"message"`
	Detail     string    `json:"detail,omitempty"`
	Hint       string    `json:"hint,omitempty"`
	NextAction string    `json:"nextAction,omitempty"`
	Risk       string    `json:"risk,omitempty"`
	Retryable  bool      `json:"retryable,omitempty"`
}

func toWireError(err error) *wireError {
	e := errs.From(err)
	return &wireError{Code: e.Code, Message: e.Message, Detail: e.Detail, Hint: e.Hint, NextAction: e.NextAction, Risk: e.Risk, Retryable: e.Retryable}
}

func (w *wireError) err() *errs.Error {
	return &errs.Error{Code: w.Code, Message: w.Message, Detail: w.Detail, Hint: w.Hint, NextAction: w.NextAction, Risk: w.Risk, Retryable: w.Retryable}
}

type wireCell struct {
	K  uint8  `json:"k"`
	T  string `json:"t,omitempty"`
	I  int64  `json:"i,omitempty"`
	F  string `json:"f,omitempty"` // text, because NaN and Inf are not JSON numbers
	B  bool   `json:"b,omitempty"`
	Tr bool   `json:"tr,omitempty"`
	S  int64  `json:"s,omitempty"`
}

func toWireCell(c domain.Cell) wireCell {
	w := wireCell{K: uint8(c.Kind), T: c.Text, I: c.Int, B: c.Bool, Tr: c.Truncated, S: c.Size}
	if c.Kind == domain.CellFloat {
		w.F = strconv.FormatFloat(c.Float, 'g', -1, 64)
	}
	return w
}

func (w wireCell) cell() domain.Cell {
	c := domain.Cell{Kind: domain.CellKind(w.K), Text: w.T, Int: w.I, Bool: w.B, Truncated: w.Tr, Size: w.S}
	if w.F != "" {
		c.Float, _ = strconv.ParseFloat(w.F, 64) // written by FormatFloat, so it parses
	}
	return c
}

type wireStatement struct {
	Index          int             `json:"index"`
	SQL            string          `json:"sql"`
	Kind           string          `json:"kind"`
	Verdict        string          `json:"verdict"`
	Reason         string          `json:"reason,omitempty"`
	Approved       bool            `json:"approved,omitempty"`
	Executed       bool            `json:"executed"`
	Columns        []wireColumn    `json:"columns"`
	Rows           [][]wireCell    `json:"rows"`
	RowCount       int             `json:"rowCount"`
	HasMore        bool            `json:"hasMore"`
	Page           *query.PageInfo `json:"page,omitempty"`
	RowsAffected   *int64          `json:"rowsAffected,omitempty"`
	TruncatedCells int             `json:"truncatedCells,omitempty"`
	DurationMs     int64           `json:"durationMs"`
}

// wireColumn carries a column with its kind as a number; Column.Kind prints as a name.
type wireColumn struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	TypeName string `json:"typeName"`
	Kind     uint8  `json:"kind"`
	// Source of the column when known (add-only: an older peer simply leaves them out).
	Schema     string `json:"schema,omitempty"`
	Table      string `json:"table,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
}

type wireRunResult struct {
	Statements []wireStatement `json:"statements"`
	DryRun     bool            `json:"dryRun,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"`
}

func toWireRun(r query.RunResult) wireRunResult {
	out := wireRunResult{DryRun: r.DryRun, Warnings: r.Warnings}
	if r.Statements != nil { // keep nil as nil, so both modes return the same value
		out.Statements = make([]wireStatement, len(r.Statements))
	}
	for i, s := range r.Statements {
		w := wireStatement{
			Index: s.Index, SQL: s.SQL, Kind: s.Kind.String(), Verdict: s.Verdict.String(), Reason: s.Reason, Approved: s.Approved, Executed: s.Executed,
			RowCount: s.RowCount, HasMore: s.HasMore, Page: s.Page, RowsAffected: s.RowsAffected,
			TruncatedCells: s.TruncatedCells, DurationMs: s.DurationMs,
			Rows: make([][]wireCell, len(s.Rows)), Columns: make([]wireColumn, len(s.Columns)),
		}
		for j, c := range s.Columns {
			w.Columns[j] = wireColumn{Position: c.Position, Name: c.Name, TypeName: c.TypeName, Kind: uint8(c.Kind), Schema: c.Schema, Table: c.Table, SourceName: c.SourceName}
		}
		for j, row := range s.Rows {
			w.Rows[j] = make([]wireCell, len(row))
			for k, c := range row {
				w.Rows[j][k] = toWireCell(c)
			}
		}
		out.Statements[i] = w
	}
	return out
}

func (w wireRunResult) result() query.RunResult {
	out := query.RunResult{DryRun: w.DryRun, Warnings: w.Warnings}
	if w.Statements != nil {
		out.Statements = make([]query.StatementResult, len(w.Statements))
	}
	for i, s := range w.Statements {
		st := query.StatementResult{
			Index: s.Index, SQL: s.SQL, Kind: parseKind(s.Kind), Verdict: parseVerdict(s.Verdict), Reason: s.Reason, Approved: s.Approved,
			Executed: s.Executed, Columns: make([]domain.Column, len(s.Columns)), Rows: make([]domain.Row, len(s.Rows)),
			RowCount: s.RowCount, HasMore: s.HasMore, Page: s.Page, RowsAffected: s.RowsAffected,
			TruncatedCells: s.TruncatedCells, DurationMs: s.DurationMs,
		}
		for j, c := range s.Columns {
			st.Columns[j] = domain.Column{Position: c.Position, Name: c.Name, TypeName: c.TypeName, Kind: domain.CellKind(c.Kind), Schema: c.Schema, Table: c.Table, SourceName: c.SourceName}
		}
		for j, row := range s.Rows {
			st.Rows[j] = make(domain.Row, len(row))
			for k, c := range row {
				st.Rows[j][k] = c.cell()
			}
		}
		out.Statements[i] = st
	}
	return out
}

func parseKind(s string) guard.Kind {
	for k := guard.KindRead; k <= guard.KindUnknown; k++ {
		if k.String() == s {
			return k
		}
	}
	return guard.KindUnknown
}

func parseVerdict(s string) guard.Verdict {
	for v := guard.Allow; v <= guard.Block; v++ {
		if v.String() == s {
			return v
		}
	}
	return guard.Block // an unknown verdict must never read as allowed
}

type saveParams struct {
	Connection        domain.Connection `json:"connection"`
	Password          *string           `json:"password,omitempty"`
	ExpectedUpdatedAt *time.Time        `json:"expectedUpdatedAt,omitempty"`
}

func (p saveParams) input() conn.SaveInput {
	in := conn.SaveInput{Connection: p.Connection, ExpectedUpdatedAt: p.ExpectedUpdatedAt}
	if p.Password != nil {
		s := domain.Secret(*p.Password)
		in.Password = &s
	}
	return in
}

type testReport struct {
	OK      bool               `json:"ok"`
	Steps   []conn.TestStep    `json:"steps"`
	Server  *driver.ServerInfo `json:"server,omitempty"`
	Failure *wireError         `json:"failure,omitempty"`
}

func toWireReport(r conn.TestReport) testReport {
	w := testReport{OK: r.OK, Steps: r.Steps, Server: r.Server}
	if r.Failure != nil {
		w.Failure = toWireError(r.Failure)
	}
	return w
}

func (w testReport) report() conn.TestReport {
	r := conn.TestReport{OK: w.OK, Steps: w.Steps, Server: w.Server}
	if w.Failure != nil {
		r.Failure = w.Failure.err()
	}
	return r
}

// envelope is every response from the socket.
type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *wireError      `json:"error,omitempty"`
}
