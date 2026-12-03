package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
)

func (a *app) tasksCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tasks", Short: "List and control background tasks (imports, exports, SQL files)"}
	cmd.AddCommand(a.tasksListCmd(), a.tasksGetCmd(), a.tasksCancelCmd(), a.tasksResumeCmd(), a.tasksLogCmd())
	return cmd
}

func (a *app) tasksEngine(ctx context.Context) (*Services, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Tasks == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no tasks.")
	}
	return s, nil
}

func (a *app) tasksListCmd() *cobra.Command {
	var states []string
	var kind, connection string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tasks, newest first",
		Example: "  dbview tasks list\n" +
			"  dbview tasks list --state running --state paused\n" +
			"  dbview tasks list --kind import --connection pg --limit 20 --json",
		Args: cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.tasksEngine(ctx)
			if err != nil {
				return Result{}, err
			}
			f := task.Filter{Kind: kind, Limit: limit}
			for _, st := range states {
				f.States = append(f.States, task.State(st))
			}
			if connection != "" {
				c, err := s.Connections.Resolve(ctx, connection)
				if err != nil {
					return Result{}, err
				}
				f.ConnectionID = c.ID
			}
			list, err := s.Tasks.List(ctx, f)
			if err != nil {
				return Result{}, err
			}
			if list == nil {
				list = []task.Task{}
			}
			return Result{Data: list, Human: renderTasks(list)}, nil
		}),
	}
	fl := cmd.Flags()
	fl.StringArrayVar(&states, "state", nil, "only this state: queued, running, paused, succeeded, failed, cancelled (repeatable)")
	fl.StringVar(&kind, "kind", "", "only this kind: export, import or run-file")
	fl.StringVar(&connection, "connection", "", "only tasks of this connection")
	fl.IntVar(&limit, "limit", 0, "most tasks to show (default 100)")
	return cmd
}

func renderTasks(list []task.Task) string {
	if len(list) == 0 {
		return "No tasks."
	}
	rows := [][]string{{"ID", "KIND", "STATE", "PROGRESS", "TITLE"}}
	for _, t := range list {
		rows = append(rows, []string{string(t.ID), t.Kind, string(t.State), progressText(t.Progress), oneLine(t.Title, 60)})
	}
	return table(rows)
}

func (a *app) tasksGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "get <id>",
		Short:   "Show one task: state, progress, result and error",
		Example: "  dbview tasks get 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f\n  dbview tasks get 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f --json",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.tasksEngine(ctx)
			if err != nil {
				return Result{}, err
			}
			id, err := task.ParseID(args[0])
			if err != nil {
				return Result{}, err
			}
			t, err := s.Tasks.Get(ctx, id)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: t, Human: renderTask(t)}, nil
		}),
	}
}

func renderTask(t task.Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s %s, %s", t.Title, t.Kind, t.State, progressText(t.Progress))
	if t.Error != nil {
		fmt.Fprintf(&b, "\nerror [%s]: %s", t.Error.Code, t.Error.Message)
		if t.Error.Hint != "" {
			b.WriteString("\nhint: " + t.Error.Hint)
		}
	}
	for _, x := range t.Artifacts {
		fmt.Fprintf(&b, "\n%s: %s", x.Kind, x.Path)
	}
	switch t.Kind {
	case "import":
		if _, ok := decodeResult[map[string]any](t); ok {
			b.WriteString("\n" + renderImport(t))
		}
	case "export":
		if len(t.Result) > 0 {
			b.WriteString("\n" + renderExport(t))
		}
	case "run-file":
		if len(t.Result) > 0 {
			b.WriteString("\n" + renderRunFile(t))
		}
	}
	if t.Resumable {
		b.WriteString("\nResume with: dbview tasks resume " + string(t.ID))
	}
	return b.String()
}

func (a *app) tasksCancelCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "cancel <id>",
		Short:   "Stop a queued or running task (also one that another process runs)",
		Example: "  dbview tasks cancel 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f",
		Long: "Stop a task. A task that this process runs stops at once; one that the desktop app or another dbview process\n" +
			"runs is asked to stop and does so within a couple of seconds. A cancelled task keeps its checkpoint and can be resumed.\n" +
			"A paused task becomes cancelled. A task that already ended is left as it is.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.tasksEngine(ctx)
			if err != nil {
				return Result{}, err
			}
			id, err := task.ParseID(args[0])
			if err != nil {
				return Result{}, err
			}
			if err := s.Tasks.Cancel(ctx, id); err != nil {
				return Result{}, err
			}
			t, err := s.Tasks.Get(ctx, id)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: t, Human: fmt.Sprintf("Task %s is %s.", t.ID, t.State)}, nil
		}),
	}
}

func (a *app) tasksResumeCmd() *cobra.Command {
	var progress bool
	cmd := &cobra.Command{
		Use:     "resume <id>",
		Short:   "Continue a failed, cancelled or paused task from its checkpoint",
		Example: "  dbview tasks resume 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f --progress",
		Long: "Run a stopped task again in this process and wait for it. An import continues after the last row it recorded\n" +
			"(the batch that was in flight is applied in a way that cannot duplicate rows, and the file must be unchanged);\n" +
			"a SQL file continues at the next statement; an export starts again from the beginning. Writes were approved when\n" +
			"the task was first started.",
		Args: cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.tasksEngine(ctx)
			if err != nil {
				return Result{}, err
			}
			id, err := task.ParseID(args[0])
			if err != nil {
				return Result{}, err
			}
			t, err := s.Tasks.Resume(ctx, id)
			if err != nil {
				return Result{}, err
			}
			return a.followTask(ctx, s, t, progress, renderTask)
		}),
	}
	cmd.Flags().BoolVar(&progress, "progress", false, "print progress on stderr every second")
	return cmd
}

func (a *app) tasksLogCmd() *cobra.Command {
	var after int64
	var limit int
	cmd := &cobra.Command{
		Use:     "log <id>",
		Short:   "Show the log lines of a task",
		Example: "  dbview tasks log 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f\n  dbview tasks log 018f2c1e-4b0a-7c3d-9e21-0a5b6c7d8e9f --after 40 --json",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.tasksEngine(ctx)
			if err != nil {
				return Result{}, err
			}
			id, err := task.ParseID(args[0])
			if err != nil {
				return Result{}, err
			}
			lines, err := s.Tasks.Log(ctx, id, after, limit)
			if err != nil {
				return Result{}, err
			}
			if lines == nil {
				lines = []task.LogLine{}
			}
			var b strings.Builder
			for i, l := range lines {
				if i > 0 {
					b.WriteString("\n")
				}
				fmt.Fprintf(&b, "%s %-5s %s", l.At.Format("15:04:05"), l.Level, l.Line)
			}
			return Result{Data: lines, Human: b.String()}, nil
		}),
	}
	cmd.Flags().Int64Var(&after, "after", 0, "only lines after this sequence number")
	cmd.Flags().IntVar(&limit, "limit", 0, "most lines to show (default 200)")
	return cmd
}
