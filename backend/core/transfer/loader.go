package transfer

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver"
)

// loadedRow is one converted row waiting in a batch.
type loadedRow struct {
	n    int64 // data row number, from 1
	rec  []Field
	vals []value
}

// inserter builds the INSERT of one duplicate policy for one dialect.
type inserter struct {
	d           domain.Dialect
	table       string
	cols        []mapped
	colList     string
	policy      string
	keys        []string
	all         []domain.ColumnInfo
	noBackslash bool
}

func newInserter(d domain.Dialect, ld *load, policy string) *inserter {
	names := make([]string, len(ld.cols))
	for i, m := range ld.cols {
		names[i] = quoteIdent(d, m.col.Name)
	}
	return &inserter{d: d, table: ld.table, cols: ld.cols, colList: strings.Join(names, ", "), policy: policy, keys: ld.keys, all: ld.allCols, noBackslash: ld.noBackslash}
}

func (in *inserter) quotedKeys() string {
	q := make([]string, len(in.keys))
	for i, k := range in.keys {
		q[i] = quoteIdent(in.d, k)
	}
	return strings.Join(q, ", ")
}

func (in *inserter) isKey(name string) bool {
	for _, k := range in.keys {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// statement writes one INSERT for rows.
func (in *inserter) statement(rows []loadedRow) (string, error) {
	var b strings.Builder
	switch {
	case in.policy == PolicyReplace && isMySQLFamily(in.d):
		b.WriteString("REPLACE INTO ")
	case in.policy == PolicyReplace && in.d == domain.DialectSQLite:
		b.WriteString("INSERT OR REPLACE INTO ")
	default:
		b.WriteString("INSERT INTO ")
	}
	b.WriteString(in.table + " (" + in.colList + ") VALUES\n")
	for i, r := range rows {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteByte('(')
		for j, v := range r.vals {
			if j > 0 {
				b.WriteString(", ")
			}
			lit, err := v.literal(in.d, in.noBackslash)
			if err != nil {
				return "", err
			}
			b.WriteString(lit)
		}
		b.WriteByte(')')
	}
	b.WriteString(in.tail())
	return b.String(), nil
}

// tail is the conflict clause.
func (in *inserter) tail() string {
	first := quoteIdent(in.d, in.cols[0].col.Name)
	switch in.policy {
	case PolicySkip:
		if isMySQLFamily(in.d) { // IGNORE would also hide data errors; a no-op update touches duplicates only
			return "\nON DUPLICATE KEY UPDATE " + first + " = " + first
		}
		return "\nON CONFLICT DO NOTHING"
	case PolicyUpdate:
		var set []string
		for _, m := range in.cols {
			if in.isKey(m.col.Name) {
				continue
			}
			q := quoteIdent(in.d, m.col.Name)
			if isMySQLFamily(in.d) {
				set = append(set, q+" = VALUES("+q+")")
			} else {
				set = append(set, q+" = EXCLUDED."+q)
			}
		}
		switch {
		case isMySQLFamily(in.d) && len(set) == 0:
			return "\nON DUPLICATE KEY UPDATE " + first + " = " + first
		case isMySQLFamily(in.d):
			return "\nON DUPLICATE KEY UPDATE " + strings.Join(set, ", ")
		case len(set) == 0:
			return "\nON CONFLICT (" + in.quotedKeys() + ") DO NOTHING"
		}
		return "\nON CONFLICT (" + in.quotedKeys() + ") DO UPDATE SET " + strings.Join(set, ", ")
	case PolicyReplace:
		if in.d != domain.DialectPostgres {
			return "" // REPLACE INTO and INSERT OR REPLACE did it in the head
		}
		mappedCols := map[string]bool{}
		var set []string
		for _, m := range in.cols {
			mappedCols[m.col.Name] = true
			if !in.isKey(m.col.Name) {
				q := quoteIdent(in.d, m.col.Name)
				set = append(set, q+" = EXCLUDED."+q)
			}
		}
		for _, c := range in.all {
			if !mappedCols[c.Name] && !in.isKey(c.Name) {
				set = append(set, quoteIdent(in.d, c.Name)+" = DEFAULT")
			}
		}
		if len(set) == 0 {
			return "\nON CONFLICT (" + in.quotedKeys() + ") DO NOTHING"
		}
		return "\nON CONFLICT (" + in.quotedKeys() + ") DO UPDATE SET " + strings.Join(set, ", ")
	}
	return ""
}

// copySQL and copyData are the PostgreSQL COPY form of a batch.
func (in *inserter) copySQL() string { return "COPY " + in.table + " (" + in.colList + ") FROM STDIN" }

func copyData(rows []loadedRow) string {
	var b strings.Builder
	for _, r := range rows {
		for j, v := range r.vals {
			if j > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(v.copyText())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// batch is the rows waiting to be sent.
type batch struct {
	rows  []loadedRow
	bytes int
}

func (b *batch) reset() { b.rows, b.bytes = b.rows[:0], 0 }

// loader runs the read-convert-write loop of an import.
type loader struct {
	s       *Service
	h       *task.Handle
	sess    driver.Session
	spec    ImportSpec
	ld      *load
	cp      *importCheckpoint
	res     *ImportResult
	rj      *rejects
	of      *openedFile
	dialect domain.Dialect

	ins, skipIns *inserter
	copier       driver.Copier
	size         int
	logged       int64
}

func (l *loader) run(ctx context.Context) error {
	policy := l.spec.Policy
	if policy == "" {
		policy = PolicyError
	}
	l.ins = newInserter(l.dialect, l.ld, policy)
	l.skipIns = newInserter(l.dialect, l.ld, PolicySkip)
	l.size = l.spec.BatchSize
	if c, ok := l.sess.(driver.Copier); ok && l.spec.Bulk && l.dialect == domain.DialectPostgres && policy == PolicyError {
		l.copier = c
		l.res.Mode = "copy"
	}
	if l.size <= 0 {
		l.size = defaultBatchRows
		if l.spec.Bulk {
			l.size = bulkBatchRows
		}
	}
	skipOnBad := l.spec.OnError == OnErrorSkip

	// A batch that was in flight when the last run stopped may or may not have been applied; send it again as
	// "skip duplicates" so it cannot be applied twice (PostgreSQL, MySQL and SQLite all have that form).
	doubtEnd := int64(0)
	if l.cp.InFlight > 0 && policy == PolicyError {
		doubtEnd = l.cp.Rows + int64(l.cp.InFlight)
		if len(l.ld.keys) == 0 && !isMySQLFamily(l.dialect) {
			l.h.Logf("warn", "The last batch may have been applied before the stop, and the table has no key to detect it: %d rows may be duplicated.", l.cp.InFlight)
			doubtEnd = 0
		} else {
			l.h.Logf("info", "Re-sending the %d rows that were in flight when the import stopped, skipping any that are already there.", l.cp.InFlight)
		}
	}
	l.cp.InFlight = 0

	var b batch
	rowNo := l.cp.Rows
	for {
		rec, err := l.of.rr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rowNo++
		vals, why := l.convertRow(rec)
		if why != "" {
			if err := l.reject(rowNo, errs.InvalidArgument, why, rec, skipOnBad); err != nil {
				return err
			}
		} else {
			b.rows = append(b.rows, loadedRow{n: rowNo, rec: rec, vals: vals})
			for _, v := range vals {
				b.bytes += len(v.text) + len(v.raw) + 4
			}
		}
		inDoubt := doubtEnd > 0 && rowNo <= doubtEnd
		if len(b.rows) >= l.size || b.bytes >= maxBatchBytes || (doubtEnd > 0 && rowNo == doubtEnd) {
			if err := l.flush(ctx, &b, rowNo, inDoubt); err != nil {
				return err
			}
		}
		if rowNo%256 == 0 {
			l.h.SetProgress(rowNo, l.of.rr.pos())
			if err := ctx.Err(); err != nil {
				return errs.From(err)
			}
		}
	}
	if err := l.flush(ctx, &b, rowNo, doubtEnd > 0 && rowNo <= doubtEnd); err != nil {
		return err
	}
	l.h.SetProgress(rowNo, l.of.rr.pos())
	return nil
}

// convertRow turns a record into values, or says why it cannot.
func (l *loader) convertRow(rec []Field) ([]value, string) {
	if len(rec) != l.ld.width {
		return nil, fmt.Sprintf("the row has %d fields, the header has %d", len(rec), l.ld.width)
	}
	vals := make([]value, len(l.ld.cols))
	for i, m := range l.ld.cols {
		v, err := convert(rec[m.src], m.cls, l.ld.opts)
		if err == nil && l.dialect == domain.DialectPostgres && strings.IndexByte(v.text, 0) >= 0 {
			err = errs.New(errs.InvalidArgument, "the text contains a NUL character, which PostgreSQL cannot store")
		}
		if err != nil {
			cr := &l.res.Casts[i]
			cr.Failed++
			if cr.Example == "" {
				cr.Example = rec[m.src].Text
				if len(cr.Example) > 40 {
					cr.Example = cr.Example[:40] + "..."
				}
			}
			return nil, "column " + m.header + ": " + errs.From(err).Message
		}
		if v.null {
			l.res.Casts[i].Nulls++
		}
		vals[i] = v
	}
	return vals, ""
}

// reject records a row that cannot be loaded; with stop it ends the import instead.
func (l *loader) reject(row int64, code errs.Code, why string, rec []Field, skip bool) error {
	if !skip {
		return errs.Newf(code, "Row %d cannot be imported: %s.", row, strings.TrimSuffix(why, ".")).WithDetail("row: " + fmt.Sprint(row)).
			WithHint("Fix the file, or import with --on-error skip to set bad rows aside in a rejects file.")
	}
	l.cp.Bad++
	if !l.spec.DryRun {
		if err := l.rj.add(row, why, rec); err != nil {
			return err
		}
	}
	if l.logged < maxLoggedBad {
		l.logged++
		l.h.Logf("warn", "Row %d rejected: %s", row, why)
	} else if l.logged == maxLoggedBad {
		l.logged++
		l.h.Logf("warn", "More rows were rejected; see the rejects file.")
	}
	return nil
}

// flush sends the batch and moves the checkpoint to rowNo.
func (l *loader) flush(ctx context.Context, b *batch, rowNo int64, inDoubt bool) error {
	defer b.reset()
	if len(b.rows) == 0 {
		if rowNo != l.cp.Rows && !l.spec.DryRun {
			l.cp.Rows = rowNo
			return l.h.SaveCheckpoint(l.cp)
		}
		l.cp.Rows = rowNo
		return nil
	}
	if l.spec.DryRun {
		l.cp.Written += int64(len(b.rows))
		l.cp.Rows = rowNo
		return nil
	}
	l.cp.InFlight = int(rowNo - l.cp.Rows)
	if err := l.h.SaveCheckpoint(l.cp); err != nil {
		return err
	}
	ins := l.ins
	if inDoubt {
		ins = l.skipIns
	}
	written, skipped, err := l.send(ctx, b.rows, ins)
	if err != nil {
		if fatal(err) {
			return err
		}
		if err := l.eachRow(ctx, b.rows, ins); err != nil {
			return err
		}
	} else {
		if inDoubt {
			written, skipped = int64(len(b.rows)), 0
		}
		l.cp.Written += written
		l.cp.Skipped += skipped
	}
	l.cp.Rows, l.cp.InFlight = rowNo, 0
	return l.h.SaveCheckpoint(l.cp)
}

// send writes rows in one statement (or one COPY): all of them or none.
func (l *loader) send(ctx context.Context, rows []loadedRow, ins *inserter) (written, skipped int64, err error) {
	if l.copier != nil && ins == l.ins {
		n, err := l.copier.CopyFromStdin(ctx, ins.copySQL(), strings.NewReader(copyData(rows)))
		return n, 0, err
	}
	stmt, err := ins.statement(rows)
	if err != nil {
		return 0, 0, err
	}
	n, ok, err := execCount(ctx, l.sess, stmt)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case ins.policy == PolicySkip && ok:
		return n, int64(len(rows)) - n, nil
	case ins.policy == PolicySkip:
		return int64(len(rows)), 0, nil
	}
	return int64(len(rows)), 0, nil
}

// eachRow retries a failed batch one row at a time, to find the rows that fail.
func (l *loader) eachRow(ctx context.Context, rows []loadedRow, ins *inserter) error {
	skipOnBad := l.spec.OnError == OnErrorSkip
	for _, r := range rows {
		written, skipped, err := l.send1(ctx, r, ins)
		if err == nil {
			l.cp.Written += written
			l.cp.Skipped += skipped
			l.cp.Rows = r.n
			continue
		}
		if fatal(err) {
			return err
		}
		if rerr := l.reject(r.n, errs.CodeOf(err), errs.From(err).Message, r.rec, skipOnBad); rerr != nil {
			l.cp.Rows, l.cp.InFlight = r.n-1, 0
			_ = l.h.SaveCheckpoint(l.cp)
			return rerr
		}
	}
	return nil
}

func (l *loader) send1(ctx context.Context, r loadedRow, ins *inserter) (written, skipped int64, err error) {
	if ins.policy == PolicyError && l.copier != nil {
		ins = newInserter(l.dialect, l.ld, PolicyError) // a single row goes by INSERT: COPY errors name no row
	}
	stmt, err := ins.statement([]loadedRow{r})
	if err != nil {
		return 0, 0, err
	}
	n, ok, err := execCount(ctx, l.sess, stmt)
	if err != nil {
		return 0, 0, err
	}
	if ins.policy == PolicySkip && ok && n == 0 {
		return 0, 1, nil
	}
	return 1, 0, nil
}

// fatal reports whether an error ends the import instead of just failing the rows that caused it.
func fatal(err error) bool {
	switch errs.CodeOf(err) {
	case errs.ConstraintViolation, errs.DatabaseError, errs.InvalidArgument:
		return false
	}
	return true
}
