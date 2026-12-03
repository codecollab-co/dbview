package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
)

func (a *app) dataGenerateCmd() *cobra.Command {
	var table, database, schema string
	var rows, seed int64
	var nullRatio float64
	var rules []string
	var dryRun, yes, progress bool
	cmd := &cobra.Command{
		Use:   "generate [connection]",
		Short: "Fill a table with made-up rows (the same seed gives the same rows)",
		Example: "  dbview data generate pg --table orders --rows 1000 --seed 7 --dry-run\n" +
			"  dbview data generate pg --table orders --rows 100000 --seed 7 --yes\n" +
			"  dbview data generate pg --table people --rows 500 --rule email=email --rule age=int:18..65 --rule status=enum:new,paid --yes\n" +
			"  dbview data generate pg --table orders --rows 50 --rule note=skip --rule region=const:EU --yes --json",
		Long: "Generate rows for one table: up to 1,000,000, written in batches (COPY on PostgreSQL) as a task that can be\n" +
			"cancelled and resumed (`dbview tasks resume`). Generators follow each column's type and name (an email column gets\n" +
			"addresses, price a decimal, created_at a timestamp); a foreign key takes the key of a random existing parent row;\n" +
			"primary keys and unique columns never repeat; choices come from CHECK (col IN (...)), ENUM types or --rule. The\n" +
			"same --seed gives the same rows, whatever the machine or the time.\n\n" +
			"--dry-run plans the run and shows the generators and the first 20 rows, and writes nothing. A real run writes, so\n" +
			"it needs --yes, and a read-only connection refuses it.\n\n" +
			"--rule column=generator[:argument] overrides one column (repeatable): skip, const:text, enum:a,b,c, or a generator\n" +
			"name (int, decimal, float, bool, text, word, sentence, name, firstName, lastName, username, email, phone, city,\n" +
			"country, address, url, ip, uuid, date, timestamp, time, json, bytes, sequence) with an optional range, e.g.\n" +
			"int:1..100, date:2024-01-01..2024-12-31. A range bound may be left out (int:..50).",
		Args: cobra.MaximumNArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			if len(args) == 0 {
				return Result{}, errs.New(errs.InvalidArgument, "Name the connection.").WithDetail("field: connection")
			}
			var err error
			if table, schema, err = splitTable(table, schema); err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			if s.TestData == nil || s.Tasks == nil {
				return Result{}, errs.New(errs.Internal, "This build of the CLI has no test data generator.")
			}
			spec := testdata.Spec{Connection: domain.ConnectionID(args[0]), Database: database, Schema: schema, Table: table, Rows: rows, Seed: seed,
				Approved: yes, Caller: guard.CallerCLI}
			if nullRatio >= 0 {
				spec.NullRatio = &nullRatio
			}
			for _, r := range rules {
				rule, err := parseRule(r)
				if err != nil {
					return Result{}, err
				}
				spec.Columns = append(spec.Columns, rule)
			}
			if dryRun {
				pv, err := s.TestData.Preview(ctx, spec)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: pv, Human: renderGeneratePreview(pv)}, nil
			}
			tk, err := s.TestData.Start(ctx, spec)
			if err != nil {
				return Result{}, err
			}
			return a.followTask(ctx, s, tk, progress, renderGenerate)
		}),
	}
	f := cmd.Flags()
	f.StringVar(&table, "table", "", "the table to fill")
	f.Int64Var(&rows, "rows", 0, "how many rows (1 to 1000000)")
	f.Int64Var(&seed, "seed", 1, "the seed: the same seed gives the same rows")
	f.Float64Var(&nullRatio, "null-ratio", -1, "share of NULL in nullable columns that are not keys, 0 to 1 (default 0.1)")
	f.StringArrayVar(&rules, "rule", nil, "column=generator[:argument] (repeatable)")
	f.StringVar(&database, "database", "", "the database, when not the connection's")
	f.StringVar(&schema, "schema", "", "the schema of the table")
	f.BoolVar(&dryRun, "dry-run", false, "plan the run and show the first 20 rows; write nothing")
	f.BoolVar(&yes, "yes", false, "confirm the write")
	f.BoolVar(&progress, "progress", false, "print progress on stderr every second")
	return cmd
}

// parseRule reads column=generator[:argument].
func parseRule(s string) (testdata.ColumnRule, error) {
	col, rest, ok := strings.Cut(s, "=")
	if !ok || col == "" || rest == "" {
		return testdata.ColumnRule{}, errs.Newf(errs.InvalidArgument, "--rule %q is not column=generator[:argument].", s).WithDetail("field: rule")
	}
	gen, arg, hasArg := strings.Cut(rest, ":")
	r := testdata.ColumnRule{Column: col, Generator: gen}
	switch {
	case !hasArg:
	case gen == "const":
		r.Value = arg
	case gen == "enum":
		r.Values = strings.Split(arg, ",")
	default:
		lo, hi, ok := strings.Cut(arg, "..")
		if !ok {
			return testdata.ColumnRule{}, errs.Newf(errs.InvalidArgument, "--rule %q: the argument of %s is a range min..max.", s, gen).WithDetail("field: rule")
		}
		r.Min, r.Max = lo, hi
	}
	return r, nil
}

func renderGeneratePreview(pv testdata.Preview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Dry run: %d rows with seed %d would be written. First %d rows:\n\n", pv.Rows, pv.Seed, len(pv.Sample))
	head := make([]string, len(pv.Columns))
	for i, c := range pv.Columns {
		head[i] = c.Name
	}
	rows := [][]string{head}
	for _, r := range pv.Sample {
		line := make([]string, len(r))
		for i, c := range r {
			line[i] = "NULL"
			if c != nil {
				line[i] = oneLine(*c, 30)
			}
		}
		rows = append(rows, line)
	}
	b.WriteString(table(rows))
	cols := [][]string{{"COLUMN", "TYPE", "GENERATOR", "UNIQUE", "NOTE"}}
	for _, c := range pv.Columns {
		cols = append(cols, []string{c.Name, c.Type, c.Generator, strconv.FormatBool(c.Unique), c.Note})
	}
	b.WriteString("\n\n" + table(cols))
	for _, s := range pv.Skipped {
		b.WriteString("\nnot written: " + s.Column + " (" + s.Reason + ")")
	}
	for _, w := range pv.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

func renderGenerate(t task.Task) string {
	r, ok := decodeResult[testdata.Result](t)
	if !ok {
		return "Generated."
	}
	out := fmt.Sprintf("Generated %d of %d rows with seed %d [%s]", r.Written, r.Rows, r.Seed, r.Mode)
	for _, w := range r.Warnings {
		out += "\nwarning: " + w
	}
	return out
}
