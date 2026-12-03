package cli

import (
	"context"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// commandInfo describes one runnable command, for `dbview commands`.
type commandInfo struct {
	Path    string   `json:"path"`
	Use     string   `json:"use"`
	Short   string   `json:"short"`
	Example bool     `json:"hasExample"`
	Flags   []string `json:"flags"`
}

// commandList walks the tree and returns every runnable command, sorted by path. Flags are the
// command's own (not the global ones: --json, --headless, --compact, --pretty).
func commandList(root *cobra.Command) []commandInfo {
	var out []commandInfo
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden || c.Name() == "help" {
			return
		}
		if c.Runnable() && c != root {
			flags := []string{}
			c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if !f.Hidden { // aliases stay out of every listing
					flags = append(flags, "--"+f.Name)
				}
			})
			out = append(out, commandInfo{
				Path: strings.TrimPrefix(c.CommandPath(), root.Name()+" "), Use: c.Use, Short: c.Short, Example: c.Example != "", Flags: flags,
			})
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (a *app) commandsCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:     "commands",
		Short:   "List every command with its flags",
		Example: "  dbview commands\n  dbview commands --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(context.Context) (Result, error) {
			list := commandList(root)
			rows := [][]string{{"COMMAND", "DESCRIPTION"}}
			for _, c := range list {
				rows = append(rows, []string{c.Path, c.Short})
			}
			return Result{Data: map[string]any{"commands": list}, Human: table(rows)}, nil
		}),
	}
}
