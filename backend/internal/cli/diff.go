package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func init() { registerGroup((*app).diffCmd) }

func (a *app) diffCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Compare two schemas and plan the migration",
		Long: "Compares two schemas of the same database family (two connections, two databases of one server, or two schemas of\n" +
			"one database): tables, columns, indexes, keys, constraints, views, routines, triggers and sequences. `diff plan` writes\n" +
			"the statements that make one side match the other, with risk notes, and changes nothing. Apply a plan from the app, which\n" +
			"runs it through the Guard in one transaction where the database has transactional DDL.",
	}
	cmd.AddCommand(a.diffCompareCmd(), a.diffPlanCmd())
	return cmd
}

// sides holds the flags that say which schema each side is.
type sides struct{ sourceDB, sourceSchema, targetDB, targetSchema string }

func (s *sides) add(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&s.sourceDB, "source-database", "", "database of the source connection (default: its own)")
	f.StringVar(&s.sourceSchema, "source-schema", "", "schema of the source (default: its default schema; MySQL and MariaDB: the database)")
	f.StringVar(&s.targetDB, "target-database", "", "database of the target connection (default: its own)")
	f.StringVar(&s.targetSchema, "target-schema", "", "schema of the target (default: its default schema; MySQL and MariaDB: the database)")
}

func (s *sides) request(args []string) diff.Request {
	return diff.Request{
		Source: diff.Ref{Connection: args[0], Database: s.sourceDB, Schema: s.sourceSchema},
		Target: diff.Ref{Connection: args[1], Database: s.targetDB, Schema: s.targetSchema},
	}
}

func (a *app) diffService(ctx context.Context) (*diff.Service, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	return diff.New(s.Connections, ddlService(s)), nil
}

func (a *app) diffCompareCmd() *cobra.Command {
	var sd sides
	cmd := &cobra.Command{
		Use:   "compare <source> <target>",
		Short: "List what differs between two schemas",
		Long: "Lists the objects that are not the same, seen from the source towards the target: added (only in the source), removed\n" +
			"(only in the target) or changed. Tables show the column, index, key and constraint differences.",
		Example: "  dbview diff compare dev prod\n  dbview diff compare pg pg --source-schema staging --target-schema public --json",
		Args:    cobra.ExactArgs(2),
		RunE: a.runCmd(func(ctx context.Context, _ *cobra.Command, args []string) (Result, error) {
			svc, err := a.diffService(ctx)
			if err != nil {
				return Result{}, err
			}
			res, err := svc.Compare(ctx, sd.request(args))
			if err != nil {
				return Result{}, err
			}
			return Result{Data: res, Human: renderDiff(res)}, nil
		}),
	}
	sd.add(cmd)
	return cmd
}

func (a *app) diffPlanCmd() *cobra.Command {
	var sd sides
	var direction string
	var items []string
	var sqlOnly bool
	cmd := &cobra.Command{
		Use:   "plan <source> <target>",
		Short: "Show the statements that make one schema match the other; changes nothing",
		Long: "Works out the migration with the same planner as `ddl plan`: the exact statements in the order they run, a risk note for\n" +
			"each (data loss, locks, dependencies), the Guard's verdict for the connection it would run on, and a fingerprint.\n" +
			"--direction to-target (default) changes the target to match the source; to-source changes the source to match the target.\n" +
			"--item picks items from `diff compare` (for example table:orders); without it every item that has a plan is included.",
		Example: "  dbview diff plan dev prod\n  dbview diff plan dev prod --direction to-source --item table:orders --item view:v_totals\n  dbview diff plan dev prod --sql > migrate.sql",
		Args:    cobra.ExactArgs(2),
		RunE: a.runCmd(func(ctx context.Context, _ *cobra.Command, args []string) (Result, error) {
			dir := diff.Direction(strings.ReplaceAll(direction, "-", "_"))
			if !dir.Valid() {
				return Result{}, errs.Newf(errs.InvalidArgument, "Unknown direction %q.", direction).WithDetail("field: direction").WithHint("Use to-target or to-source.")
			}
			svc, err := a.diffService(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := svc.Plan(ctx, diff.PlanRequest{Request: sd.request(args), Direction: dir, Keys: items, Caller: guard.Caller{Type: guard.CallerCLI}})
			if err != nil {
				return Result{}, err
			}
			human := renderDDLPlan(p.Plan)
			if sqlOnly {
				human = planScript(p)
			}
			for _, s := range p.Skipped {
				if !sqlOnly {
					human += fmt.Sprintf("\nSkipped %s: %s", s.Key, s.Reason)
				}
			}
			return Result{Data: p, Human: human}, nil
		}),
	}
	sd.add(cmd)
	cmd.Flags().StringVar(&direction, "direction", "to-target", "to-target: change the target to match the source; to-source: the other way")
	cmd.Flags().StringArrayVar(&items, "item", nil, "an item key from 'diff compare', for example table:orders (repeat for several)")
	cmd.Flags().BoolVar(&sqlOnly, "sql", false, "print only the SQL script")
	return cmd
}

// planScript is the plan as a SQL script: each statement with its purpose as a comment.
func planScript(p diff.Plan) string {
	var b strings.Builder
	for _, s := range p.Plan.Steps {
		fmt.Fprintf(&b, "-- %s\n%s;\n\n", strings.ReplaceAll(s.Purpose, "\n", " "), strings.TrimRight(strings.TrimSpace(s.SQL), ";"))
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderDiff(r diff.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Source: %s (%s, schema %s, %d tables)\nTarget: %s (%s, schema %s, %d tables)\n", r.Source.Connection, r.Source.Server, r.Source.Schema, r.Source.Tables,
		r.Target.Connection, r.Target.Server, r.Target.Schema, r.Target.Tables)
	if r.Identical {
		fmt.Fprintf(&b, "\nThe schemas are the same (%d objects compared).", r.Counts.Same)
		return b.String()
	}
	rows := [][]string{{"STATUS", "KIND", "NAME", "DETAIL"}}
	for _, it := range r.Items {
		name := it.Name
		if it.Arguments != "" {
			name += "(" + it.Arguments + ")"
		}
		if it.Table != "" {
			name += " on " + it.Table
		}
		var detail []string
		for _, c := range it.Changes {
			d := c.Op + " " + c.Part
			if c.Name != "" {
				d += " " + c.Name
			}
			detail = append(detail, d)
		}
		rows = append(rows, []string{it.Status, it.Kind, name, strings.Join(detail, "; ")})
	}
	fmt.Fprintf(&b, "\n%s\n\n%d added, %d removed, %d changed, %d same.", table(rows), r.Counts.Added, r.Counts.Removed, r.Counts.Changed, r.Counts.Same)
	return b.String()
}
