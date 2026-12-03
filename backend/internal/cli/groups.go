package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// groupView is a connection group as the CLI prints it.
type groupView struct {
	domain.Group
	Connections int `json:"connections"`
}

func (a *app) connGroupsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "groups",
		Short: "List, create, rename and delete connection groups",
		Long: "Groups sort saved connections into folders, the same ones the app shows in its tree. Put a connection in a group with\n" +
			"`connections update <connection> --group <name-or-id>`; `connections list --group <name-or-id>` shows one group.",
	}
	cmd.AddCommand(a.groupListCmd(), a.groupCreateCmd(), a.groupRenameCmd(), a.groupDeleteCmd())
	return cmd
}

func (a *app) groupListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List the groups",
		Example: "  dbview connections groups list --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			groups, err := s.Connections.ListGroups(ctx)
			if err != nil {
				return Result{}, err
			}
			conns, err := s.Core.ListConnections(ctx)
			if err != nil {
				return Result{}, err
			}
			counts := map[domain.GroupID]int{}
			for _, c := range conns {
				counts[c.GroupID]++
			}
			views := make([]groupView, len(groups))
			rows := [][]string{{"NAME", "COLOUR", "CONNECTIONS", "ID"}}
			for i, g := range groups {
				views[i] = groupView{Group: g, Connections: counts[g.ID]}
				rows = append(rows, []string{g.Name, g.Color, strconv.Itoa(counts[g.ID]), string(g.ID)})
			}
			human := "No groups yet. Create one with `dbview connections groups create <name>`."
			if len(groups) > 0 {
				human = table(rows)
			}
			return Result{Data: views, Human: human}, nil
		}),
	}
}

func (a *app) groupCreateCmd() *cobra.Command {
	var colour string
	cmd := &cobra.Command{
		Use:     "create <name>",
		Short:   "Create a group",
		Example: "  dbview connections groups create Production --colour red",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			g, err := s.Connections.SaveGroup(ctx, conn.GroupInput{Name: args[0], Color: colour})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: groupView{Group: g}, Human: fmt.Sprintf("Created group %s (%s).", g.Name, g.ID)}, nil
		}),
	}
	cmd.Flags().StringVar(&colour, "colour", "", "a swatch name such as red or blue, or #rrggbb")
	return cmd
}

func (a *app) groupRenameCmd() *cobra.Command {
	var name, colour string
	cmd := &cobra.Command{
		Use:     "rename <group> [new-name]",
		Short:   "Rename a group or change its colour",
		Example: "  dbview connections groups rename Production Prod\n  dbview connections groups rename Prod --colour #cc3333",
		Args:    cobra.RangeArgs(1, 2),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			if len(args) == 2 {
				name = args[1]
			}
			if name == "" && !cmd.Flags().Changed("colour") {
				return Result{}, errs.New(errs.InvalidArgument, "Give a new name, a --colour, or both.")
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			g, err := s.Connections.ResolveGroup(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			in := conn.GroupInput{ID: g.ID, Name: g.Name, Color: g.Color, Collapsed: g.Collapsed}
			if name != "" {
				in.Name = name
			}
			if cmd.Flags().Changed("colour") {
				in.Color = colour
			}
			saved, err := s.Connections.SaveGroup(ctx, in)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: groupView{Group: saved}, Human: fmt.Sprintf("Group %s is now %s.", g.Name, saved.Name)}, nil
		}),
	}
	cmd.Flags().StringVar(&colour, "colour", "", "a swatch name such as red or blue, or #rrggbb (empty clears it)")
	return cmd
}

func (a *app) groupDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete <group>",
		Short:   "Delete a group; its connections stay and become ungrouped",
		Example: "  dbview connections groups delete Production --yes",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			g, err := s.Connections.ResolveGroup(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			if !yes {
				return Result{}, needsYes(fmt.Sprintf("Deleting group %q", g.Name), "delete the group (its connections stay, ungrouped)")
			}
			if err := s.Connections.DeleteGroup(ctx, g.ID); err != nil {
				return Result{}, err
			}
			return Result{Data: map[string]string{"deleted": string(g.ID)}, Human: "Deleted group " + g.Name}, nil
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the deletion")
	return cmd
}
