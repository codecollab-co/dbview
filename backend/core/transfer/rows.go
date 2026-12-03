package transfer

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// RowWriter inserts rows that are built in memory (not read from a file) into one table, through the same write
// path as an import: COPY on PostgreSQL when bulk is asked for, multi-row INSERT elsewhere. The caller has
// already passed the statements to the Guard (see CopySQL and InsertSQL).
type RowWriter struct {
	sess    driver.Session
	d       domain.Dialect
	cols    []mapped
	ins     *inserter
	skip    *inserter
	copier  driver.Copier
	batch   int
	opts    convOpts
	columns []domain.ColumnInfo
}

// NewRowWriter prepares writing to table (in schema) with the given columns, in that order. all is every column of
// the table, keys the key columns the skip-duplicates form conflicts on (PostgreSQL needs them for ON CONFLICT).
func NewRowWriter(ctx context.Context, sess driver.Session, d domain.Dialect, schema, table string, cols, all []domain.ColumnInfo, bulk bool) (*RowWriter, error) {
	if err := sqlDialect(d); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, errs.New(errs.InvalidArgument, "There is no column to write.")
	}
	ld := &load{table: qualify(d, schema, table), allCols: all, opts: convOpts{dialect: d}}
	if isMySQLFamily(d) {
		mode, err := scalar(ctx, sess, "SELECT @@sql_mode")
		if err != nil {
			return nil, err
		}
		ld.noBackslash = strings.Contains(strings.ToUpper(mode), "NO_BACKSLASH_ESCAPES")
	}
	w := &RowWriter{sess: sess, d: d, opts: ld.opts, columns: cols, batch: defaultBatchRows}
	for i, c := range cols {
		w.cols = append(w.cols, mapped{src: i, col: c, cls: classOf(d, c.TypeName), header: c.Name})
	}
	ld.cols = w.cols
	w.ins, w.skip = newInserter(d, ld, PolicyError), newInserter(d, ld, PolicySkip)
	if bulk {
		w.batch = bulkBatchRows // fewer commits: on SQLite each one waits for the disk
		if c, ok := sess.(driver.Copier); ok && d == domain.DialectPostgres {
			w.copier = c
		}
	}
	return w, nil
}

// Mode is "copy" when rows go by COPY, else "insert".
func (w *RowWriter) Mode() string {
	if w.copier != nil {
		return "copy"
	}
	return "insert"
}

// BatchRows is how many rows one statement carries.
func (w *RowWriter) BatchRows() int { return w.batch }

// CopySQL is the COPY statement used in copy mode.
func (w *RowWriter) CopySQL() string { return w.ins.copySQL() }

// InsertSQL is the INSERT statement for the rows (what the Guard should see, and what runs in insert mode).
func (w *RowWriter) InsertSQL(rows [][]Field) (string, error) {
	lr, err := w.convert(rows, 1)
	if err != nil {
		return "", err
	}
	return w.ins.statement(lr)
}

// Write sends rows (one Field per column, in column order) as one statement or one COPY, and returns how many
// rows were written. With skipDuplicates the rows go by INSERT that leaves rows with a taken key alone, even
// in copy mode. first is the row number of rows[0], for error messages.
func (w *RowWriter) Write(ctx context.Context, rows [][]Field, skipDuplicates bool, first int64) (int64, error) {
	var written int64
	for len(rows) > 0 {
		n := min(len(rows), w.batch)
		lr, err := w.convert(rows[:n], first)
		if err != nil {
			return written, err
		}
		for bytes, i := 0, 0; i < len(lr); i++ { // keep a statement under the server's packet size
			for _, v := range lr[i].vals {
				bytes += len(v.text) + len(v.raw) + 4
			}
			if bytes >= maxBatchBytes && i > 0 {
				lr, n = lr[:i], i
				break
			}
		}
		got, err := w.send(ctx, lr, skipDuplicates)
		if err != nil {
			return written, err
		}
		written += got
		rows, first = rows[n:], first+int64(n)
	}
	return written, nil
}

func (w *RowWriter) send(ctx context.Context, rows []loadedRow, skip bool) (int64, error) {
	if w.copier != nil && !skip {
		return w.copier.CopyFromStdin(ctx, w.ins.copySQL(), strings.NewReader(copyData(rows)))
	}
	ins := w.ins
	if skip {
		ins = w.skip
	}
	stmt, err := ins.statement(rows)
	if err != nil {
		return 0, err
	}
	n, ok, err := execCount(ctx, w.sess, stmt)
	if err != nil {
		return 0, err
	}
	if !ok || !skip {
		return int64(len(rows)), nil
	}
	return n, nil
}

func (w *RowWriter) convert(rows [][]Field, first int64) ([]loadedRow, error) {
	out := make([]loadedRow, len(rows))
	for i, r := range rows {
		if len(r) != len(w.cols) {
			return nil, errs.Newf(errs.Internal, "Row %d has %d values for %d columns.", first+int64(i), len(r), len(w.cols))
		}
		vals := make([]value, len(r))
		for j, f := range r {
			v, err := convert(f, w.cols[j].cls, w.opts)
			if err == nil && w.d == domain.DialectPostgres && strings.IndexByte(v.text, 0) >= 0 {
				err = errs.New(errs.InvalidArgument, "the text contains a NUL character, which PostgreSQL cannot store")
			}
			if err != nil {
				return nil, errs.Newf(errs.InvalidArgument, "Row %d, column %s: %s", first+int64(i), w.cols[j].col.Name, errs.From(err).Message)
			}
			vals[j] = v
		}
		out[i] = loadedRow{n: first + int64(i), rec: r, vals: vals}
	}
	return out, nil
}
