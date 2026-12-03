package transfer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver"
)

// exportChunk is how many rows are read from the cursor at once; it bounds memory for any table size.
const exportChunk = 1000

// ExportResult is the summary stored on a finished export task.
type ExportResult struct {
	Path      string   `json:"path"`
	Rows      int64    `json:"rows"`
	Bytes     int64    `json:"bytes"`
	SHA256    string   `json:"sha256"`
	Truncated bool     `json:"truncated,omitempty"` // stopped at the spreadsheet's row limit
	Warnings  []string `json:"warnings,omitempty"`
}

// exportPlan is the query an export runs and the columns it keeps.
type exportPlan struct {
	sql    string
	keep   []string // column subset for a query source; nil keeps all
	detail *domain.TableDetail
	name   string // source table name, when there is one
}

func (s *Service) runExport(ctx context.Context, h *task.Handle) error {
	var spec ExportSpec
	if err := h.Spec(&spec); err != nil {
		return err
	}
	c, err := s.conns.Get(ctx, spec.Connection)
	if err != nil {
		return err
	}
	dialect, err := s.conns.Dialect(c)
	if err != nil {
		return err
	}
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema, conn.ReadOnly()) // an export never writes
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()

	plan, err := s.planExport(ctx, sess, c, dialect, spec)
	if err != nil {
		return err
	}
	cur, err := sess.Query(ctx, driver.Statement{SQL: plan.sql})
	if err != nil {
		return err
	}
	defer func() { _ = cur.Close() }()
	cols := cur.Columns()
	var first []domain.Row // a driver may report the columns, or the statement's error, only with the first rows
	var firstDone, haveFirst bool
	if len(cols) == 0 {
		if first, firstDone, err = cur.Next(exportChunk); err != nil {
			return err
		}
		if cols = cur.Columns(); len(cols) == 0 {
			return errs.New(errs.InvalidArgument, "The statement returns no columns to export.")
		}
		haveFirst = true
	}
	pick, cols, err := projection(cols, plan.keep)
	if err != nil {
		return err
	}

	out, err := newSink(spec.Path, spec.Options.Encoding, spec.Options.Gzip, spec.Options.Overwrite)
	if err != nil {
		return err
	}
	w, err := s.newWriter(ctx, out, spec, dialect, plan, cols)
	if err != nil {
		out.abort()
		return err
	}
	fail := func(err error) error {
		out.abort()
		if x, ok := w.(*xlsxRows); ok {
			x.abort()
		}
		return err
	}

	res := ExportResult{Path: spec.Path}
	if err := w.begin(cols); err != nil {
		return fail(err)
	}
	limit, truncatedCells := spec.Options.Limit, 0
	var n int64
read:
	for {
		rows, done := first, firstDone
		if haveFirst {
			haveFirst = false
		} else if rows, done, err = cur.Next(exportChunk); err != nil {
			return fail(err)
		}
		for _, r := range rows {
			if limit > 0 && n >= limit {
				break read
			}
			if pick != nil {
				r = pickCells(r, pick)
			}
			for ci, cell := range r {
				if cell.Truncated {
					if !spec.Options.AllowTruncate {
						return fail(errs.Newf(errs.NotSupported, "Row %d, column %q is longer than the 64 KB a result cell holds (%d bytes).", n+1, cols[ci].Name, cell.Size).
							WithHint("Cells above 64 KB cannot be exported in full yet. Leave the column out, or allow truncation to write it cut."))
					}
					truncatedCells++
				}
			}
			if err := w.row(r); err != nil {
				if errors.Is(err, errSheetFull) {
					res.Truncated = true
					res.Warnings = append(res.Warnings, fmt.Sprintf("The spreadsheet is full at %d rows; the export stopped there.", n+1))
					h.Logf("warn", "%s", res.Warnings[len(res.Warnings)-1])
					break read
				}
				return fail(err)
			}
			n++
		}
		h.SetProgress(n, out.bytes())
		if done {
			break
		}
		if err := ctx.Err(); err != nil {
			return fail(errs.From(err))
		}
	}
	if err := w.end(); err != nil {
		return fail(err)
	}
	if err := out.commit(); err != nil {
		return err
	}
	if truncatedCells > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d cells were cut at 64 KB.", truncatedCells))
		h.Logf("warn", "%d cells were cut at 64 KB.", truncatedCells)
	}
	if n == 0 {
		res.Warnings = append(res.Warnings, "The query returned no rows: the file has only the header, if the format has one.")
		h.Logf("warn", "%s", res.Warnings[len(res.Warnings)-1])
	}
	res.Rows, res.Bytes, res.SHA256 = n, out.bytes(), out.sha256()
	h.SetProgress(n, res.Bytes)
	h.AddArtifact("output", spec.Path)
	h.SetResult(res)
	h.Logf("info", "Wrote %d rows (%d bytes) to %s", n, res.Bytes, spec.Path)
	return nil
}

// planExport builds the SELECT of an export. A table or view source is read from the catalogue and quoted by us; a query
// source is checked by the Guard again, here, whatever the caller already did.
func (s *Service) planExport(ctx context.Context, sess driver.Session, c domain.Connection, d domain.Dialect, spec ExportSpec) (exportPlan, error) {
	if spec.SQL != "" {
		if err := requireReadOnlySelect(c, d, spec.Caller, spec.SQL); err != nil {
			return exportPlan{}, err
		}
		return exportPlan{sql: strings.TrimRight(strings.TrimSpace(spec.SQL), "; \t\r\n"), keep: spec.Options.Columns}, nil
	}
	detail, err := tableDetail(ctx, sess, spec.Schema, spec.Table)
	if err != nil {
		return exportPlan{}, err
	}
	names := make([]string, 0, len(detail.Columns))
	have := map[string]bool{}
	for _, col := range detail.Columns {
		have[col.Name] = true
		names = append(names, col.Name)
	}
	use := names
	if len(spec.Options.Columns) > 0 {
		use = spec.Options.Columns
		for _, n := range use {
			if !have[n] {
				return exportPlan{}, errs.Newf(errs.InvalidArgument, "The table has no column %q.", n).WithDetail("field: columns").
					WithHint("Columns: " + strings.Join(names, ", "))
			}
		}
	}
	q := make([]string, len(use))
	for i, n := range use {
		q[i] = quoteIdent(d, n)
	}
	sqlText := "SELECT " + strings.Join(q, ", ") + " FROM " + qualify(d, spec.Schema, spec.Table)
	if len(detail.PrimaryKey) > 0 { // the same bytes on every run
		keys := make([]string, len(detail.PrimaryKey))
		for i, k := range detail.PrimaryKey {
			keys[i] = quoteIdent(d, k)
		}
		sqlText += " ORDER BY " + strings.Join(keys, ", ")
	}
	return exportPlan{sql: sqlText, detail: &detail, name: spec.Table}, nil
}

// requireReadOnlySelect runs the Guard over SQL and insists on exactly one statement that only reads.
func requireReadOnlySelect(c domain.Connection, d domain.Dialect, caller guard.CallerType, sqlText string) error {
	if err := checkCaller(caller); err != nil {
		return err
	}
	dec, err := guard.Check(guard.Caller{Type: caller}, c.Mode, d, sqlText)
	if err != nil {
		return err
	}
	if len(dec.Statements) != 1 {
		return errs.New(errs.InvalidArgument, "An export takes exactly one SELECT statement.").WithDetail("field: sql")
	}
	st := dec.Statements[0]
	if st.Kind != guard.KindRead || st.Verdict != guard.Allow {
		code := errs.ReadonlyBlocked
		if st.Verdict == guard.Allow || st.Kind != guard.KindRead {
			code = errs.InvalidArgument
		}
		return errs.New(code, "Only a statement that reads can be exported: "+st.Kind.String()+" statements are refused.").WithDetail("field: sql")
	}
	return nil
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

// projection picks columns by name from a result.
func projection(cols []domain.Column, keep []string) (pick []int, out []domain.Column, err error) {
	if len(keep) == 0 {
		return nil, cols, nil
	}
	for _, name := range keep {
		found := -1
		for i, c := range cols {
			if c.Name == name {
				found = i
				break
			}
		}
		if found < 0 {
			names := make([]string, len(cols))
			for i, c := range cols {
				names[i] = c.Name
			}
			return nil, nil, errs.Newf(errs.InvalidArgument, "The result has no column %q.", name).WithDetail("field: columns").
				WithHint("Columns: " + strings.Join(names, ", "))
		}
		pick, out = append(pick, found), append(out, cols[found])
	}
	return pick, out, nil
}

func pickCells(r domain.Row, pick []int) domain.Row {
	out := make(domain.Row, len(pick))
	for i, p := range pick {
		out[i] = r[p]
	}
	return out
}

// newWriter builds the writer for a format on top of the sink.
func (s *Service) newWriter(ctx context.Context, out *sink, spec ExportSpec, d domain.Dialect, plan exportPlan, cols []domain.Column) (rowWriter, error) {
	o := spec.Options
	switch spec.Format {
	case FormatCSV, FormatTSV:
		return newCSVRows(out.text, spec.Format, o)
	case FormatJSON, FormatJSONL:
		return &jsonRows{w: bufio.NewWriterSize(out.text, 64<<10), lines: spec.Format == FormatJSONL, dateFmt: o.DateFormat}, nil
	case FormatMarkdown:
		return &markdownRows{w: bufio.NewWriterSize(out.text, 64<<10), nullText: o.NullText, dateFmt: o.DateFormat}, nil
	case FormatXLSX:
		return newXLSXRows(out.raw, o)
	case FormatSQL:
		target := d
		if o.SQLDialect != "" {
			target = domain.Dialect(o.SQLDialect)
		}
		if err := sqlDialect(target); err != nil {
			return nil, err
		}
		table := o.TargetTable
		if table == "" {
			table = plan.name
		}
		if table == "" {
			table = "exported_data"
		}
		batch := o.BatchSize
		if batch <= 0 {
			batch = 100
		}
		w := &sqlRows{w: bufio.NewWriterSize(out.text, 64<<10), dialect: target, table: qualify(target, "", table), batch: batch}
		if o.IncludeDDL {
			ddl, err := s.exportDDL(ctx, spec, target, d, table, plan, cols)
			if err != nil {
				return nil, err
			}
			w.ddl = ddl
		}
		return w, nil
	}
	return nil, errs.Newf(errs.InvalidArgument, "Export cannot write %q files.", spec.Format).WithDetail("field: format").
		WithHint("Formats: csv, tsv, json, jsonl, sql, markdown, xlsx.")
}

// exportDDL writes the CREATE TABLE that starts an SQL script. A table exported in its own dialect keeps the server's
// statement; anything else is built from the column types.
func (s *Service) exportDDL(ctx context.Context, spec ExportSpec, target, source domain.Dialect, table string, plan exportPlan, cols []domain.Column) (string, error) {
	if plan.detail != nil && target == source && table == plan.name && len(spec.Options.Columns) == 0 {
		d, err := s.schema.DDL(ctx, string(spec.Connection), spec.Database, spec.Schema, plan.name, plan.detail.Ref.Kind)
		if err == nil && plan.detail.Ref.Kind == domain.KindTable {
			return d.SQL, nil
		}
	}
	nt := NewTable{Name: table}
	infoByName := map[string]domain.ColumnInfo{}
	if plan.detail != nil {
		for _, c := range plan.detail.Columns {
			infoByName[c.Name] = c
		}
		if len(spec.Options.Columns) == 0 {
			nt.PrimaryKey = plan.detail.PrimaryKey
		}
	}
	for _, c := range cols {
		typ, nullable := c.TypeName, true
		if info, ok := infoByName[c.Name]; ok {
			typ, nullable = info.TypeName, info.Nullable
		}
		if typ == "" {
			typ = "text"
		}
		nt.Columns = append(nt.Columns, TableColumn{Name: c.Name, Type: typ, Nullable: nullable})
	}
	return s.creator.CreateTable(target, nt)
}
