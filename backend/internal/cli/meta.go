package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/domain"
	coreschema "github.com/codecollab-co/dbview/core/schema"
)

const kindFlagHelp = "table, view, materialized_view, sequence, function, procedure, trigger, index or type"

func (a *app) metaCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "meta", Short: "Read database structure"}
	cmd.AddCommand(a.metaDatabasesCmd(), a.metaSchemasCmd(), a.metaTablesCmd(), a.metaTableCmd(), a.metaDDLCmd(), a.metaSearchCmd())
	return cmd
}

func (a *app) metaDatabasesCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "databases <connection>",
		Short:   "List the databases on the server",
		Example: "  dbview meta databases pg --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				list, err := s.Core.Databases(ctx, args[0])
				if err != nil {
					return Result{}, err
				}
				names := make([]string, len(list))
				for i, c := range list {
					names[i] = c.Name
				}
				return Result{Data: list, Human: strings.Join(names, "\n")}, nil
			})(cmd, args)
		},
	}
}

func (a *app) metaSchemasCmd() *cobra.Command {
	var database string
	cmd := &cobra.Command{
		Use:     "schemas <connection>",
		Short:   "List the schemas of a database",
		Example: "  dbview meta schemas pg --database appdb",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				list, err := s.Core.Schemas(ctx, args[0], database)
				if err != nil {
					return Result{}, err
				}
				rows := [][]string{{"SCHEMA", "SYSTEM"}}
				for _, sc := range list {
					rows = append(rows, []string{sc.Name, strconv.FormatBool(sc.System)})
				}
				return Result{Data: list, Human: table(rows)}, nil
			})(cmd, args)
		},
	}
	cmd.Flags().StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	return cmd
}

func (a *app) metaTablesCmd() *cobra.Command {
	var database, schema, kind, search string
	var pageNo, pageSize *int
	cmd := &cobra.Command{
		Use:     "tables <connection>",
		Short:   "List the objects of one kind in a schema",
		Example: "  dbview meta tables pg --schema public\n  dbview meta tables pg --schema public --page-no 2 --page-size 50 --json\n  dbview meta tables pg --kind view --search order",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				var list []domain.ObjectRef
				if search != "" {
					found, err := s.Core.Search(ctx, args[0], coreschema.SearchQuery{Database: database, Schema: schema, Text: search, Kinds: []domain.ObjectKind{domain.ObjectKind(kind)}})
					if err != nil {
						return Result{}, err
					}
					for _, m := range found.Matches {
						list = append(list, m.ObjectRef)
					}
				} else if list, err = s.Core.Objects(ctx, args[0], database, schema, domain.ObjectKind(kind)); err != nil {
					return Result{}, err
				}
				list, page, err := paginate(list, *pageNo, *pageSize)
				if err != nil {
					return Result{}, err
				}
				names := make([]string, len(list))
				for i, o := range list {
					names[i] = o.Schema + "." + o.Name
					if o.Table != "" {
						names[i] += " (on " + o.Table + ")"
					}
					if o.Args != "" {
						names[i] += "(" + o.Args + ")"
					}
				}
				return Result{Data: list, Human: strings.Join(names, "\n") + pageNote(page), Page: page}, nil
			})(cmd, args)
		},
	}
	pageNo, pageSize = pageFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	f.StringVar(&kind, "kind", string(domain.KindTable), kindFlagHelp)
	f.StringVar(&search, "search", "", "only names that contain this text (ignoring case); without --schema every non-system schema is searched")
	return cmd
}

func (a *app) metaTableCmd() *cobra.Command {
	var database, schema string
	cmd := &cobra.Command{
		Use:     "table <connection> <name>",
		Short:   "Show a table or view: columns, keys, indexes, foreign keys, constraints, comment and size",
		Example: "  dbview meta table pg orders --schema public --json",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				name, sch, err := splitTable(args[1], schema)
				if err != nil {
					return Result{}, err
				}
				d, err := s.Core.Table(ctx, args[0], database, sch, name)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: d, Human: tableHuman(d)}, nil
			})(cmd, args)
		},
	}
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	return cmd
}

// tableHuman writes the sections a table has; a section the database does not have is left out.
func tableHuman(d domain.TableDetail) string {
	var b strings.Builder
	title := d.Ref.Name
	if d.Ref.Schema != "" {
		title = d.Ref.Schema + "." + title
	}
	fmt.Fprintf(&b, "%s (%s)\n", title, strings.ReplaceAll(string(d.Ref.Kind), "_", " "))
	var facts []string
	for _, kv := range [][2]string{{"owner", d.Owner}, {"engine", d.Engine}, {"charset", d.Charset}, {"collation", d.Collation}} {
		if kv[1] != "" {
			facts = append(facts, kv[0]+" "+kv[1])
		}
	}
	if st := d.Stats; st != nil {
		if st.RowEstimate != nil {
			facts = append(facts, fmt.Sprintf("rows ~%d", *st.RowEstimate))
		}
		if st.DataBytes != nil {
			facts = append(facts, "data "+byteSize(*st.DataBytes))
		}
		if st.IndexBytes != nil {
			facts = append(facts, "indexes "+byteSize(*st.IndexBytes))
		}
		if st.CreatedAt != nil {
			facts = append(facts, "created "+st.CreatedAt.UTC().Format("2006-01-02 15:04:05")+" UTC")
		}
		if st.UpdatedAt != nil {
			facts = append(facts, "updated "+st.UpdatedAt.UTC().Format("2006-01-02 15:04:05")+" UTC")
		}
	}
	if len(facts) > 0 {
		b.WriteString(strings.Join(facts, ", ") + "\n")
	}
	if d.Comment != "" {
		b.WriteString("comment: " + d.Comment + "\n")
	}
	b.WriteString("\n")
	rows := [][]string{{"#", "COLUMN", "TYPE", "NULL", "DEFAULT", "EXTRA", "COMMENT"}}
	for _, c := range d.Columns {
		var extra []string
		if c.AutoIncrement {
			extra = append(extra, "auto-increment")
		}
		if c.Identity != "" {
			extra = append(extra, "identity "+c.Identity)
		}
		if c.Generated != nil {
			kind := "virtual"
			if c.Generated.Stored {
				kind = "stored"
			}
			extra = append(extra, "generated "+kind+": "+c.Generated.Expression)
		}
		rows = append(rows, []string{strconv.Itoa(c.Position), c.Name, c.TypeName, strconv.FormatBool(c.Nullable), c.Default, strings.Join(extra, "; "), c.Comment})
	}
	b.WriteString(table(rows))
	b.WriteString("\n\nprimary key: " + strings.Join(d.PrimaryKey, ", "))
	if len(d.Indexes) > 0 {
		rows = [][]string{{"INDEX", "COLUMNS", "UNIQUE", "PRIMARY", "METHOD", "WHERE", "INCLUDE", "VISIBLE"}}
		for _, ix := range d.Indexes {
			visible := ""
			if ix.Visible != nil {
				visible = strconv.FormatBool(*ix.Visible)
			}
			rows = append(rows, []string{ix.Name, strings.Join(ix.Columns, ", "), strconv.FormatBool(ix.Unique), strconv.FormatBool(ix.Primary), ix.Method, ix.Where, strings.Join(ix.Include, ", "), visible})
		}
		b.WriteString("\n\nindexes:\n" + table(rows))
	}
	if len(d.ForeignKeys) > 0 {
		rows = [][]string{{"FOREIGN KEY", "COLUMNS", "REFERENCES", "ON UPDATE", "ON DELETE", "DEFERRABLE"}}
		for _, fk := range d.ForeignKeys {
			ref := fk.RefTable
			if fk.RefSchema != "" {
				ref = fk.RefSchema + "." + ref
			}
			deferrable := ""
			if fk.Deferrable {
				deferrable = "yes"
				if fk.InitiallyDeferred {
					deferrable = "initially deferred"
				}
			}
			rows = append(rows, []string{fk.Name, strings.Join(fk.Columns, ", "), ref + " (" + strings.Join(fk.RefColumns, ", ") + ")", fk.OnUpdate, fk.OnDelete, deferrable})
		}
		b.WriteString("\n\nforeign keys:\n" + table(rows))
	}
	if len(d.Uniques) > 0 {
		b.WriteString("\n\nunique constraints:")
		for _, u := range d.Uniques {
			b.WriteString("\n  " + strings.TrimSpace(u.Name+" ("+strings.Join(u.Columns, ", ")+")"))
		}
	}
	if len(d.Checks) > 0 {
		b.WriteString("\n\ncheck constraints:")
		for _, c := range d.Checks {
			b.WriteString("\n  " + strings.TrimSpace(c.Name+" "+c.Expression))
		}
	}
	return b.String()
}

func byteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	f, suffix := float64(n), "KMGTPE"
	i := -1
	for f >= unit && i < len(suffix)-1 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %ciB", f, suffix[i])
}

func (a *app) metaDDLCmd() *cobra.Command {
	var database, schema, kind, argTypes, onTable string
	cmd := &cobra.Command{
		Use:     "ddl <connection> <name>",
		Short:   "Show the CREATE statements of an object",
		Example: "  dbview meta ddl pg orders --schema public\n  dbview meta ddl pg order_total --kind function --args \"integer, numeric\"\n  dbview meta ddl pg orders_audit --kind trigger --on orders",
		Long: "Show the CREATE statements of a table, view, materialized view, sequence, function, procedure, trigger, index or type.\n" +
			"MySQL, MariaDB, SQLite, Oracle and SQL Server give the server's own text. PostgreSQL has no such call, so the statements\n" +
			"are rebuilt from the system catalogs, with the indexes, constraints, comments, owned sequences and partitions (data.source says which).\n" +
			"A table's DDL includes what recreates it. Overloaded functions need --args; a trigger or index name that exists on\n" +
			"two tables needs --on.",
		Args: cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			d, err := s.Core.DDL(ctx, args[0], database, domain.ObjectRef{Schema: schema, Name: args[1], Kind: domain.ObjectKind(kind), Args: argTypes, Table: onTable})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: d.SQL}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "schema (default: the connection's default schema)")
	f.StringVar(&kind, "kind", string(domain.KindTable), kindFlagHelp)
	f.StringVar(&argTypes, "args", "", "argument types of the function or procedure, to pick one overload")
	f.StringVar(&onTable, "on", "", "the table a trigger or index belongs to")
	return cmd
}

func (a *app) metaSearchCmd() *cobra.Command {
	var database, schema string
	var kinds []string
	var columns bool
	var limit int
	cmd := &cobra.Command{
		Use:     "search <connection> <text>",
		Short:   "Find objects (and, with --columns, columns) by part of their name",
		Example: "  dbview meta search pg order\n  dbview meta search pg email --columns --limit 20 --json",
		Args:    cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			ks := make([]domain.ObjectKind, len(kinds))
			for i, k := range kinds {
				ks[i] = domain.ObjectKind(k)
			}
			res, err := s.Core.Search(ctx, args[0], coreschema.SearchQuery{Database: database, Schema: schema, Text: args[1], Kinds: ks, Columns: columns, Limit: limit})
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"KIND", "SCHEMA", "NAME", "COLUMN"}}
			for _, m := range res.Matches {
				name := m.Name
				if m.Table != "" {
					name = m.Table + "." + m.Name
				}
				rows = append(rows, []string{string(m.Kind), m.Schema, name, m.Column})
			}
			human := "No match."
			if len(res.Matches) > 0 {
				human = table(rows)
			}
			if res.Truncated {
				human += "\n(more matches exist; narrow the text, give --schema or raise --limit)"
			}
			return Result{Data: res, Human: human}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&database, "database", "", "database to look in (default: the connection's own)")
	f.StringVar(&schema, "schema", "", "only this schema (default: every non-system schema)")
	f.StringSliceVar(&kinds, "kind", nil, "object kinds: "+kindFlagHelp+" (default: table, view, materialized_view, sequence, function, procedure)")
	f.BoolVar(&columns, "columns", false, "also match column names")
	f.IntVar(&limit, "limit", 0, "most matches to return (default and maximum "+strconv.Itoa(coreschema.MaxSearchResults)+")")
	return cmd
}
