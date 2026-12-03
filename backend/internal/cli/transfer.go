package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
)

func init() {
	registerGroup((*app).transferCmd)
	registerGroup((*app).tasksCmd)
}

func (a *app) transferCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "transfer", Short: "Export and import table data, and run SQL files"}
	cmd.AddCommand(a.exportCmd(), a.importCmd(), a.runFileCmd(), a.previewCmd())
	return cmd
}

// transferServices returns the services, or the error a build without transfers gives.
func (a *app) transferServices(ctx context.Context) (*Services, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Transfer == nil || s.Tasks == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no data transfer.")
	}
	return s, nil
}

// followTask waits for a task to end, printing progress to stderr when asked, and turns its end into a result: a
// finished task is data, a failed or cancelled one is an error that still carries the task.
func (a *app) followTask(ctx context.Context, s *Services, tk task.Task, progress bool, human func(task.Task) string) (Result, error) {
	stop := func() {}
	if progress && !a.asJSON {
		done := make(chan struct{})
		stop = func() { close(done) }
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					if cur, err := s.Tasks.Get(context.WithoutCancel(ctx), tk.ID); err == nil {
						_, _ = fmt.Fprintf(a.env.Err, "%s: %s\n", cur.State, progressText(cur.Progress))
					}
				}
			}
		}()
	}
	end, err := s.Tasks.Wait(ctx, tk.ID)
	stop()
	if err != nil { // interrupted: the app closes and pauses the task, so it can be resumed
		return Result{}, errs.Wrap(errs.Cancelled, "Stopped while the task was running.", err).
			WithHint("The task is paused. Continue it with: dbview tasks resume " + string(tk.ID))
	}
	switch end.State {
	case task.Succeeded:
		return Result{Data: end, Human: human(end)}, nil
	case task.Cancelled:
		return Result{}, withData{err: errs.New(errs.Cancelled, "The task was cancelled.").WithHint("Continue it with: dbview tasks resume " + string(end.ID)), data: end}
	}
	e := errs.New(errs.TaskFailed, "The task failed.")
	if end.Error != nil {
		e = errs.New(end.Error.Code, end.Error.Message).WithHint(strings.TrimSpace(end.Error.Hint + " Task " + string(end.ID) + ": dbview tasks log " + string(end.ID)))
	}
	return Result{}, withData{err: e, data: end}
}

func progressText(p task.Progress) string {
	s := fmt.Sprintf("%d rows, %s", p.Rows, humanBytes(p.Bytes))
	if p.Percent != nil {
		s += fmt.Sprintf(" (%.0f%%)", *p.Percent)
	}
	return s
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func decodeResult[T any](t task.Task) (T, bool) {
	var v T
	return v, len(t.Result) > 0 && json.Unmarshal(t.Result, &v) == nil
}

// ---- export

func (a *app) exportCmd() *cobra.Command {
	var table, sqlText, file, database, schema, format, out string
	var o transfer.ExportOptions
	var progress bool
	cmd := &cobra.Command{
		Use:   "export <connection>",
		Short: "Export a table, a view or a SELECT to a file",
		Example: "  dbview transfer export pg --table orders --format csv --out orders.csv\n" +
			"  dbview transfer export pg --sql \"select * from orders where status = 'open'\" --format csv --out open.csv --gzip\n" +
			"  dbview transfer export pg --table orders --format sql --ddl --batch-size 500 --out orders.sql\n" +
			"  dbview transfer export mysql_dev --table users --columns id,email --limit 100 --format jsonl --out users.jsonl",
		Long: "Write rows to a file. The source is a table or view (--table) or one SELECT (--sql or --file); the SELECT goes\n" +
			"through the Guard again and runs on a read-only session, so an export never changes data. Formats: csv, tsv,\n" +
			"json, jsonl, sql (INSERT script in the connection's dialect, with --ddl also CREATE TABLE), markdown, xlsx.\n" +
			"Rows are streamed, so memory stays flat on large tables. The same data always gives the same bytes.\n\n" +
			"NULL and the empty string stay apart: by default NULL is an empty field and '' is written as \"\"; --null-text\n" +
			"writes a word for NULL instead. Text that starts with = + - @ is prefixed with ' in csv, tsv and xlsx so a\n" +
			"spreadsheet does not run it as a formula; --no-safe-prefix turns that off. A cell cut at 64 KB by the result\n" +
			"limit fails the export unless --allow-truncate is given. The file is written to <out>.part and renamed when done.\n" +
			"The task can be followed with `dbview tasks get`; a stopped export starts again from the beginning.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			if file != "" {
				if sqlText != "" {
					return Result{}, errs.New(errs.InvalidArgument, "Give --sql or --file, not both.").WithDetail("field: file")
				}
				b, err := os.ReadFile(file) //nolint:gosec // the user names the file on purpose
				if err != nil {
					return Result{}, errs.Wrap(errs.InvalidArgument, "Could not read the SQL file.", err).WithDetail(file)
				}
				sqlText = string(b)
			}
			if out == "" {
				return Result{}, errs.New(errs.InvalidArgument, "Give the output file with --out.").WithDetail("field: out")
			}
			if o.Limit < 0 {
				return Result{}, errs.New(errs.InvalidArgument, "--limit cannot be negative.").WithDetail("field: limit")
			}
			if o.Gzip {
				if strings.EqualFold(format, string(transfer.FormatXLSX)) {
					return Result{}, errs.New(errs.InvalidArgument, "A spreadsheet is already compressed, so --gzip is refused for xlsx.").WithDetail("field: gzip")
				}
				if !strings.HasSuffix(strings.ToLower(out), ".gz") {
					out += ".gz" // the name says what is inside, and `transfer import` reads .gz by its name
				}
			}
			if table != "" {
				var err error
				if table, schema, err = splitTable(table, schema); err != nil {
					return Result{}, err
				}
			}
			s, err := a.transferServices(ctx)
			if err != nil {
				return Result{}, err
			}
			tk, err := s.Transfer.StartExport(ctx, transfer.ExportSpec{Connection: domain.ConnectionID(args[0]), Database: database, Schema: schema,
				Table: table, SQL: sqlText, Format: transfer.Format(format), Path: out, Options: o, Caller: guard.CallerCLI})
			if err != nil {
				return Result{}, err
			}
			return a.followTask(ctx, s, tk, progress, renderExport)
		}),
	}
	f := cmd.Flags()
	f.StringVar(&table, "table", "", "a table or view to export")
	f.StringVar(&sqlText, "sql", "", "a SELECT to export")
	f.StringVar(&file, "file", "", "a file holding the SELECT")
	f.StringVar(&database, "database", "", "the database, when not the connection's")
	f.StringVar(&schema, "schema", "", "the schema of the table")
	f.StringVar(&format, "format", "csv", "csv, tsv, json, jsonl, sql, markdown or xlsx")
	f.StringVar(&out, "out", "", "the file to write")
	f.StringVar(&o.Delimiter, "delimiter", "", "field separator, one character (csv, tsv)")
	f.StringVar(&o.Quote, "quote", "", "quote character, or none")
	f.BoolVar(&o.NoHeader, "no-header", false, "do not write the column names")
	f.StringVar(&o.NullText, "null-text", "", "write this for NULL (default: an empty field)")
	f.StringVar(&o.DateFormat, "date-format", "", "a Go layout for dates and times, e.g. 02/01/2006 15:04")
	f.StringVar(&o.Encoding, "encoding", "", "utf-8 (default), utf-8-bom, utf-16le, utf-16be, windows-1252, iso-8859-1")
	f.StringSliceVar(&o.Columns, "columns", nil, "only these columns, in this order")
	f.Int64Var(&o.Limit, "limit", 0, "write at most this many rows")
	f.BoolVar(&o.Gzip, "gzip", false, "compress the file with gzip; .gz is added to the name when it is missing (not for xlsx)")
	f.BoolVar(&o.CRLF, "crlf", false, "end lines with CRLF")
	f.BoolVar(&o.QuoteAll, "quote-all", false, "quote every field")
	f.BoolVar(&o.NoSafePrefix, "no-safe-prefix", false, "do not guard text that starts with = + - @ against spreadsheet formulas")
	f.IntVar(&o.BatchSize, "batch-size", 0, "sql: rows per INSERT (default 100)")
	f.BoolVar(&o.IncludeDDL, "ddl", false, "sql: start with CREATE TABLE")
	f.StringVar(&o.TargetTable, "target-table", "", "sql: the table name to write in the INSERTs")
	f.StringVar(&o.SQLDialect, "sql-dialect", "", "sql: postgres, mysql, mariadb or sqlite (default: the connection's)")
	f.StringVar(&o.Sheet, "sheet", "", "xlsx: the sheet name")
	f.BoolVar(&o.Overwrite, "overwrite", false, "replace the file when it exists")
	f.BoolVar(&o.AllowTruncate, "allow-truncate", false, "write cells cut at 64 KB (with a warning) instead of failing")
	f.BoolVar(&progress, "progress", false, "print progress on stderr every second")
	return cmd
}

func renderExport(t task.Task) string {
	r, ok := decodeResult[transfer.ExportResult](t)
	if !ok {
		return "Exported."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Exported %d rows (%s) to %s\nsha256 %s", r.Rows, humanBytes(r.Bytes), r.Path, r.SHA256)
	for _, w := range r.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

// ---- import

func (a *app) importCmd() *cobra.Command {
	var table, database, schema, format, policy, onError, rejects string
	var keys, maps []string
	var create, bulk, dryRun, allowWrite, yes, progress, allowDup bool
	var batch int
	var rd transfer.ReadOptions
	cmd := &cobra.Command{
		Use:   "import <connection> <file>",
		Short: "Load a CSV, TSV, JSON, JSON Lines, XLSX or SQL file into a table",
		Example: "  dbview transfer import pg orders.csv --table orders --dry-run\n" +
			"  dbview transfer import pg orders.csv --table orders --allow-write --yes\n" +
			"  dbview transfer import pg people.xlsx --table people --create --allow-write --yes\n" +
			"  dbview transfer import mysql_dev users.csv --table users --policy update --key id --map Email=email --on-error skip --rejects bad.csv --allow-write --yes\n" +
			"  dbview transfer import pg big.csv.gz --table big --bulk --allow-write --yes",
		Long: "Load a file into an existing table, or with --create into a new table whose columns and types are inferred\n" +
			"from the whole file (the CREATE TABLE is in the result). The new table gets a primary key from an integer column\n" +
			"named id (or <table>_id) with unique values, or from --key; with neither, the result warns that a second run\n" +
			"adds every row again, and the second run is refused unless --allow-duplicates is given. A .sql file is run as a script (see run-file).\n" +
			"The delimiter, encoding (UTF-8, UTF-16 with BOM, else windows-1252) and header are detected; use the --delimiter,\n" +
			"--encoding and --header flags to say otherwise. Columns are matched by header name, or by position without a\n" +
			"header; --map file_column=table_column (or 3=table_column) overrides, and --map file_column= skips a column.\n" +
			"An empty unquoted CSV field is NULL, a quoted empty field is ''. --strip-safe-prefix undoes the ' that export\n" +
			"puts before = + - @.\n\n" +
			"Duplicates (--policy): error (default), skip, update, replace; they need a key, which is the primary key\n" +
			"unless --key is given. --on-error skip sets bad rows aside in --rejects instead of stopping. --bulk uses\n" +
			"COPY on PostgreSQL and bigger batches elsewhere. --dry-run reads and converts everything and writes nothing:\n" +
			"the result's casts say which columns failed to convert. An import writes, so it needs --allow-write --yes, and a\n" +
			"read-only connection refuses it. A stopped or crashed import continues with `dbview tasks resume`.",
		Args: cobra.ExactArgs(2),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			mapping, err := parseMaps(maps)
			if err != nil {
				return Result{}, err
			}
			if table != "" {
				var err error
				if table, schema, err = splitTable(table, schema); err != nil {
					return Result{}, err
				}
			}
			s, err := a.transferServices(ctx)
			if err != nil {
				return Result{}, err
			}
			tk, err := s.Transfer.StartImport(ctx, transfer.ImportSpec{Connection: domain.ConnectionID(args[0]), Database: database, Schema: schema,
				Table: table, Create: create, Path: args[1], Format: transfer.Format(format), Read: rd, Mapping: mapping, Policy: policy, Keys: keys,
				OnError: onError, Bulk: bulk, BatchSize: batch, DryRun: dryRun, RejectsPath: rejects, AllowDuplicates: allowDup, Approved: allowWrite && yes, Caller: guard.CallerCLI})
			if err != nil {
				return Result{}, err
			}
			return a.followTask(ctx, s, tk, progress, renderImport)
		}),
	}
	f := cmd.Flags()
	f.StringVar(&table, "table", "", "the target table")
	f.StringVar(&database, "database", "", "the database, when not the connection's")
	f.StringVar(&schema, "schema", "", "the schema of the table")
	f.StringVar(&format, "format", "", "csv, tsv, json, jsonl, xlsx or sql (default: from the file name)")
	f.BoolVar(&create, "create", false, "create the table from the file (it must not exist); gets a primary key from an integer id column, or from --key")
	f.BoolVar(&allowDup, "allow-duplicates", false, "load a file again that was already imported into a table with no key (otherwise refused)")
	f.StringArrayVar(&maps, "map", nil, "file_column=table_column; file_column= skips the column (repeatable)")
	f.StringVar(&policy, "policy", "", "on a duplicate key: error (default), skip, update or replace")
	f.StringSliceVar(&keys, "key", nil, "the key columns for --policy (default: the primary key)")
	f.StringVar(&onError, "on-error", "", "on a bad row: stop (default) or skip")
	f.StringVar(&rejects, "rejects", "", "write bad rows to this CSV file")
	f.BoolVar(&bulk, "bulk", false, "fast load: COPY on PostgreSQL, bigger batches elsewhere")
	f.IntVar(&batch, "batch-size", 0, "rows per statement (default 1000)")
	f.BoolVar(&dryRun, "dry-run", false, "read and convert everything, write nothing")
	f.StringVar(&rd.Delimiter, "delimiter", "", "field separator (default: detected)")
	f.StringVar(&rd.Quote, "quote", "", "quote character, or none")
	f.StringVar(&rd.Header, "header", "", "auto (default), yes or no")
	f.StringVar(&rd.Encoding, "encoding", "", "utf-8, utf-8-bom, utf-16le, utf-16be, windows-1252, iso-8859-1 (default: detected)")
	f.StringVar(&rd.NullText, "null-text", "", "unquoted text that means NULL (default: an empty field)")
	f.StringVar(&rd.Sheet, "sheet", "", "xlsx: the sheet (default: the first)")
	f.StringVar(&rd.DateFormat, "date-format", "", "the Go layout the file's dates use")
	f.StringVar(&rd.DecimalSeparator, "decimal-separator", "", "the decimal mark of numbers, e.g. ,")
	f.StringVar(&rd.ThousandSeparator, "thousand-separator", "", "the thousands mark of numbers, e.g. .")
	f.BoolVar(&rd.StripSafePrefix, "strip-safe-prefix", false, "remove the ' that export puts before = + - @")
	f.BoolVar(&allowWrite, "allow-write", false, "allow the import to write (also needs --yes)")
	f.BoolVar(&yes, "yes", false, "confirm the write")
	f.BoolVar(&progress, "progress", false, "print progress on stderr every second")
	return cmd
}

// parseMaps reads --map file_column=table_column; an empty table column skips the file column.
func parseMaps(maps []string) ([]transfer.ColumnMap, error) {
	var out []transfer.ColumnMap
	for _, m := range maps {
		src, dst, ok := strings.Cut(m, "=")
		if !ok || strings.TrimSpace(src) == "" {
			return nil, errs.Newf(errs.InvalidArgument, "--map %q is not file_column=table_column.", m).WithDetail("field: map")
		}
		out = append(out, transfer.ColumnMap{Source: src, Target: dst, Skip: dst == ""})
	}
	return out, nil
}

func renderImport(t task.Task) string {
	r, ok := decodeResult[transfer.ImportResult](t)
	if !ok { // a .sql file is a run-file task
		return renderRunFile(t)
	}
	var b strings.Builder
	verb := "Imported"
	if r.DryRun {
		verb = "Dry run: would import"
	}
	fmt.Fprintf(&b, "%s %d of %d rows (%d skipped as duplicates, %d bad) [%s]", verb, r.Written, r.Rows, r.Skipped, r.Bad, r.Mode)
	if r.Created {
		b.WriteString("\nCreated the table:\n" + r.CreateSQL)
	}
	if r.RejectsPath != "" {
		b.WriteString("\nBad rows: " + r.RejectsPath)
	}
	rows := [][]string{{"COLUMN", "TARGET", "TYPE", "NULLS", "FAILED", "EXAMPLE"}}
	for _, c := range r.Casts {
		rows = append(rows, []string{c.Column, c.Target, c.Type, fmt.Sprint(c.Nulls), fmt.Sprint(c.Failed), oneLine(c.Example, 30)})
	}
	if r.Bad > 0 || r.DryRun {
		b.WriteString("\n" + table(rows))
	}
	for _, w := range r.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

// ---- run-file

func (a *app) runFileCmd() *cobra.Command {
	var database, schema, onError string
	var transaction, allowWrite, yes, progress bool
	cmd := &cobra.Command{
		Use:   "run-file <connection> <file.sql>",
		Short: "Run a file of SQL statements, checking each with the Guard",
		Example: "  dbview transfer run-file pg schema.sql --allow-write --yes\n" +
			"  dbview transfer run-file mysql_dev dump.sql --on-error continue --allow-write --yes\n" +
			"  dbview transfer run-file pg seed.sql --transaction --allow-write --yes",
		Long: "Run a SQL file as a task. The file is streamed, so it can be larger than memory. It is split with the rules of\n" +
			"the connection's database: quotes and comments, PostgreSQL dollar quotes and COPY ... FROM STDIN data blocks,\n" +
			"MySQL DELIMITER and /*! */ comments (skipped, with a warning), SQLite trigger bodies. Every statement goes through\n" +
			"the Guard when it is reached: a read-only connection stops at the first write, and the others need\n" +
			"--allow-write --yes. By default the run stops at the first failing statement (--on-error continue goes on and\n" +
			"lists the failures); --transaction runs everything in one transaction (stop-on-error only). A stopped or crashed\n" +
			"run continues with `dbview tasks resume`; the statements after the last checkpoint may run again, and a duplicate\n" +
			"key or an existing object among them counts as already done.",
		Args: cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.transferServices(ctx)
			if err != nil {
				return Result{}, err
			}
			tk, err := s.Transfer.StartRunFile(ctx, transfer.RunFileSpec{Connection: domain.ConnectionID(args[0]), Database: database, Schema: schema,
				Path: args[1], OnError: onError, Transaction: transaction, Approved: allowWrite && yes, Caller: guard.CallerCLI})
			if err != nil {
				return Result{}, err
			}
			return a.followTask(ctx, s, tk, progress, renderRunFile)
		}),
	}
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "the database, when not the connection's")
	f.StringVar(&schema, "schema", "", "the schema to use")
	f.StringVar(&onError, "on-error", "", "stop (default) or continue")
	f.BoolVar(&transaction, "transaction", false, "run the whole file in one transaction")
	f.BoolVar(&allowWrite, "allow-write", false, "allow statements that change data or structure (also needs --yes)")
	f.BoolVar(&yes, "yes", false, "confirm the writes")
	f.BoolVar(&progress, "progress", false, "print progress on stderr every second")
	return cmd
}

func renderRunFile(t task.Task) string {
	r, ok := decodeResult[transfer.RunFileResult](t)
	if !ok {
		return "Done."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Ran %d statements: %d failed, %d skipped, %d rows affected.", r.Statements, r.Failed, r.Skipped, r.RowsAffected)
	for _, e := range r.Errors {
		fmt.Fprintf(&b, "\nstatement %d (line %d) %s: %s", e.Statement, e.Line, e.Code, e.Message)
	}
	for _, w := range r.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

// ---- preview

func (a *app) previewCmd() *cobra.Command {
	var connection, table, database, schema, format string
	var rows int
	var rd transfer.ReadOptions
	var maps []string
	cmd := &cobra.Command{
		Use:   "preview <file>",
		Short: "Show what an import file looks like, and how it maps onto a table",
		Example: "  dbview transfer preview orders.csv\n" +
			"  dbview transfer preview orders.csv --connection pg --table orders --json",
		Long: "Read the start of a file without writing anything: the detected delimiter, encoding and header, the first rows,\n" +
			"and a guessed type for every column (from the first 1000 rows). With --connection and --table it also shows how\n" +
			"the columns would map onto that table and how many sampled values would not convert.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			mapping, err := parseMaps(maps)
			if err != nil {
				return Result{}, err
			}
			if table != "" {
				var err error
				if table, schema, err = splitTable(table, schema); err != nil {
					return Result{}, err
				}
			}
			s, err := a.transferServices(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := s.Transfer.PreviewImport(ctx, transfer.PreviewRequest{Path: args[0], Format: transfer.Format(format), Read: rd, Rows: rows,
				Connection: connection, Database: database, Schema: schema, Table: table, Mapping: mapping})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: p, Human: renderPreview(p)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&connection, "connection", "", "a connection, to map onto one of its tables")
	f.StringVar(&table, "table", "", "the table to map onto")
	f.StringVar(&database, "database", "", "the database, when not the connection's")
	f.StringVar(&schema, "schema", "", "the schema of the table")
	f.StringVar(&format, "format", "", "csv, tsv, json, jsonl or xlsx (default: from the file name)")
	f.IntVar(&rows, "rows", 0, "sample rows to show (default 20, most 200)")
	f.StringArrayVar(&maps, "map", nil, "file_column=table_column (repeatable)")
	f.StringVar(&rd.Delimiter, "delimiter", "", "field separator (default: detected)")
	f.StringVar(&rd.Quote, "quote", "", "quote character, or none")
	f.StringVar(&rd.Header, "header", "", "auto (default), yes or no")
	f.StringVar(&rd.Encoding, "encoding", "", "the file's encoding (default: detected)")
	f.StringVar(&rd.NullText, "null-text", "", "unquoted text that means NULL")
	f.StringVar(&rd.Sheet, "sheet", "", "xlsx: the sheet")
	f.StringVar(&rd.DateFormat, "date-format", "", "the Go layout the file's dates use")
	f.StringVar(&rd.DecimalSeparator, "decimal-separator", "", "the decimal mark of numbers")
	f.StringVar(&rd.ThousandSeparator, "thousand-separator", "", "the thousands mark of numbers")
	return cmd
}

func renderPreview(p transfer.Preview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, header %v, delimiter %q, %d rows sampled\n", p.File.Encoding, p.File.HasHeader, p.File.Delimiter, p.Sampled)
	cols := [][]string{{"#", "COLUMN", "TYPE", "NEW TABLE TYPE", "NULLS", "SAMPLES"}}
	for _, c := range p.Columns {
		cols = append(cols, []string{fmt.Sprint(c.Index), c.Name, c.Type, c.SQLType, fmt.Sprint(c.Nulls), oneLine(strings.Join(c.Samples, " | "), 40)})
	}
	b.WriteString(table(cols))
	if len(p.Rows) > 0 {
		head := []string{}
		for _, c := range p.Columns {
			head = append(head, c.Name)
		}
		rows := [][]string{head}
		for _, r := range p.Rows {
			row := make([]string, len(r))
			for i, v := range r {
				row[i] = "NULL"
				if v != nil {
					row[i] = oneLine(*v, 30)
				}
			}
			rows = append(rows, row)
		}
		b.WriteString("\n\n" + table(rows))
	}
	if t := p.Target; t != nil {
		switch {
		case !t.Exists:
			b.WriteString("\n\nThe table does not exist. Check the name (a schema goes in --schema or as schema.table), or import with --create to make it.")
		default:
			m := [][]string{{"FILE COLUMN", "TABLE COLUMN", "TYPE", "FAILED", "EXAMPLE"}}
			for _, x := range t.Mapping {
				m = append(m, []string{x.Source, x.Target, x.TargetType, fmt.Sprint(x.Failed), oneLine(x.Example, 30)})
			}
			b.WriteString("\n\n" + table(m))
			for _, u := range t.Unmapped {
				b.WriteString("\nnot mapped: " + u)
			}
			for _, w := range t.Warnings {
				b.WriteString("\nwarning: " + w)
			}
		}
	}
	return b.String()
}
