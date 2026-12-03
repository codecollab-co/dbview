package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// maxChangeFile is the largest change file the CLI reads.
const maxChangeFile = 64 << 20

func (a *app) dataCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "data", Short: "Change table rows safely, and copy rows as SQL or text"}
	cmd.AddCommand(a.dataApplyCmd(), a.dataCopyAsCmd(), a.dataGenerateCmd())
	return cmd
}

// changeFile is the document `data apply` reads (see _design_docs/08-cli-and-agent-skill-design.md, "Change files").
type changeFile struct {
	Connection string            `json:"connection,omitempty"`
	Database   string            `json:"database,omitempty"`
	Schema     string            `json:"schema,omitempty"`
	Table      string            `json:"table"`
	Key        []string          `json:"key,omitempty"`
	AcceptRisk bool              `json:"acceptRisk,omitempty"`
	Changes    []dataedit.Change `json:"changes"`
}

// readChangeFile decodes the file strictly: an unknown field is a typo that would silently drop a safety check.
func (a *app) readChangeFile(file string) (changeFile, error) {
	r := io.Reader(a.env.In)
	if file != "-" {
		f, err := os.Open(file) //nolint:gosec // the user names the file on purpose
		if err != nil {
			return changeFile{}, errs.Wrap(errs.InvalidArgument, "Could not open the change file.", err).WithDetail(file)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	if r == nil {
		return changeFile{}, errs.New(errs.InvalidArgument, "There is no standard input to read the change file from.")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxChangeFile+1))
	if err != nil {
		return changeFile{}, errs.Wrap(errs.InvalidArgument, "Could not read the change file.", err)
	}
	if len(b) > maxChangeFile {
		return changeFile{}, errs.Newf(errs.InvalidArgument, "The change file is larger than %d MB.", maxChangeFile>>20)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var cf changeFile
	if err := dec.Decode(&cf); err != nil {
		return changeFile{}, errs.Wrap(errs.InvalidArgument, "The change file is not valid.", err).WithHint("See `dbview data apply --help` for the format.")
	}
	if dec.More() {
		return changeFile{}, errs.New(errs.InvalidArgument, "The change file has more than one JSON document.")
	}
	switch {
	case cf.Table == "":
		return changeFile{}, errs.New(errs.InvalidArgument, "The change file needs a table.").WithDetail("field: table")
	case len(cf.Changes) == 0:
		return changeFile{}, errs.New(errs.InvalidArgument, "The change file has no changes.").WithDetail("field: changes")
	case len(cf.Changes) > dataedit.MaxChanges:
		return changeFile{}, errs.Newf(errs.InvalidArgument, "A change file holds at most %d changes.", dataedit.MaxChanges).WithDetail("field: changes")
	}
	return cf, nil
}

func (a *app) dataApplyCmd() *cobra.Command {
	var file string
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "apply [connection]",
		Short: "Apply a file of row changes in one transaction",
		Example: "  dbview data apply pg --file changes.json --dry-run\n" +
			"  dbview data apply pg --file changes.json --yes\n" +
			"  cat changes.json | dbview data apply pg --file - --yes --json",
		Long: "Apply a change file: updates, inserts and deletes of rows of one table. Every change is checked first;\n" +
			"update and delete find their row by the primary key (or a unique key), and may carry the values the row had\n" +
			"when you read it (\"old\"), so a row someone else changed meanwhile is not overwritten. Everything is written in\n" +
			"one transaction: all of it or none, with a result for each change. A change that would touch more than one\n" +
			"row is refused.\n\n" +
			"--dry-run shows the exact SQL and how many rows each change matches, and writes nothing.\n" +
			"Without --dry-run the changes need --yes (the Guard asks the CLI to confirm every write); without it the\n" +
			"command exits with code 4. A read-only connection never writes.\n\n" +
			"The connection comes from the argument or from the file's \"connection\". Values are JSON: null is NULL,\n" +
			"\"\" is the empty string, numbers keep every digit (write 2^53 and larger as a number or a string), bytes are\n" +
			"\"\\\\x\" plus hex, and {\"$default\": true} asks for the column's default. See the design document, \"Change files\".",
		Args: cobra.MaximumNArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			if file == "" {
				return Result{}, errs.New(errs.InvalidArgument, "Give the change file with --file (- for standard input).").WithDetail("field: file")
			}
			cf, err := a.readChangeFile(file)
			if err != nil {
				return Result{}, err
			}
			connection := cf.Connection
			switch {
			case len(args) == 1 && cf.Connection != "" && args[0] != cf.Connection:
				return Result{}, errs.New(errs.InvalidArgument, "The argument and the file name different connections.").WithDetail("field: connection")
			case len(args) == 1:
				connection = args[0]
			case connection == "":
				return Result{}, errs.New(errs.InvalidArgument, "Name the connection, as an argument or in the file.").WithDetail("field: connection")
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			if s.DataEdit == nil {
				return Result{}, errs.New(errs.Internal, "This build of the CLI has no data editing.")
			}
			res, err := s.DataEdit.Apply(ctx, dataedit.ApplyRequest{
				OpenRequest: dataedit.OpenRequest{Connection: connection, Database: cf.Database, Schema: cf.Schema, Table: cf.Table},
				KeyColumns:  cf.Key, AcceptRisk: cf.AcceptRisk, Changes: cf.Changes, DryRun: dryRun,
				Caller: guard.Caller{Type: guard.CallerCLI}, Confirm: yes,
			})
			if err != nil {
				if len(res.Preview.Rows) > 0 {
					return Result{}, withData{err: err, data: res}
				}
				return Result{}, err
			}
			return Result{Data: res, Human: renderApply(res)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&file, "file", "", "the change file (- for standard input)")
	f.BoolVar(&dryRun, "dry-run", false, "show the SQL and the rows each change matches; write nothing")
	f.BoolVar(&yes, "yes", false, "confirm the writes")
	return cmd
}

func renderApply(res dataedit.ApplyResult) string {
	rows := [][]string{{"#", "OP", "MATCHES", "STATUS", "SQL"}}
	for i, r := range res.Preview.Rows {
		matches := "-"
		if r.Matches != nil {
			matches = strconv.Itoa(*r.Matches)
		}
		status := r.Status
		if res.Commit != nil && i < len(res.Commit.Rows) {
			status = res.Commit.Rows[i].Status
		}
		rows = append(rows, []string{strconv.Itoa(r.Change + 1), string(r.Op), matches, status, oneLine(r.Display, 90)})
	}
	var b strings.Builder
	b.WriteString(table(rows))
	switch {
	case res.DryRun:
		fmt.Fprintf(&b, "\nDry run: nothing was written. The Guard says: %s.", res.Preview.Verdict)
	case res.Commit != nil && res.Commit.Committed:
		fmt.Fprintf(&b, "\nCommitted %d change(s) in one transaction.", len(res.Commit.Rows))
	}
	for _, w := range res.Preview.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

func (a *app) dataCopyAsCmd() *cobra.Command {
	var sqlText, file, database, schema, format, tableName string
	var key []string
	var limit int
	var noHeader bool
	formats := make([]string, len(dataedit.Formats))
	for i, f := range dataedit.Formats {
		formats[i] = string(f)
	}
	cmd := &cobra.Command{
		Use:   "copy-as <connection>",
		Short: "Write the rows of a SELECT as INSERT, UPDATE, DELETE, an IN list, CSV, TSV, JSON, Markdown or VALUES",
		Example: "  dbview data copy-as pg --sql \"select * from orders where id < 10\" --format insert\n" +
			"  dbview data copy-as pg --sql \"select id, status from orders\" --format update --key id\n" +
			"  dbview data copy-as pg --sql \"select id from orders\" --format in",
		Long: "Run a SELECT and write its rows as text with the database's own quoting. NULL stays apart from the empty\n" +
			"string, big integers keep every digit, bytes use the database's literal form. Formats: " + strings.Join(formats, ", ") + ".\n" +
			"The SQL formats need the table: it comes from a single-table SELECT, or from --table. update and delete\n" +
			"need --key (the columns that find a row); in uses the first --key column, or the only column.\n" +
			"A value that was cut because it was too large is refused, so a copy never holds a shortened value.",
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
			c, err := s.Core.ResolveConnection(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			d, err := s.Connections.Dialect(c)
			if err != nil {
				return Result{}, err
			}
			res, err := s.Core.Run(ctx, query.RunRequest{Connection: args[0], Database: database, Schema: schema, SQL: text,
				Caller: guard.Caller{Type: guard.CallerCLI}, Limit: limit})
			if err != nil {
				return Result{}, err
			}
			if len(res.Statements) != 1 || len(res.Statements[0].Columns) == 0 {
				return Result{}, errs.New(errs.InvalidArgument, "Give exactly one SELECT; its rows are what is copied.").WithDetail("field: sql")
			}
			st := res.Statements[0]
			ref := domain.ObjectRef{Name: tableName, Kind: domain.KindTable}
			if tableName == "" {
				for _, col := range st.Columns {
					if col.Table != "" {
						ref = domain.ObjectRef{Schema: col.Schema, Name: col.Table, Kind: domain.KindTable}
						break
					}
				}
			}
			names := make([]string, len(st.Columns))
			sqlFormat := dataedit.Format(format) == dataedit.FormatInsert || dataedit.Format(format) == dataedit.FormatUpdate ||
				dataedit.Format(format) == dataedit.FormatDelete || dataedit.Format(format) == dataedit.FormatIn
			for i, col := range st.Columns {
				names[i] = col.Name
				if sqlFormat && col.SourceName != "" {
					names[i] = col.SourceName // the table's name for a column renamed with AS
				}
			}
			out, err := dataedit.CopyAs(dataedit.CopyRequest{Format: dataedit.Format(format), Dialect: d, Table: ref, Columns: names, Rows: st.Rows, KeyColumns: key, NoHeader: noHeader})
			if err != nil {
				return Result{}, err
			}
			data := struct {
				Format  string `json:"format"`
				Rows    int    `json:"rows"`
				HasMore bool   `json:"hasMore"`
				Text    string `json:"text"`
			}{format, st.RowCount, st.HasMore, out}
			human := out
			if st.HasMore {
				human += fmt.Sprintf("\n-- only the first %d row(s) were copied; raise --limit for more", st.RowCount)
			}
			return Result{Data: data, Human: strings.TrimRight(human, "\n")}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&sqlText, "sql", "", "the SELECT whose rows are copied")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&database, "database", "", "database to use (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "default schema for unqualified names")
	f.StringVar(&format, "format", "insert", "one of: "+strings.Join(formats, ", "))
	f.StringVar(&tableName, "table", "", "the table for the SQL formats, when the SELECT does not name one")
	f.StringSliceVar(&key, "key", nil, "columns that find a row (update, delete) or the IN column")
	f.IntVar(&limit, "limit", query.DefaultLimit, "most rows copied (change the default with the setting query.limit)")
	f.BoolVar(&noHeader, "no-header", false, "csv, tsv and markdown: leave out the column names")
	return cmd
}

func init() { registerGroup((*app).dataCmd) }
