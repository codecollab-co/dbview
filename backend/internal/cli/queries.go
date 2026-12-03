package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

func (a *app) savedSvc(ctx context.Context) (*query.Saved, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Saved == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no saved-query store.")
	}
	return s.Saved, nil
}

func (a *app) queriesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "queries", Short: "Saved queries"}

	var connection string
	list := &cobra.Command{
		Use:   "list",
		Short: "List saved queries",
		Args:  cobra.NoArgs,
		RunE: a.runArgs(func(ctx context.Context, _ []string) (Result, error) {
			s, err := a.savedSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			qs, err := s.List(ctx, connection)
			if err != nil {
				return Result{}, err
			}
			human := "No saved queries yet. Save one with `dbview queries save`."
			if len(qs) > 0 {
				rows := [][]string{{"FOLDER", "NAME", "CONNECTION", "SQL", "ID"}}
				for _, q := range qs {
					scope := q.ConnectionName
					if scope == "" {
						scope = "(any)"
					}
					rows = append(rows, []string{q.Folder, q.Name, scope, oneLine(strings.TrimSpace(q.SQL), 50), q.ID})
				}
				human = table(rows)
			}
			return Result{Data: qs, Human: human}, nil
		}),
	}
	list.Flags().StringVar(&connection, "connection", "", "only queries saved for this connection (name or id)")

	get := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a saved query; the human output is the SQL alone",
		Args:  cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.savedSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			q, err := s.Resolve(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			return Result{Data: q, Human: q.SQL}, nil
		}),
	}

	var (
		name, sqlText, file, folder string
		saveConn                    string
		overwrite, dryRun           bool
	)
	save := &cobra.Command{
		Use:   "save",
		Short: "Save a query under a name",
		Args:  cobra.NoArgs,
		RunE: a.runArgs(func(ctx context.Context, _ []string) (Result, error) {
			text, err := a.readSQL(sqlText, file)
			if err != nil {
				return Result{}, err
			}
			in := query.SaveInput{Connection: saveConn, Folder: folder, Name: name, SQL: text, Overwrite: overwrite}
			if dryRun {
				return Result{Data: map[string]any{"dryRun": true, "action": "save", "name": name, "folder": folder, "connection": saveConn},
					Human: "Would save query " + name + ". Nothing was changed."}, nil
			}
			s, err := a.savedSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			q, err := s.Save(ctx, in)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: q, Human: "Saved query " + q.Name + " (" + q.ID + ")"}, nil
		}),
	}
	f := save.Flags()
	f.StringVar(&name, "name", "", "name of the saved query (required)")
	f.StringVar(&sqlText, "sql", "", "the SQL to save")
	f.StringVar(&file, "file", "", "read the SQL from a file (- for standard input)")
	f.StringVar(&saveConn, "connection", "", "tie the query to one connection (name or id); default: any connection")
	f.StringVar(&folder, "folder", "", "folder to keep it in, for example reports/daily")
	f.BoolVar(&overwrite, "overwrite", false, "replace a saved query that has the same name, folder and connection")
	f.BoolVar(&dryRun, "dry-run", false, "show what would be saved without saving")
	_ = save.MarkFlagRequired("name")

	var yes, delDry bool
	del := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a saved query",
		Args:  cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.savedSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			q, err := s.Resolve(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			if delDry {
				return Result{Data: map[string]any{"dryRun": true, "action": "delete", "id": q.ID, "name": q.Name},
					Human: "Would delete saved query " + q.Name + ". Nothing was changed."}, nil
			}
			if !yes {
				return Result{}, needsYes("Deleting the saved query "+q.Name, "delete")
			}
			if err := s.Delete(ctx, q.ID); err != nil {
				return Result{}, err
			}
			return Result{Data: map[string]string{"deleted": q.ID}, Human: "Deleted saved query " + q.Name}, nil
		}),
	}
	del.Flags().BoolVar(&yes, "yes", false, "confirm the deletion")
	del.Flags().BoolVar(&delDry, "dry-run", false, "show what would be deleted without deleting")

	cmd.AddCommand(list, get, save, del)
	return cmd
}
