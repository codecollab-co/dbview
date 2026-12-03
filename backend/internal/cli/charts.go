package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/errs"
)

func init() { registerGroup((*app).chartsCmd) }

func (a *app) chartsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "charts", Short: "List and run saved charts, export dashboards"}
	cmd.AddCommand(a.chartsListCmd(), a.chartsRunCmd(), a.chartsExportCmd())
	return cmd
}

func (a *app) chartsService(ctx context.Context) (*dashboard.Service, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Dashboards == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no charts.")
	}
	return s.Dashboards, nil
}

func (a *app) chartsListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List saved charts and dashboards",
		Example: "  dbview charts list\n  dbview charts list --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			d, err := a.chartsService(ctx)
			if err != nil {
				return Result{}, err
			}
			charts, err := d.ListCharts(ctx)
			if err != nil {
				return Result{}, err
			}
			boards, err := d.ListDashboards(ctx)
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"CHART", "NAME", "TYPE", "CONNECTION", "ID"}}
			for _, c := range charts {
				rows = append(rows, []string{"chart", oneLine(c.Name, 40), string(c.Type), c.ConnectionName, string(c.ID)})
			}
			for _, b := range boards {
				rows[0][0] = "KIND"
				rows = append(rows, []string{"dashboard", oneLine(b.Name, 40), fmt.Sprintf("%d tiles", len(b.Tiles)), "", b.ID})
			}
			human := "No charts or dashboards."
			if len(rows) > 1 {
				human = table(rows)
			}
			return Result{Data: map[string]any{"charts": charts, "dashboards": boards}, Human: human}, nil
		}),
	}
}

func (a *app) chartsRunCmd() *cobra.Command {
	var params []string
	var cached bool
	var limit int
	cmd := &cobra.Command{
		Use:   "run <chart>",
		Short: "Run a saved chart's query (a read, through the Guard) and print the rows",
		Long: "Runs the chart by id or name on a read-only session with the chart's row and time caps.\n" +
			"Variables: --param name=value; a date range is --param name=2026-01-01..2026-01-31.\n" +
			"The database is read again unless --cached is given and a kept result exists.",
		Example: "  dbview charts run \"Revenue by month\"\n  dbview charts run revenue --param range=2026-01-01..2026-03-31 --json\n  dbview charts run revenue --cached",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			d, err := a.chartsService(ctx)
			if err != nil {
				return Result{}, err
			}
			c, err := d.FindChart(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			values, err := paramValues(c, params)
			if err != nil {
				return Result{}, err
			}
			res, err := d.Run(ctx, dashboard.RunRequest{ChartID: c.ID, Params: values, Refresh: !cached, RowLimit: limit})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: res, Human: renderChartResult(res)}, nil
		}),
	}
	fl := cmd.Flags()
	fl.StringArrayVar(&params, "param", nil, "a variable value, name=value (repeatable)")
	fl.BoolVar(&cached, "cached", false, "use the kept result when there is one")
	fl.IntVar(&limit, "limit", 0, "most rows to read (the chart's own cap by default, at most 50000)")
	return cmd
}

// paramValues turns --param name=value flags into typed values using the chart's variable definitions.
func paramValues(c dashboard.Chart, flags []string) (map[string]any, error) {
	if len(flags) == 0 {
		return nil, nil
	}
	types := map[string]dashboard.ParamType{}
	for _, p := range c.Params {
		types[p.Name] = p.Type
	}
	out := map[string]any{}
	for _, f := range flags {
		name, val, ok := strings.Cut(f, "=")
		typ, known := types[name]
		if !ok || !known {
			return nil, errs.Newf(errs.InvalidArgument, "%q is not a variable of this chart.", f).WithHint("Use name=value; the chart's variables: " + paramNames(c) + ".")
		}
		if typ == dashboard.ParamDateRange {
			from, to, ok := strings.Cut(val, "..")
			if !ok {
				return nil, errs.Newf(errs.InvalidArgument, "The date range %q is written FROM..TO, for example 2026-01-01..2026-01-31.", name)
			}
			out[name] = map[string]any{"from": from, "to": to}
			continue
		}
		out[name] = val // numbers and booleans arrive as text; the core converts them by the variable's type
	}
	return out, nil
}

func paramNames(c dashboard.Chart) string {
	if len(c.Params) == 0 {
		return "none"
	}
	names := make([]string, len(c.Params))
	for i, p := range c.Params {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}

func renderChartResult(r dashboard.Result) string {
	rows := make([][]string, 0, len(r.Rows)+1)
	head := make([]string, len(r.Columns))
	for i, c := range r.Columns {
		head[i] = c.Name
	}
	rows = append(rows, head)
	for _, row := range r.Rows {
		cells := make([]string, len(row))
		for i, v := range row {
			if v == nil {
				cells[i] = "NULL"
			} else {
				cells[i] = oneLine(fmt.Sprint(v), 60)
			}
		}
		rows = append(rows, cells)
	}
	foot := fmt.Sprintf("\n%d row(s), as of %s", r.RowCount, r.AsOf.UTC().Format(time.RFC3339))
	if r.Cached {
		foot += " (kept result)"
	}
	if r.Truncated {
		foot += fmt.Sprintf("; cut at %d rows", r.RowLimit)
	}
	for _, w := range r.Warnings {
		if !strings.HasPrefix(w, "The query has more rows") {
			foot += "\nwarning: " + w
		}
	}
	return table(rows) + foot
}

func (a *app) chartsExportCmd() *cobra.Command {
	var file string
	var force bool
	cmd := &cobra.Command{
		Use:   "export <dashboard>",
		Short: "Write a dashboard and its charts to a JSON file",
		Long: "Writes the dashboard (id or name) with the charts its tiles use. Connections are named, never identified, and no\n" +
			"credentials are included. Without --file the JSON goes to standard output.",
		Example: "  dbview charts export \"Sales overview\" --file sales.json\n  dbview charts export sales > sales.json",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			d, err := a.chartsService(ctx)
			if err != nil {
				return Result{}, err
			}
			f, err := d.Export(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			var buf strings.Builder
			enc := json.NewEncoder(&buf)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			if err := enc.Encode(f); err != nil {
				return Result{}, errs.Wrap(errs.Internal, "Could not write the dashboard file.", err)
			}
			if file == "" {
				return Result{Data: f, Human: strings.TrimRight(buf.String(), "\n")}, nil
			}
			flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
			if force {
				flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			}
			out, err := os.OpenFile(file, flags, 0o600) //nolint:gosec // the user names the file on purpose
			if err != nil {
				e := errs.Wrap(errs.InvalidArgument, "Could not create the file.", err).WithDetail(file)
				if os.IsExist(err) {
					e = e.WithHint("Use --force to replace it.")
				}
				return Result{}, e
			}
			_, werr := out.WriteString(buf.String())
			if cerr := out.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return Result{}, errs.Wrap(errs.Internal, "Could not write the file.", werr).WithDetail(file)
			}
			return Result{Data: map[string]any{"file": file, "charts": len(f.Charts), "tiles": len(f.Dashboard.Tiles)},
				Human: fmt.Sprintf("Wrote %q with %d chart(s) to %s.", f.Dashboard.Name, len(f.Charts), file)}, nil
		}),
	}
	cmd.Flags().StringVar(&file, "file", "", "write to this file instead of standard output")
	cmd.Flags().BoolVar(&force, "force", false, "replace the file if it exists")
	return cmd
}
