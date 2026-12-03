package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func init() { registerGroup((*app).ddlCmd) }

// maxDDLFile is the largest definition file the CLI reads.
const maxDDLFile = 5 << 20

func (a *app) ddlCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ddl",
		Short: "Plan and apply schema changes",
		Long: "Every schema change is a plan first: the exact statements that would run, with risk notes (data loss, locks,\n" +
			"dependencies). `ddl plan` shows it and changes nothing. `ddl apply` runs the same plan through the Guard and needs\n" +
			"--yes; without it the plan is printed and the exit code is 4. A failing step stops the run and says what already ran.\n" +
			"Agents have no ddl commands.",
	}
	cmd.AddCommand(a.ddlPlanCmd(), a.ddlApplyCmd(), a.ddlTypesCmd(), a.ddlTableCmd(), a.ddlObjectsCmd(), a.ddlDefinitionCmd())
	return cmd
}

// ddlSpecHelp lists the fields of a definition file. A test checks it against the ddl types, so it cannot go stale.
const ddlSpecHelp = `Spec (the whole file when it has an "action"):
  action        create_database, drop_database, create_schema, drop_schema, create_table, alter_table, drop_table,
                truncate_table, rename_table, copy_table, create_view, replace_view, drop_view, create_routine,
                replace_routine, drop_routine
  database, schema, name, newName   which object (newName: rename_table, copy_table)
  table         the wanted table (create_table, alter_table), see below
  withData, cascade, ifNotExists    booleans
  charset, collation                create_database
  definition    create_view, replace_view: the SELECT; routines: the full CREATE statement
  routine       function, procedure or trigger;  onTable: the trigger's table;  arguments: "integer, text"
Table (also the whole file with --action create-table or alter-table):
  name, comment, engine, charset, collation
  columns       list of {name, from (rename), type, length, precision, scale, native, notNull, default, identity, comment}
  primaryKey    {name, columns}
  uniques       list of {name, columns}
  checks        list of {name, expr}
  foreignKeys   list of {name, columns, refSchema, refTable, refColumns, onDelete, onUpdate}
  indexes       list of {name, columns, unique, method, raw}
Column types are portable names: run "dbview ddl types <connection>" for them and what each becomes on that database.
To start from a real table, run "dbview ddl table <connection> <name> --json" and edit its output.`

// specFlags are the flags that build a Spec for simple changes.
type specFlags struct {
	file, action, database, schema, name, newName string
	definition, definitionFile, routine           string
	onTable, arguments, charset, collation        string
	withData, cascade, ifNotExists                bool
}

func (f *specFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.file, "file", "", "JSON definition: a full spec with an \"action\", or a bare table with --action create-table or alter-table (- for standard input)")
	fl.StringVar(&f.action, "action", "", "create-database, drop-database, create-schema, drop-schema, create-table, alter-table, drop-table, truncate-table, rename-table, copy-table, create-view, replace-view, drop-view, create-routine, replace-routine, drop-routine")
	fl.StringVar(&f.database, "database", "", "database to work in (default: the connection's own)")
	fl.StringVar(&f.schema, "schema", "", "schema (MySQL and MariaDB: the database that holds the object)")
	fl.StringVar(&f.name, "name", "", "the object: database, schema, table, view or routine")
	fl.StringVar(&f.newName, "new-name", "", "rename-table, copy-table: the new name")
	fl.BoolVar(&f.withData, "with-data", false, "copy-table: copy the rows too")
	fl.BoolVar(&f.cascade, "cascade", false, "drop-table, drop-view, drop-schema, truncate-table: add CASCADE (PostgreSQL only)")
	fl.BoolVar(&f.ifNotExists, "if-not-exists", false, "create actions: succeed with nothing to do when the object exists")
	fl.StringVar(&f.definition, "definition", "", "create-view, replace-view: the SELECT; routines: the full CREATE statement")
	fl.StringVar(&f.definitionFile, "definition-file", "", "read the definition from a file (- for standard input)")
	fl.StringVar(&f.routine, "routine", "", "routine actions: function, procedure or trigger")
	fl.StringVar(&f.onTable, "on-table", "", "routine actions on a trigger: its table")
	fl.StringVar(&f.arguments, "arguments", "", "routine actions on a PostgreSQL function or procedure: argument types, for example \"integer, text\"")
	fl.StringVar(&f.charset, "charset", "", "create-database: character set (PostgreSQL: encoding)")
	fl.StringVar(&f.collation, "collation", "", "create-database: collation (MySQL and MariaDB)")
}

func readLimited(a *app, file string, what string) ([]byte, error) {
	r := io.Reader(a.env.In)
	if file != "-" {
		f, err := os.Open(file) //nolint:gosec // the user names the file on purpose
		if err != nil {
			return nil, errs.Wrap(errs.InvalidArgument, "Could not open the "+what+" file.", err).WithDetail(file)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	if r == nil {
		return nil, errs.New(errs.InvalidArgument, "There is no standard input to read the "+what+" from.")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxDDLFile+1))
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "Could not read the "+what+".", err)
	}
	if len(b) > maxDDLFile {
		return nil, errs.Newf(errs.InvalidArgument, "The %s is larger than %d MB.", what, maxDDLFile>>20)
	}
	return b, nil
}

// spec builds the Spec from the file and the flags; a flag that was given wins over the file.
func (f *specFlags) spec(a *app, cmd *cobra.Command) (ddl.Spec, error) {
	var sp ddl.Spec
	if f.file != "" {
		raw, err := readLimited(a, f.file, "definition")
		if err != nil {
			return sp, err
		}
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(raw, &probe); err != nil {
			return sp, errs.Wrap(errs.InvalidArgument, "The definition file is not a JSON object.", err)
		}
		if _, ok := probe["action"]; ok {
			if err := json.Unmarshal(raw, &sp); err != nil {
				return sp, err
			}
		} else {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			var t ddl.Table
			if err := dec.Decode(&t); err != nil {
				return sp, errs.Wrap(errs.InvalidArgument, "The definition is not valid: "+err.Error(), err).WithHint("Give a spec with an \"action\", or a table with --action create-table or alter-table.")
			}
			sp.Table = &t
		}
	}
	set := func(name string) bool { return cmd.Flags().Changed(name) }
	if set("action") {
		sp.Action = ddl.Action(strings.ReplaceAll(f.action, "-", "_"))
	}
	if sp.Action == "" {
		return sp, errs.New(errs.InvalidArgument, "Say what to do with --action, or put an \"action\" in the definition file.").WithDetail("field: action")
	}
	for _, o := range []struct {
		flag string
		dst  *string
		src  string
	}{{"database", &sp.Database, f.database}, {"schema", &sp.Schema, f.schema}, {"name", &sp.Name, f.name}, {"new-name", &sp.NewName, f.newName},
		{"routine", (*string)(&sp.Routine), f.routine}, {"on-table", &sp.OnTable, f.onTable}, {"arguments", &sp.Arguments, f.arguments},
		{"charset", &sp.Charset, f.charset}, {"collation", &sp.Collation, f.collation}, {"definition", &sp.Definition, f.definition}} {
		if set(o.flag) {
			*o.dst = o.src
		}
	}
	for _, o := range []struct {
		flag string
		dst  *bool
		src  bool
	}{{"with-data", &sp.WithData, f.withData}, {"cascade", &sp.Cascade, f.cascade}, {"if-not-exists", &sp.IfNotExists, f.ifNotExists}} {
		if set(o.flag) {
			*o.dst = o.src
		}
	}
	if set("definition-file") {
		if set("definition") {
			return sp, errs.New(errs.InvalidArgument, "Use either --definition or --definition-file, not both.")
		}
		raw, err := readLimited(a, f.definitionFile, "definition")
		if err != nil {
			return sp, err
		}
		sp.Definition = string(raw)
	}
	return sp, nil
}

func (a *app) ddlPlanCmd() *cobra.Command {
	var f specFlags
	cmd := &cobra.Command{
		Use:   "plan <connection>",
		Short: "Show the statements and risks of a schema change; changes nothing",
		Long: "Show what a change would run, without running it. Describe the change with flags (--action drop-table --name old_orders) or\n" +
			"with a JSON file (--file, or - for standard input). The file is either a spec with an \"action\", or a bare table with\n" +
			"--action create-table or alter-table. An unknown field is an error, so a typo never passes silently.\n\n" + ddlSpecHelp,
		Example: "  dbview ddl plan pg --file orders.json                      # alter or create a table from its definition\n" +
			"  dbview ddl plan pg --action drop-table --name old_orders\n" +
			"  dbview ddl plan pg --action copy-table --name orders --new-name orders_bak --with-data\n" +
			"  dbview ddl plan pg --action create-view --name v --definition \"select id from orders\"",
		Args: cobra.ExactArgs(1),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			sp, err := f.spec(a, cmd)
			if err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := ddlService(s).Plan(ctx, ddl.Request{Connection: args[0], Caller: guard.Caller{Type: guard.CallerCLI}, Spec: sp})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: p, Human: renderDDLPlan(p)}, nil
		}),
	}
	f.add(cmd)
	return cmd
}

func (a *app) ddlApplyCmd() *cobra.Command {
	var f specFlags
	var yes bool
	var fingerprint string
	cmd := &cobra.Command{
		Use:   "apply <connection>",
		Short: "Run a schema change after showing its plan (needs --yes)",
		Long: "Plans the change exactly like `ddl plan`, then runs it through the Guard. Without --yes nothing runs: the plan is\n" +
			"printed and the exit code is 4. A read-only connection refuses it. PostgreSQL and SQLite plans run in one transaction and\n" +
			"roll back on a failure; MySQL and MariaDB commit each statement, so the report says which steps already ran.\n" +
			"--fingerprint pins the plan you reviewed: if the database or the definition changed since, nothing runs.",
		Example: "  dbview ddl apply pg --file orders.json --yes\n  dbview ddl apply pg --action drop-table --name old_orders --fingerprint 3fa9c1d2e4b50a77 --yes",
		Args:    cobra.ExactArgs(1),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			sp, err := f.spec(a, cmd)
			if err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			req := ddl.Request{Connection: args[0], Caller: guard.Caller{Type: guard.CallerCLI}, Spec: sp}
			svc := ddlService(s)
			p, err := svc.Plan(ctx, req)
			if err != nil {
				return Result{}, err
			}
			if fingerprint != "" && fingerprint != p.Fingerprint {
				return Result{}, withData{err: errs.New(errs.Conflict, "The plan is not the one that was reviewed: the definition or the database changed.").
					WithNextAction("replan").WithHint("Run `ddl plan` again and review the new statements."), data: p}
			}
			out, err := svc.Apply(ctx, ddl.ApplyRequest{Request: req, Approved: yes, Fingerprint: p.Fingerprint})
			switch {
			case err == nil:
				return Result{Data: out, Human: renderDDLApplied(out)}, nil
			case errs.CodeOf(err) == errs.NeedsApproval && !a.asJSON:
				_, _ = fmt.Fprintln(a.env.Out, renderDDLPlan(p))
				return Result{}, err
			case out.Failed > 0 || errs.CodeOf(err) == errs.NeedsApproval:
				if !a.asJSON && out.Failed > 0 {
					_, _ = fmt.Fprintln(a.env.Out, renderDDLApplied(out))
				}
				return Result{}, withData{err: err, data: out}
			}
			return Result{}, err
		}),
	}
	f.add(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm: run the plan")
	cmd.Flags().StringVar(&fingerprint, "fingerprint", "", "run only if the plan has this fingerprint (printed by plan)")
	return cmd
}

func (a *app) ddlTypesCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "types <connection>",
		Example: "  dbview ddl types pg",
		Short:   "List the portable column types and what each becomes on this database",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			list, err := ddlService(s).Types(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"TYPE", "TAKES", "BECOMES", "MEANING"}}
			for _, t := range list {
				rows = append(rows, []string{t.ID, strings.Join(t.Takes, ", "), t.Native, t.Label})
			}
			return Result{Data: list, Human: table(rows)}, nil
		}),
	}
}

func (a *app) ddlTableCmd() *cobra.Command {
	var database, schema string
	cmd := &cobra.Command{
		Use:     "table <connection> <name>",
		Example: "  dbview ddl table pg orders > orders.json",
		Short:   "Print a table as a definition (JSON) you can edit and give to `ddl plan --file`",
		Args:    cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			t, err := ddlService(s).Table(ctx, args[0], database, schema, args[1])
			if err != nil {
				return Result{}, err
			}
			b, _ := json.MarshalIndent(t, "", "  ")
			return Result{Data: t, Human: string(b)}, nil
		}),
	}
	cmd.Flags().StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	cmd.Flags().StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	return cmd
}

func (a *app) ddlObjectsCmd() *cobra.Command {
	var database, schema, kind string
	cmd := &cobra.Command{
		Use:     "objects <connection>",
		Example: "  dbview ddl objects pg --kind function --schema public",
		Short:   "List views, functions, procedures or triggers",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			list, err := ddlService(s).List(ctx, args[0], database, schema, kind)
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"NAME", "TABLE", "ARGUMENTS"}}
			for _, o := range list {
				rows = append(rows, []string{o.Name, o.Table, o.Arguments})
			}
			return Result{Data: list, Human: table(rows)}, nil
		}),
	}
	cmd.Flags().StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	cmd.Flags().StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	cmd.Flags().StringVar(&kind, "kind", "view", "view, function, procedure or trigger")
	return cmd
}

func (a *app) ddlDefinitionCmd() *cobra.Command {
	var database, schema, kind, arguments, onTable string
	cmd := &cobra.Command{
		Use:     "definition <connection> <name>",
		Example: "  dbview ddl definition pg order_totals --kind view",
		Short:   "Show the CREATE text of a view, function, procedure or trigger",
		Args:    cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			d, err := ddlService(s).Definition(ctx, args[0], database, schema, kind, args[1], arguments, onTable)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: d.SQL}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	f.StringVar(&kind, "kind", "view", "view, function, procedure or trigger")
	f.StringVar(&arguments, "arguments", "", "PostgreSQL: argument types, to tell overloads apart")
	f.StringVar(&onTable, "on-table", "", "trigger: its table, to tell triggers of the same name apart")
	return cmd
}

// renderDDLPlan prints a plan for people: the statements as they will run, each with its risks.
func renderDDLPlan(p ddl.Plan) string {
	var b strings.Builder
	where := string(p.Dialect) + " " + p.Server.Version
	fmt.Fprintf(&b, "Plan: %s on %s (%s)", p.Action, p.Connection, strings.TrimSpace(where))
	if p.Schema != "" {
		fmt.Fprintf(&b, ", schema %s", p.Schema)
	}
	b.WriteString("\n")
	tx := "no (each statement commits at once)"
	if p.Transactional {
		tx = "yes (a failure changes nothing)"
	}
	fmt.Fprintf(&b, "Transactional: %s\nDestructive: %s\nGuard: %s", tx, yesNo(p.Destructive), p.Approval.Verdict)
	if p.Approval.Reason != "" {
		b.WriteString(" - " + p.Approval.Reason)
	}
	fmt.Fprintf(&b, "\nFingerprint: %s\n", p.Fingerprint)
	if p.Empty {
		b.WriteString("\nNothing to do: the database already matches.\n")
	}
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, s.Purpose)
		b.WriteString(indent(strings.TrimRight(s.SQL, ";\n")+";", "   ") + "\n")
		for _, r := range s.Risks {
			fmt.Fprintf(&b, "   [%s] %s: %s\n", r.Level, r.Code, r.Text)
		}
	}
	if len(p.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range p.Warnings {
			b.WriteString(" - " + w + "\n")
		}
	}
	if len(p.Dependencies) > 0 {
		b.WriteString("\nDepends on this object:\n")
		for _, d := range p.Dependencies {
			fmt.Fprintf(&b, " - %s %s %s\n", d.Kind, d.Name, d.Detail)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func yesNo(v bool) string {
	if v {
		return "YES"
	}
	return "no"
}

func indent(s, prefix string) string { return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix) }

// renderDDLApplied prints what ran, step by step.
func renderDDLApplied(r ddl.Applied) string {
	if r.Plan.Empty {
		return "Nothing to do: the database already matches."
	}
	var b strings.Builder
	for _, s := range r.Steps {
		line := strings.SplitN(strings.TrimSpace(s.SQL), "\n", 2)[0]
		fmt.Fprintf(&b, "%2d. %-11s %s\n", s.Index, s.Status, line)
		if s.ErrorMessage != "" {
			fmt.Fprintf(&b, "                error [%s]: %s\n", s.ErrorCode, s.ErrorMessage)
		}
	}
	switch {
	case r.Failed > 0 && r.RolledBack:
		b.WriteString("Step " + fmt.Sprint(r.Failed) + " failed. The transaction was rolled back: nothing changed.")
	case r.Failed > 0:
		fmt.Fprintf(&b, "Step %d failed. %d step(s) ran before it and stay applied.", r.Failed, r.Completed)
	default:
		fmt.Fprintf(&b, "Applied %d statement(s).", r.Completed)
	}
	return b.String()
}
