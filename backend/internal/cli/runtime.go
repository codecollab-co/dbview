package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/mcp"
	"github.com/codecollab-co/dbview/runtime"
	"github.com/codecollab-co/dbview/store"
)

// AgentEnv is what the runtime, mcp and approvals commands need beyond Services.
// The composition root (cmd/dbview) fills it; tests fill it with temporary stores.
type AgentEnv struct {
	Home    string         // the data folder, where the control socket lives
	Tokens  runtime.Tokens // the secret store that holds the control and MCP tokens
	Version string
	// Executable is the dbview binary a background runtime starts from; empty means this one.
	Executable string
	// Open builds the services for the commands that need them, and a function that releases them.
	Open func(ctx context.Context) (*AgentServices, func() error, error)
}

// AgentServices are the core and the agent-access stores in one process.
type AgentServices struct {
	Core      runtime.Core
	Approvals *approval.Service
	Agent     *store.Agent
	Txn       *txn.Manager // manual transactions kept open between CLI calls; nil in tests that do not need them
}

func (a *app) agentEnv() (*AgentEnv, error) {
	if a.env.Agent == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no runtime support.")
	}
	return a.env.Agent, nil
}

func (a *app) agentServices(ctx context.Context) (*AgentServices, error) {
	ae, err := a.agentEnv()
	if err != nil {
		return nil, err
	}
	s, release, err := ae.Open(ctx)
	if err != nil {
		return nil, err
	}
	prev := a.release
	a.release = func() error { return errors.Join(release(), callIf(prev)) }
	return s, nil
}

func callIf(f func() error) error {
	if f == nil {
		return nil
	}
	return f()
}

func (ae *AgentEnv) dialOptions() runtime.DialOptions {
	return runtime.DialOptions{Socket: runtime.SocketPath(ae.Home), Tokens: ae.Tokens}
}

// dialRuntime returns a client, or nil when no runtime is running.
func (ae *AgentEnv) dialRuntime(ctx context.Context) (*runtime.Client, error) {
	c, err := runtime.Dial(ctx, ae.dialOptions())
	if errors.Is(err, runtime.ErrNotRunning) {
		return nil, nil
	}
	return c, err
}

type runtimeData struct {
	Running bool            `json:"running"`
	Started bool            `json:"started,omitempty"`
	Stopped bool            `json:"stopped,omitempty"`
	Socket  string          `json:"socket"`
	Status  *runtime.Status `json:"status,omitempty"`
	// RolledBack lists the open manual transactions that `runtime stop` ended (or would end).
	RolledBack []txn.Info `json:"rolledBack,omitempty"`
}

func (d runtimeData) human() string {
	if !d.Running {
		return "The runtime is not running."
	}
	st := d.Status
	s := fmt.Sprintf("The runtime is running (pid %d, version %s, since %s).\nsocket: %s", st.PID, st.Version, st.StartedAt.Format(time.RFC3339), st.Socket)
	if st.MCP.Serving {
		s += "\nmcp: http://" + st.MCP.Address + mcp.Path
	}
	return s
}

func (a *app) runtimeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "runtime", Short: "The background runtime that keeps tunnels and sessions open"}
	cmd.AddCommand(a.runtimeStartCmd(), a.runtimeStopCmd(), a.runtimeStatusCmd())
	return cmd
}

func (a *app) runtimeStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether the runtime is running",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			d := runtimeData{Socket: runtime.SocketPath(ae.Home)}
			c, err := ae.dialRuntime(ctx)
			if err != nil {
				return Result{}, err
			}
			if c != nil {
				defer c.Close()
				st, err := c.Status(ctx)
				if err != nil {
					return Result{}, err
				}
				d.Running, d.Status = true, &st
			}
			return Result{Data: d, Human: d.human()}, nil
		}),
	}
}

func (a *app) runtimeStopCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the runtime",
		Long: "Stop the background runtime. Manual transactions it holds open (`sql query --manual`) are rolled back: when there\n" +
			"are any, the command lists them and needs --yes.",
		Example: "  dbview runtime stop\n  dbview runtime stop --yes",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			d := runtimeData{Socket: runtime.SocketPath(ae.Home)}
			open, err := ae.openTransactions(ctx)
			if err != nil {
				return Result{}, err
			}
			if len(open) > 0 {
				d.RolledBack = open
				if !yes {
					return Result{}, withData{err: errs.Newf(errs.NeedsApproval, "Stopping the runtime rolls back %d open manual transaction(s): %s.", len(open), describeOpen(open)).
						WithNextAction("confirm").WithRisk("write").WithHint("Commit them first (`dbview txn commit <connection>`), or run `dbview runtime stop --yes` to roll them back."), data: d}
				}
			}
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			switch err := runtime.Stop(ctx, ae.dialOptions()); {
			case err == nil:
				d.Stopped = true
				human := "The runtime stopped."
				if len(open) > 0 {
					human += " Rolled back: " + describeOpen(open) + "."
				}
				return Result{Data: d, Human: human}, nil
			case errors.Is(err, runtime.ErrNotRunning):
				return Result{Data: d, Human: d.human()}, nil
			default:
				return Result{}, err
			}
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that open manual transactions are rolled back")
	return cmd
}

// openTransactions lists the manual transactions that are open in the runtime; none when it is not running.
func (ae *AgentEnv) openTransactions(ctx context.Context) ([]txn.Info, error) {
	c, err := ae.dialRuntime(ctx)
	if err != nil || c == nil {
		return nil, err
	}
	defer c.Close()
	all, err := c.TxnList(ctx)
	if err != nil {
		return nil, nil //nolint:nilerr // a runtime without transaction support has none to lose
	}
	open := all[:0]
	for _, i := range all {
		if i.Status.Open {
			open = append(open, i)
		}
	}
	return open, nil
}

func describeOpen(list []txn.Info) string {
	parts := make([]string, len(list))
	for i, t := range list {
		parts[i] = fmt.Sprintf("%s (%d statement(s))", t.Connection, t.Status.Statements)
	}
	return strings.Join(parts, ", ")
}

func (a *app) runtimeStartCmd() *cobra.Command {
	var foreground bool
	var idle time.Duration
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the runtime in the background",
		Long: "Start the background runtime. While it runs, other dbview commands use it automatically, so tunnels and\n" +
			"sessions stay open between commands. It stops after --idle-timeout without calls (and never while the MCP\n" +
			"endpoint is on). Use --foreground to run it in this terminal.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if foreground {
				return a.runtimeForeground(cmd.Context(), idle)
			}
			return a.run(func(ctx context.Context) (Result, error) { return a.runtimeBackground(ctx, idle) })(cmd, nil)
		},
	}
	cmd.Flags().BoolVar(&foreground, "foreground", false, "run in this terminal instead of the background")
	cmd.Flags().DurationVar(&idle, "idle-timeout", 30*time.Minute, "stop after this long without calls; 0 never stops")
	return cmd
}

// runtimeForeground serves the control socket (and the MCP endpoint, when enabled) in this process.
func (a *app) runtimeForeground(ctx context.Context, idle time.Duration) error {
	ae, err := a.agentEnv()
	if err != nil {
		return err
	}
	svc, err := a.agentServices(ctx)
	if err != nil {
		return err
	}
	host := mcp.NewHost(mcp.NewServer(mcpDeps(ae, svc)), mcpSettings(ae, svc))
	defer host.Close()
	srv := runtime.NewServer(runtime.Options{
		Socket: runtime.SocketPath(ae.Home), Core: svc.Core, Tokens: ae.Tokens, Version: ae.Version, IdleTimeout: idle,
		Busy: func() bool { on, _ := host.Serving(); return on },
		MCP: func() runtime.MCPInfo {
			on, addr := host.Serving()
			return runtime.MCPInfo{Serving: on, Address: addr}
		},
	})
	if svc.Txn != nil {
		runtime.RegisterTxn(srv, svc.Txn)
	}
	srv.Handle("mcp.reload", func(ctx context.Context, _ json.RawMessage) (any, error) { return struct{}{}, host.Reload(ctx) })
	srv.Handle("mcp.restart", func(ctx context.Context, _ json.RawMessage) (any, error) { return struct{}{}, host.Restart(ctx) })
	if err := host.Reload(ctx); err != nil {
		_, _ = fmt.Fprintf(a.env.Err, "warning: the MCP endpoint did not start: %s\n", errs.From(err).Message)
	}
	_, _ = fmt.Fprintf(a.env.Err, "runtime listening on %s\n", runtime.SocketPath(ae.Home))
	return srv.Run(ctx)
}

// runtimeBackground starts a detached copy of this binary and waits until it answers.
func (a *app) runtimeBackground(ctx context.Context, idle time.Duration) (Result, error) {
	ae, err := a.agentEnv()
	if err != nil {
		return Result{}, err
	}
	d := runtimeData{Socket: runtime.SocketPath(ae.Home)}
	if err := runtime.CheckSocketPath(d.Socket); err != nil { // before anything is spawned
		return Result{}, err
	}
	if c, err := ae.dialRuntime(ctx); err != nil {
		return Result{}, err
	} else if c != nil {
		defer c.Close()
		st, err := c.Status(ctx)
		if err != nil {
			return Result{}, err
		}
		d.Running, d.Status = true, &st
		return Result{Data: d, Human: d.human()}, nil
	}

	exe := ae.Executable
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return Result{}, errs.Wrap(errs.Internal, "Could not find the dbview program to start.", err)
		}
	}
	if err := os.MkdirAll(runtime.Dir(ae.Home), 0o700); err != nil {
		return Result{}, errs.Wrap(errs.Internal, "Could not create the runtime folder.", err)
	}
	logFile, err := os.OpenFile(runtime.LogPath(ae.Home), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return Result{}, errs.Wrap(errs.Internal, "Could not open the runtime log.", err)
	}
	defer func() { _ = logFile.Close() }()
	child := exec.Command(exe, "runtime", "start", "--foreground", "--idle-timeout", idle.String()) //nolint:gosec // our own binary and fixed arguments
	child.Stdout, child.Stderr = logFile, logFile
	detach(child)
	if err := child.Start(); err != nil {
		return Result{}, errs.Wrap(errs.Internal, "Could not start the runtime.", err)
	}
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()

	deadline := time.After(15 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return Result{}, errs.From(ctx.Err())
		case <-exited:
			return Result{}, errs.New(errs.Internal, "The runtime stopped right after it started.").
				WithDetail(tail(runtime.LogPath(ae.Home))).WithHint("The runtime log is " + runtime.LogPath(ae.Home) + ".")
		case <-deadline:
			return Result{}, errs.New(errs.Timeout, "The runtime did not answer within 15 seconds.").
				WithHint("The runtime log is " + runtime.LogPath(ae.Home) + ".")
		case <-time.After(100 * time.Millisecond):
		}
		c, err := ae.dialRuntime(ctx)
		if err != nil {
			return Result{}, err
		}
		if c == nil {
			continue
		}
		defer c.Close()
		st, err := c.Status(ctx)
		if err != nil {
			return Result{}, err
		}
		_ = child.Process.Release()
		d.Running, d.Started, d.Status = true, true, &st
		return Result{Data: d, Human: "The runtime started.\n" + d.human()}, nil
	}
}

// tail returns the last lines of a log file for an error message.
func tail(path string) string {
	b, err := os.ReadFile(path) //nolint:gosec // our own log path
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.Join(lines[max(0, len(lines)-5):], "\n")
}

func init() {
	registerGroup((*app).runtimeCmd)
	registerGroup((*app).mcpCmd)
	registerGroup((*app).approvalsCmd)
}
