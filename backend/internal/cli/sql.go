package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// maxSQLFile is the largest SQL file the CLI reads.
const maxSQLFile = 10 << 20

func (a *app) sqlCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "sql", Short: "Run SQL"}
	cmd.AddCommand(a.sqlQueryCmd(), a.sqlCountCmd(), a.sqlExplainCmd(), a.sqlFormatCmd())
	return cmd
}

func (a *app) sqlQueryCmd() *cobra.Command {
	var (
		sqlText, file, database, schema, format, session string
		pageNo, pageSize, limit, resultSet               int
		noRowNumber, allowWrite, yes, dryRun             bool
		manual                                           bool
		timeout                                          time.Duration
	)
	cmd := &cobra.Command{
		Use:     "query <connection>",
		Short:   "Run one or more SQL statements",
		Example: "  dbview sql query pg --sql \"select * from orders order by id\" --page-no 2 --page-size 50 --json\n  dbview sql query pg --file report.sql --format csv\n  dbview sql query pg_rw --sql \"delete from t where a = 1\" --dry-run\n  dbview sql query pg_rw --sql \"delete from t where a = 1\" --allow-write --yes",
		Long: "Run SQL through the Guard. Reads run freely. Statements that change data or structure are refused on\n" +
			"read-only connections, and elsewhere need --allow-write --yes. Use --dry-run to see how each statement\n" +
			"is classified without running anything.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				text, err := a.readSQL(sqlText, file)
				if err != nil {
					return Result{}, err
				}
				if format != "table" && format != "csv" && format != "json" {
					return Result{}, errs.New(errs.InvalidArgument, "The format must be table, csv or json.").WithDetail("field: format")
				}
				req := query.RunRequest{
					Connection: args[0], Database: database, Schema: schema, SQL: text,
					Caller:   guard.Caller{Type: guard.CallerCLI},
					Approved: allowWrite && yes, DryRun: dryRun, Limit: limit, Timeout: timeout,
				}
				if cmd.Flags().Changed("page-no") || cmd.Flags().Changed("page-size") {
					req.Page = &query.PageSpec{No: pageNo, Size: pageSize}
				}
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				if err := a.applyQuerySettings(ctx, cmd, s, &req); err != nil {
					return Result{}, err
				}
				if manual {
					return a.runManual(ctx, req, session, format, !noRowNumber, resultSet)
				}
				res, err := s.Core.Run(ctx, req)
				if err != nil {
					if len(res.Statements) > 0 {
						return Result{}, withData{err: err, data: res}
					}
					return Result{}, err
				}
				if res, err = selectResultSet(res, resultSet); err != nil {
					return Result{}, err
				}
				human, err := renderRun(res, format, !noRowNumber)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: res, Human: human}, nil
			})(cmd, args)
		},
	}
	f := cmd.Flags()
	f.StringVar(&sqlText, "sql", "", "the SQL to run")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&database, "database", "", "database to use (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "default schema for unqualified names")
	f.IntVar(&pageNo, "page-no", 1, "paged mode: page number, from 1 (single SELECT only)")
	f.IntVar(&pageSize, "page-size", query.DefaultPageSize, "paged mode: rows per page (change the default with the setting query.pageSize)")
	f.IntVar(&limit, "limit", query.DefaultLimit, "streamed mode: most rows kept per statement (change the default with the setting query.limit)")
	f.IntVar(&resultSet, "result-set", 0, "keep only this statement's result, in JSON too (1-based); 0 keeps all")
	f.IntVar(&resultSet, "result-set-id", 0, "")
	_ = f.MarkHidden("result-set-id") // the reference CLI's name for --result-set
	f.BoolVar(&noRowNumber, "no-row-number", false, "leave out the row-number column in table and csv output")
	f.StringVar(&format, "format", "table", "output without --json: table, csv or json")
	f.BoolVar(&allowWrite, "allow-write", false, "allow statements that change data or structure (also needs --yes)")
	f.BoolVar(&yes, "yes", false, "confirm statements that change data or structure")
	f.BoolVar(&dryRun, "dry-run", false, "classify the statements and show the decision without running anything")
	f.DurationVar(&timeout, "timeout", 0, "stop each statement after this long, for example 30s (default: setting query.timeout, no limit)")
	f.BoolVar(&manual, "manual", false, "run in a manual transaction that stays open until 'dbview txn commit' or 'txn rollback' (needs the runtime)")
	f.StringVar(&session, "session", "", "with --manual: the named session (default \"default\"), for more than one transaction on a connection")
	return cmd
}

// applyQuerySettings fills the request limits the user did not give as flags from the
// settings query.limit, query.pageSize and query.timeout.
func (a *app) applyQuerySettings(ctx context.Context, cmd *cobra.Command, s *Services, req *query.RunRequest) error {
	if s.Settings == nil {
		return nil
	}
	flags := cmd.Flags()
	if !flags.Changed("limit") {
		n, err := s.Settings.Int(ctx, "query.limit")
		if err != nil {
			return err
		}
		req.Limit = n
	}
	if req.Page != nil && !flags.Changed("page-size") {
		n, err := s.Settings.Int(ctx, "query.pageSize")
		if err != nil {
			return err
		}
		req.Page.Size = n
	}
	if !flags.Changed("timeout") {
		d, err := s.Settings.Duration(ctx, "query.timeout")
		if err != nil {
			return err
		}
		req.Timeout = d
	}
	return nil
}

// selectResultSet keeps statement n (1-based) of a result; 0 keeps everything.
func selectResultSet(res query.RunResult, n int) (query.RunResult, error) {
	if n < 0 || n > len(res.Statements) {
		return res, errs.Newf(errs.InvalidArgument, "There is no result set %d; the call has %d statement(s).", n, len(res.Statements)).
			WithDetail("field: result-set")
	}
	if n > 0 {
		res.Statements = res.Statements[n-1 : n]
	}
	return res, nil
}

func (a *app) sqlCountCmd() *cobra.Command {
	var sqlText, file, database, schema, mode string
	var timeout time.Duration
	var capRows int64
	cmd := &cobra.Command{
		Use:   "count <connection>",
		Short: "Count the rows a SELECT returns",
		Long: "Count the rows a SELECT returns with COUNT(*).\n" +
			"With --mode the answer also says how far to trust it: exact, estimate (the planner's guess, PostgreSQL, MySQL and MariaDB)\n" +
			"or atLeast (counting stopped at --cap). --mode auto counts exactly up to --cap rows, then estimates.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			text, err := a.readSQL(sqlText, file)
			if err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			if mode != "" {
				res, err := s.Query.CountRows(ctx, query.CountRowsRequest{
					Connection: args[0], Database: database, Schema: schema, SQL: text,
					Caller: guard.Caller{Type: guard.CallerCLI}, Mode: mode, CapRows: capRows, Timeout: timeout,
				})
				if err != nil {
					return Result{}, err
				}
				human := strconv.FormatInt(res.Count, 10)
				switch res.Precision {
				case query.PrecisionEstimate:
					human = "about " + human + " (estimate)"
				case query.PrecisionAtLeast:
					human += "+ (at least)"
				}
				return Result{Data: res, Human: human}, nil
			}
			res, err := s.Query.Count(ctx, query.CountRequest{
				Connection: args[0], Database: database, Schema: schema, SQL: text,
				Caller: guard.Caller{Type: guard.CallerCLI}, Timeout: timeout,
			})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: res, Human: strconv.FormatInt(res.Count, 10)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&sqlText, "sql", "", "the SELECT to count")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&database, "database", "", "database to use (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "default schema for unqualified names")
	f.DurationVar(&timeout, "timeout", 0, "stop after this long, for example 30s")
	f.StringVar(&mode, "mode", "", "exact, estimate or auto: also report how far to trust the number (default: a plain exact count)")
	f.Int64Var(&capRows, "cap", 0, "auto mode: rows to count exactly before estimating (default 100000)")
	return cmd
}

func (a *app) sqlExplainCmd() *cobra.Command {
	var sqlText, file, database, schema string
	var analyze, allowWrite, yes bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "explain <connection>",
		Short: "Show how the database would run a statement",
		Long: "Show the plan of one statement. --analyze also runs it to measure it, so it follows the same rules as running it:\n" +
			"EXPLAIN ANALYZE of a write needs --allow-write --yes and a connection that allows writes.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			text, err := a.readSQL(sqlText, file)
			if err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			res, err := s.Query.Explain(ctx, query.ExplainRequest{
				Connection: args[0], Database: database, Schema: schema, SQL: text, Analyze: analyze,
				Caller: guard.Caller{Type: guard.CallerCLI}, Approved: allowWrite && yes, Timeout: timeout,
			})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: res, Human: renderPlan(res.Statement)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&sqlText, "sql", "", "the statement to explain")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&database, "database", "", "database to use (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "default schema for unqualified names")
	f.BoolVar(&analyze, "analyze", false, "run the statement and report real timings")
	f.BoolVar(&allowWrite, "allow-write", false, "with --analyze on a write: allow it (also needs --yes)")
	f.BoolVar(&yes, "yes", false, "confirm")
	f.DurationVar(&timeout, "timeout", 0, "stop after this long, for example 30s")
	return cmd
}

// renderPlan prints a one-column plan as plain lines and a wider plan as a table.
func renderPlan(st query.StatementResult) string {
	if len(st.Columns) == 1 {
		lines := make([]string, len(st.Rows))
		for i, r := range st.Rows {
			lines[i] = r[0].String()
		}
		return strings.Join(lines, "\n")
	}
	return renderTable(st, false, false)
}

func (a *app) sqlFormatCmd() *cobra.Command {
	var sqlText, file, dialect string
	cmd := &cobra.Command{
		Use:   "format [connection]",
		Short: "Lay SQL out for reading (nothing is run)",
		Long: "Format SQL: keywords in upper case, one clause per line. Strings, quoted names and comments are never changed.\n" +
			"The dialect comes from a connection, or from --dialect (postgres, mysql, mariadb or sqlite).",
		Args: cobra.MaximumNArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			text, err := a.readSQL(sqlText, file)
			if err != nil {
				return Result{}, err
			}
			d := domain.Dialect(dialect)
			switch {
			case len(args) == 1 && dialect != "":
				return Result{}, errs.New(errs.InvalidArgument, "Give either a connection or --dialect, not both.")
			case len(args) == 1:
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				c, err := s.Core.ResolveConnection(ctx, args[0])
				if err != nil {
					return Result{}, err
				}
				if d, err = s.Connections.Dialect(c); err != nil {
					return Result{}, err
				}
			case dialect == "":
				return Result{}, errs.New(errs.InvalidArgument, "The dialect is needed to read the SQL correctly.").
					WithHint("Give a connection, or --dialect postgres|mysql|mariadb|sqlite.")
			}
			out, err := query.FormatSQL(text, d)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: map[string]string{"sql": out}, Human: strings.TrimRight(out, "\n")}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&sqlText, "sql", "", "the SQL to format")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&dialect, "dialect", "", "postgres, mysql, mariadb or sqlite, when no connection is given")
	return cmd
}

// readSQL takes the SQL from --sql, from --file, or from standard input for "-".
func (a *app) readSQL(text, file string) (string, error) {
	switch {
	case text != "" && file != "":
		return "", errs.New(errs.InvalidArgument, "Use either --sql or --file, not both.")
	case text != "":
		return text, nil
	case file == "":
		return "", errs.New(errs.InvalidArgument, "Give the SQL with --sql or --file.")
	}
	r := io.Reader(a.env.In)
	if file != "-" {
		f, err := os.Open(file) //nolint:gosec // the user names the file on purpose
		if err != nil {
			return "", errs.Wrap(errs.InvalidArgument, "Could not open the SQL file.", err).WithDetail(file)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	if r == nil {
		return "", errs.New(errs.InvalidArgument, "There is no standard input to read the SQL from.")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxSQLFile+1))
	if err != nil {
		return "", errs.Wrap(errs.InvalidArgument, "Could not read the SQL.", err)
	}
	if len(b) > maxSQLFile {
		return "", errs.Newf(errs.InvalidArgument, "The SQL is larger than %d MB.", maxSQLFile>>20)
	}
	return string(b), nil
}

// renderRun formats a result for people.
func renderRun(res query.RunResult, format string, rowNumbers bool) (string, error) {
	if res.DryRun {
		rows := [][]string{{"#", "KIND", "DECISION", "SQL", "REASON"}}
		for _, st := range res.Statements {
			rows = append(rows, []string{strconv.Itoa(st.Index), st.Kind.String(), st.Verdict.String(), oneLine(st.SQL, 60), st.Reason})
		}
		return table(rows), nil
	}
	var parts []string
	for _, st := range res.Statements {
		switch format {
		case "csv":
			s, err := renderCSV(st, rowNumbers)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		case "json":
			parts = append(parts, renderJSONRows(st))
		default:
			parts = append(parts, renderTable(st, rowNumbers, len(res.Statements) > 1))
		}
	}
	for _, w := range res.Warnings {
		parts = append(parts, "warning: "+w)
	}
	return strings.Join(parts, "\n\n"), nil
}

func firstRow(st query.StatementResult) int {
	if st.Page != nil {
		return st.Page.FirstRow
	}
	return 1
}

func renderTable(st query.StatementResult, rowNumbers, heading bool) string {
	var b strings.Builder
	if heading {
		fmt.Fprintf(&b, "-- statement %d: %s\n", st.Index, oneLine(st.SQL, 70))
	}
	if len(st.Columns) == 0 {
		b.WriteString("OK")
		if st.RowsAffected != nil {
			fmt.Fprintf(&b, ", %d row(s) affected", *st.RowsAffected)
		}
		return b.String()
	}
	header := make([]string, 0, len(st.Columns)+1)
	if rowNumbers {
		header = append(header, "#")
	}
	for _, c := range st.Columns {
		header = append(header, c.Name)
	}
	rows := [][]string{header}
	for i, r := range st.Rows {
		line := make([]string, 0, len(r)+1)
		if rowNumbers {
			line = append(line, strconv.Itoa(firstRow(st)+i))
		}
		for _, c := range r {
			line = append(line, oneLine(c.String(), 60))
		}
		rows = append(rows, line)
	}
	b.WriteString(table(rows))
	switch {
	case st.Page != nil:
		next := ""
		if st.Page.HasNext {
			next = ", next page available"
		}
		fmt.Fprintf(&b, "\n(page %d, %d row(s)%s)", st.Page.No, st.RowCount, next)
	case st.HasMore:
		fmt.Fprintf(&b, "\n(%d row(s) shown; more exist. Raise --limit or use --page-no)", st.RowCount)
	default:
		fmt.Fprintf(&b, "\n(%d row(s))", st.RowCount)
	}
	if st.TruncatedCells > 0 {
		fmt.Fprintf(&b, "\n(%d long value(s) were cut)", st.TruncatedCells)
	}
	return b.String()
}

func renderCSV(st query.StatementResult, rowNumbers bool) (string, error) {
	if len(st.Columns) == 0 {
		return "", nil
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := make([]string, 0, len(st.Columns)+1)
	if rowNumbers {
		header = append(header, "#")
	}
	for _, c := range st.Columns {
		header = append(header, c.Name)
	}
	_ = w.Write(header)
	for i, r := range st.Rows {
		line := make([]string, 0, len(r)+1)
		if rowNumbers {
			line = append(line, strconv.Itoa(firstRow(st)+i))
		}
		for _, c := range r {
			if c.Kind == 0 { // null is an empty field in csv
				line = append(line, "")
				continue
			}
			line = append(line, c.String())
		}
		_ = w.Write(line)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", errs.Wrap(errs.Internal, "Could not write the CSV.", err)
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// renderJSONRows is --format json without --json: just this statement's columns and rows.
func renderJSONRows(st query.StatementResult) string {
	var b bytes.Buffer
	_ = writeJSONValue(&b, map[string]any{"columns": st.Columns, "rows": st.Rows})
	return strings.TrimRight(b.String(), "\n")
}

// oneLine makes a value fit on one table line: control characters become
// visible escapes and long text is cut at max characters.
func oneLine(s string, max int) string {
	r := strings.NewReplacer("\r", `\r`, "\n", `\n`, "\t", `\t`)
	s = r.Replace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

func (a *app) historyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Show what was run"}
	var connection string
	var limit int
	list := &cobra.Command{
		Use:   "list",
		Short: "List recent statements, newest first",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			entries, err := s.Core.History(ctx, connection, limit)
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"AT (UTC)", "CONNECTION", "CALLER", "STATUS", "MS", "SQL"}}
			for _, e := range entries {
				rows = append(rows, []string{e.At.UTC().Format("2006-01-02 15:04:05"), e.ConnectionName, e.Caller, e.Status,
					strconv.FormatInt(e.DurationMs, 10), oneLine(e.SQL, 70)})
			}
			human := "No history yet."
			if len(entries) > 0 {
				human = table(rows)
			}
			return Result{Data: entries, Human: human}, nil
		}),
	}
	list.Flags().StringVar(&connection, "connection", "", "only this connection (name or id)")
	list.Flags().IntVar(&limit, "limit", 50, "most entries to show")
	cmd.AddCommand(list)
	return cmd
}
