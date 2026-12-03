// Package cli is the command-line adapter over the core.
//
// It validates arguments, calls core services, and prints either readable text
// or one JSON envelope (--json). It holds no business logic.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/runtime"
)

// Services are the core services the commands call.
type Services struct {
	Connections *conn.Service
	Schema      *schema.Service
	Query       *query.Service
	Saved       *query.Saved
	Settings    *settings.Service
	AI          *ai.Service
	DataEdit    *dataedit.Service
	// Dashboards serves `charts`: saved charts and dashboards, run as reads through the Guard.
	Dashboards *dashboard.Service
	// Transfer starts imports, exports and SQL file runs; Tasks is the engine that runs them and keeps their state.
	Transfer *transfer.Service
	Tasks    *task.Engine
	// TestData serves `data generate`.
	TestData *testdata.Service
	// Proxy serves `proxy test`, the proxy.password setting and the proxy of `drivers download`.
	Proxy *netproxy.Service
	// History is where schema changes made through `ddl apply` are recorded, next to the statements `sql` runs.
	History query.History
	// Core is the part of the core that works the same in this process or in the runtime. Open
	// leaves it nil; svc fills it, and swaps in a runtime client when one is running.
	Core runtime.Core
}

// ddlService is the schema-change service with the history attached, so `ddl apply` leaves one entry per statement.
func ddlService(s *Services) *ddl.Service { return ddl.New(s.Connections).WithHistory(s.History) }

// Env is everything the CLI needs from the outside world. Tests replace it.
type Env struct {
	In       io.Reader
	Out, Err io.Writer
	// Open builds the services and returns a function that releases them. It is
	// called once, and only by commands that need the core.
	Open     func(ctx context.Context) (*Services, func() error, error)
	Now      func() time.Time
	IDs      domain.IDGenerator
	OS, Arch string
	GoVer    string
	// Home is the DBView data folder: it holds the CLI log and, for `status`, the app database.
	// Empty means "no data folder": nothing is logged.
	Home string
	// UserHome and CodexHome say where `skill install` puts the agent skill for each client.
	// CodexHome defaults to UserHome/.codex when empty. Empty UserHome makes `skill` ask for --dir.
	UserHome, CodexHome string
	// Agent serves the runtime, mcp and approvals commands (see runtime.go). Nil means this build has none.
	Agent *AgentEnv
	// Drivers manages the JDBC driver jars (`drivers` commands). Nil means this build has no JDBC bridge.
	Drivers *jdbc.Bridge
}

// Result is what a command hands back: data for --json and text for people.
type Result struct {
	Data  any
	Human string
	Page  *Page // set when a listing was cut into pages; it goes to meta.page
}

type app struct {
	env      Env
	asJSON   bool
	indent   bool // --pretty, or a terminal without --compact (see indentJSON)
	headless bool // --headless: never talk to a runtime
	started  time.Time
	reqID    string
	services *Services
	release  func() error
}

// svc opens the services on first use.
func (a *app) svc(ctx context.Context) (*Services, error) {
	if a.services != nil {
		return a.services, nil
	}
	if a.env.Open == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no services.")
	}
	s, release, err := a.env.Open(ctx)
	if err != nil {
		return nil, err
	}
	cp := *s // never change the caller's value: tests share one Services between runs
	cp.Core = runtime.Local{Conns: s.Connections, Meta: s.Schema, Queries: s.Query}
	if !a.headless && a.env.Agent != nil {
		client, err := a.env.Agent.dialRuntime(ctx)
		if err != nil {
			_ = release()
			return nil, err
		}
		if client != nil { // attached: calls go to the running runtime, which keeps tunnels and sessions
			cp.Core = client
			inner := release
			release = func() error { client.Close(); return inner() }
		}
	}
	a.services, a.release = &cp, release
	return &cp, nil
}

// withData lets a failed command still return data (a test report, for example).
type withData struct {
	err  error
	data any
}

func (e withData) Error() string { return e.err.Error() }
func (e withData) Unwrap() error { return e.err }

// groups are command groups that live in other files of this package (runtime, mcp, ai). Each
// file adds its group from init(), so the root command never needs to know about them.
var groups []func(*app) *cobra.Command

// registerGroup adds a command group to the root command. Call it from init().
func registerGroup(build func(*app) *cobra.Command) { groups = append(groups, build) }

// Execute runs the CLI with args and returns the process exit code.
func Execute(ctx context.Context, args []string, env Env) int {
	a := &app{env: env, asJSON: wantsJSON(args), indent: indentJSON(args, env.Out), headless: wantsFlag(args, "--headless"), started: env.Now(), reqID: env.IDs.New()}

	root := &cobra.Command{
		Use:           "dbview",
		Short:         "DBView command line",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(env.Err) // cobra help and usage go to stderr; results go to stdout
	root.SetErr(env.Err)
	if len(args) > 0 && (args[0] == "-v" || args[0] == "--version") {
		args = append([]string{"version"}, args[1:]...) // the reference CLI also prints its version with -v
	}
	root.SetArgs(args)
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().Bool("json", false, "print one JSON document on stdout")
	root.PersistentFlags().Bool("compact", false, "with --json: print the document on one line (the default when stdout is not a terminal)")
	root.PersistentFlags().Bool("pretty", false, "with --json: indent the document (the default on a terminal)")
	root.MarkFlagsMutuallyExclusive("compact", "pretty")
	root.PersistentFlags().Bool("headless", false, "never use a running runtime: run the core inside this process")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return errs.Wrap(errs.InvalidArgument, err.Error(), err).WithHint("Run with --help to see the valid commands and flags.")
	})

	root.AddCommand(a.versionCmd(), a.statusCmd(), a.completionsCmd(root), a.typesCmd(),
		a.connectionsCmd(), a.metaCmd(), a.sqlCmd(), a.historyCmd(), a.queriesCmd(), a.settingsCmd(),
		a.logsCmd(), a.skillCmd())
	for _, build := range groups {
		root.AddCommand(build(a))
	}
	root.AddCommand(a.commandsCmd(root)) // last: it lists everything above
	applyExamples(root)
	root.SetArgs(withConnectionAlias(root, args))

	cmd, err := root.ExecuteContextC(ctx)
	if a.release != nil {
		if relErr := a.release(); relErr != nil && err == nil {
			err = relErr
		}
	}
	if _, typed := errs.As(err); err != nil && !typed && cmd != nil && strings.HasPrefix(err.Error(), "accepts ") {
		err = fmt.Errorf("%w; usage: %s", err, cmd.UseLine()) // cobra's count message alone does not say what is missing
	}
	code := 0
	if err != nil {
		code = a.fail(err)
	}
	a.logRun(cmd, code, err)
	return code
}

// run adapts a command body to cobra: it prints the result and returns errors
// unchanged so Execute can map them once.
func (a *app) run(fn func(ctx context.Context) (Result, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		res, err := fn(cmd.Context())
		if err != nil {
			return err
		}
		return a.succeed(res)
	}
}

// runCmd is run for commands that need the cobra command (to ask which flags were given) and the arguments.
func (a *app) runCmd(fn func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		res, err := fn(cmd.Context(), cmd, args)
		if err != nil {
			return err
		}
		return a.succeed(res)
	}
}

// runArgs is run for commands that read positional arguments.
func (a *app) runArgs(fn func(ctx context.Context, args []string) (Result, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		res, err := fn(cmd.Context(), args)
		if err != nil {
			return err
		}
		return a.succeed(res)
	}
}

// needsYes is the refusal for a destructive action run without --yes. It is NEEDS_APPROVAL
// (exit 4), the same code a write to a database gets without approval.
func needsYes(what, verb string) error {
	return errs.New(errs.NeedsApproval, what+" needs --yes.").
		WithNextAction("confirm").WithRisk("write").WithHint("Run it again with --yes to " + verb + ".")
}

func (a *app) meta() Meta {
	return Meta{RequestID: a.reqID, DurationMs: a.env.Now().Sub(a.started).Milliseconds()}
}

func (a *app) succeed(res Result) error {
	if a.asJSON {
		m := a.meta()
		m.Page = res.Page
		return writeJSON(a.env.Out, Envelope{OK: true, Data: res.Data, Meta: m}, a.indent)
	}
	if res.Human != "" {
		_, err := fmt.Fprintln(a.env.Out, res.Human)
		return err
	}
	return nil
}

func (a *app) fail(err error) int {
	e := toCoreError(err)
	if a.asJSON {
		env := Envelope{OK: false, Error: errorBody(e), Meta: a.meta()}
		var wd withData
		if errors.As(err, &wd) {
			env.Data = wd.data
		}
		_ = writeJSON(a.env.Out, env, a.indent)
	} else {
		_, _ = fmt.Fprintf(a.env.Err, "error [%s]: %s\n", e.Code, e.Message)
		if e.Hint != "" {
			_, _ = fmt.Fprintf(a.env.Err, "hint: %s\n", e.Hint)
		}
	}
	return e.Code.ExitCode()
}

// toCoreError turns anything a command or cobra returns into the shared error
// type. Cobra's own parse errors (unknown command, wrong arguments) are caller
// mistakes, so they become INVALID_ARGUMENT.
func toCoreError(err error) *errs.Error {
	if e, ok := errs.As(err); ok {
		return e
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "unknown command") || strings.HasPrefix(msg, "unknown flag") ||
		strings.Contains(msg, "accepts ") || strings.Contains(msg, "required flag") || strings.HasPrefix(msg, "if any flags in the group") {
		return errs.Wrap(errs.InvalidArgument, msg, err).WithHint("Run with --help to see the valid commands and flags.")
	}
	return errs.From(err)
}

// wantsJSON looks for --json before cobra parses, so even a bad command line
// is reported in the format the caller asked for.
func wantsJSON(args []string) bool { return wantsFlag(args, "--json") }

func wantsFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == flag || a == flag+"=true" {
			return true
		}
	}
	return false
}
