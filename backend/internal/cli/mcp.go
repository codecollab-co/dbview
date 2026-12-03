package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/mcp"
	"github.com/codecollab-co/dbview/runtime"
)

func mcpDeps(ae *AgentEnv, s *AgentServices) mcp.Deps {
	return mcp.Deps{Backend: s.Core, Policies: s.Agent, Approvals: s.Approvals, Version: ae.Version}
}

// mcpSettings reads the saved MCP state and its token, for the endpoint host.
func mcpSettings(ae *AgentEnv, s *AgentServices) func(context.Context) (mcp.Settings, error) {
	return func(ctx context.Context) (mcp.Settings, error) {
		m, err := s.Agent.MCP(ctx)
		if err != nil || !m.Enabled {
			return mcp.Settings{}, err
		}
		tok, err := ae.Tokens.Get(mcp.TokenRef(ae.Home))
		if err != nil && errs.CodeOf(err) != errs.NotFound {
			return mcp.Settings{}, errs.Wrap(errs.SecretUnavailable, "Could not read the MCP token.", err)
		}
		return mcp.Settings{Enabled: true, Port: m.Port, Token: tok}, nil
	}
}

func (a *app) mcpCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "The MCP server for AI agents"}
	cmd.AddCommand(a.mcpStatusCmd(), a.mcpEnableCmd(), a.mcpDisableCmd(), a.mcpRestartCmd(), a.mcpToolsCmd(), a.mcpConfigCmd(),
		a.mcpCallCmd(), a.mcpPolicyCmd(), a.mcpServeCmd())
	return cmd
}

type mcpStatusData struct {
	Enabled        bool     `json:"enabled"`
	URL            string   `json:"url,omitempty"`
	TokenSet       bool     `json:"tokenSet"`
	RuntimeRunning bool     `json:"runtimeRunning"`
	Serving        bool     `json:"serving"`
	Exposed        int      `json:"exposedConnections"`
	Tools          []string `json:"tools"`
}

func mcpURL(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) + mcp.Path }

func (a *app) mcpStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether the MCP endpoint is on and which connections agents may use",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			s, err := a.agentServices(ctx)
			if err != nil {
				return Result{}, err
			}
			m, err := s.Agent.MCP(ctx)
			if err != nil {
				return Result{}, err
			}
			d := mcpStatusData{Enabled: m.Enabled, Tools: mcp.ToolNames}
			if m.Enabled {
				d.URL = mcpURL(m.Port)
			}
			if _, err := ae.Tokens.Get(mcp.TokenRef(ae.Home)); err == nil {
				d.TokenSet = true
			}
			if c, err := ae.dialRuntime(ctx); err != nil {
				return Result{}, err
			} else if c != nil {
				d.RuntimeRunning = true
				if st, err := c.Status(ctx); err == nil {
					d.Serving = st.MCP.Serving
				}
				c.Close()
			}
			policies, err := s.Agent.Policies(ctx)
			if err != nil {
				return Result{}, err
			}
			for _, p := range policies {
				if p == guard.PolicyRead || p == guard.PolicyWriteWithApproval {
					d.Exposed++
				}
			}
			human := fmt.Sprintf("MCP endpoint: %s", onOff(m.Enabled))
			if m.Enabled {
				human += fmt.Sprintf(" (%s, serving: %t)", d.URL, d.Serving)
			}
			human += fmt.Sprintf("\ntoken: %s\nruntime: %s\nconnections agents may use: %d", setOrNot(d.TokenSet), onOff(d.RuntimeRunning), d.Exposed)
			if d.Exposed == 0 {
				human += "\nNone yet. Allow one with `dbview mcp policy <connection> read`."
			}
			return Result{Data: d, Human: human}, nil
		}),
	}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func setOrNot(b bool) string {
	if b {
		return "set"
	}
	return "not set"
}

type mcpChangeData struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url,omitempty"`
	// Token is shown only when it was just made; later it is read with `mcp config`.
	Token    string `json:"token,omitempty"`
	Reloaded bool   `json:"runtimeReloaded"`
}

// reloadRuntime tells a running runtime to follow the new settings. It is not an error when none runs.
func (ae *AgentEnv) reloadRuntime(ctx context.Context) (bool, error) {
	c, err := ae.dialRuntime(ctx)
	if err != nil || c == nil {
		return false, err
	}
	defer c.Close()
	return true, c.Call(ctx, "mcp.reload", nil, nil)
}

func (a *app) mcpEnableCmd() *cobra.Command {
	var resetToken bool
	cmd := &cobra.Command{
		Use:   "enable",
		Short: "Turn the MCP endpoint on (served by the runtime) and make its token",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			s, err := a.agentServices(ctx)
			if err != nil {
				return Result{}, err
			}
			m, err := s.Agent.MCP(ctx)
			if err != nil {
				return Result{}, err
			}
			if m.Port == 0 { // a stable port, so the URL in client configs keeps working
				if m.Port, err = freeLoopbackPort(); err != nil {
					return Result{}, err
				}
			}
			d := mcpChangeData{Enabled: true, URL: mcpURL(m.Port)}
			if _, err := ae.Tokens.Get(mcp.TokenRef(ae.Home)); resetToken || errs.CodeOf(err) == errs.NotFound {
				tok, err := runtime.NewToken()
				if err != nil {
					return Result{}, err
				}
				if err := ae.Tokens.Set(mcp.TokenRef(ae.Home), tok); err != nil {
					return Result{}, errs.Wrap(errs.SecretUnavailable, "Could not store the MCP token.", err)
				}
				d.Token = tok.Reveal()
			} else if err != nil {
				return Result{}, errs.Wrap(errs.SecretUnavailable, "Could not read the MCP token.", err)
			}
			m.Enabled = true
			if err := s.Agent.SetMCP(ctx, m); err != nil {
				return Result{}, err
			}
			if d.Reloaded, err = ae.reloadRuntime(ctx); err != nil {
				return Result{}, err
			}
			human := "The MCP endpoint is on: " + d.URL
			if d.Token != "" {
				human += "\ntoken (shown once; `dbview mcp config` prints it again inside a client config): " + d.Token
			}
			if !d.Reloaded {
				human += "\nIt is served by the runtime. Start it with `dbview runtime start`."
			}
			return Result{Data: d, Human: human}, nil
		}),
	}
	cmd.Flags().BoolVar(&resetToken, "reset-token", false, "make a new token even if one exists (old clients stop working)")
	return cmd
}

func freeLoopbackPort() (int, error) {
	ln, err := mcp.ListenLoopback(0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func (a *app) mcpDisableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Turn the MCP endpoint off",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			s, err := a.agentServices(ctx)
			if err != nil {
				return Result{}, err
			}
			m, err := s.Agent.MCP(ctx)
			if err != nil {
				return Result{}, err
			}
			m.Enabled = false
			if err := s.Agent.SetMCP(ctx, m); err != nil {
				return Result{}, err
			}
			d := mcpChangeData{}
			if d.Reloaded, err = ae.reloadRuntime(ctx); err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: "The MCP endpoint is off."}, nil
		}),
	}
}

type mcpRestartData struct {
	URL            string `json:"url,omitempty"`
	Enabled        bool   `json:"enabled"`
	Restarted      bool   `json:"restarted"`
	RuntimeStarted bool   `json:"runtimeStarted"`
	Note           string `json:"note,omitempty"`
}

func (a *app) mcpRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restart",
		Short: "Restart the MCP endpoint",
		Long: "Stop the MCP endpoint and start it again with the saved settings and token. The endpoint is served by the\n" +
			"runtime, so a runtime that is not running is started first. The endpoint must be on (`dbview mcp enable`).",
		Example: "  dbview mcp restart",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			s, err := a.agentServices(ctx)
			if err != nil {
				return Result{}, err
			}
			m, err := s.Agent.MCP(ctx)
			if err != nil {
				return Result{}, err
			}
			if !m.Enabled { // a status, not an error: the endpoint is in the state the caller can read
				d := mcpRestartData{Note: "The MCP endpoint is off, so there is nothing to restart. Run `dbview mcp enable` to turn it on."}
				return Result{Data: d, Human: d.Note}, nil
			}
			d := mcpRestartData{Enabled: true, URL: mcpURL(m.Port)}
			c, err := ae.dialRuntime(ctx)
			if err != nil {
				return Result{}, err
			}
			if c == nil { // a fresh runtime reads the settings and serves the endpoint
				if _, err := a.runtimeBackground(ctx, 30*time.Minute); err != nil {
					return Result{}, err
				}
				d.RuntimeStarted = true
				return Result{Data: d, Human: "The runtime was not running; it is started and serves the MCP endpoint at " + d.URL}, nil
			}
			defer c.Close()
			if err := c.Call(ctx, "mcp.restart", nil, nil); err != nil {
				return Result{}, err
			}
			d.Restarted = true
			return Result{Data: d, Human: "The MCP endpoint restarted: " + d.URL}, nil
		}),
	}
}

// mcpSession connects an in-process MCP client to the real server, so `tools` and `call` run the exact code agents reach.
func (a *app) mcpSession(ctx context.Context) (*sdk.ClientSession, error) {
	ae, err := a.agentEnv()
	if err != nil {
		return nil, err
	}
	s, err := a.agentServices(ctx)
	if err != nil {
		return nil, err
	}
	t1, t2 := sdk.NewInMemoryTransports()
	if _, err := mcp.NewServer(mcpDeps(ae, s)).Connect(ctx, t1, nil); err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not start the MCP server.", err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "dbview-cli", Version: ae.Version}, nil).Connect(ctx, t2, nil)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not connect to the MCP server.", err)
	}
	return cs, nil
}

func (a *app) mcpToolsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tools",
		Short: "List the tools agents can call",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			cs, err := a.mcpSession(ctx)
			if err != nil {
				return Result{}, err
			}
			defer func() { _ = cs.Close() }()
			list, err := cs.ListTools(ctx, nil)
			if err != nil {
				return Result{}, errs.Wrap(errs.Internal, "Could not list the tools.", err)
			}
			rows := [][]string{{"TOOL", "ACCESS", "DESCRIPTION"}}
			for _, t := range list.Tools {
				access := "read"
				if t.Annotations != nil && !t.Annotations.ReadOnlyHint {
					access = "write with approval"
				}
				rows = append(rows, []string{t.Name, access, oneLine(t.Description, 70)})
			}
			return Result{Data: map[string]any{"tools": list.Tools}, Human: table(rows)}, nil
		}),
	}
}

// mcpCallPlan is what `mcp call --dry-run` reports: the call as it would be sent, and nothing was sent.
type mcpCallPlan struct {
	DryRun      bool        `json:"dryRun"`
	Tool        string      `json:"tool"`
	Description string      `json:"description,omitempty"`
	Access      string      `json:"access"` // read, or write with approval
	Risk        mcpCallRisk `json:"risk"`
	// ConfirmationRequired is true when a person must approve the call before it changes anything.
	ConfirmationRequired bool           `json:"confirmationRequired"`
	Arguments            map[string]any `json:"arguments"`
	Missing              []string       `json:"missingArguments,omitempty"`
}

// mcpCallRisk is how risky the tool is for an agent: low for a read-only tool, high for one that can change data.
type mcpCallRisk struct {
	Level  string `json:"level"`
	Action string `json:"action"`
}

// planCall looks the tool up and checks the required arguments against its schema.
func planCall(tools []*sdk.Tool, name string, arguments map[string]any) (mcpCallPlan, error) {
	for _, t := range tools {
		if t.Name != name {
			continue
		}
		p := mcpCallPlan{DryRun: true, Tool: t.Name, Description: t.Description, Access: "read", Arguments: arguments}
		p.Risk = mcpCallRisk{Level: "low", Action: "read"}
		if t.Annotations != nil && !t.Annotations.ReadOnlyHint {
			p.Access = "write with approval"
			p.Risk, p.ConfirmationRequired = mcpCallRisk{Level: "high", Action: "write"}, true
		}
		var schema struct {
			Required []string `json:"required"`
		}
		if raw, err := json.Marshal(t.InputSchema); err == nil && json.Unmarshal(raw, &schema) == nil {
			for _, k := range schema.Required {
				if _, ok := arguments[k]; !ok {
					p.Missing = append(p.Missing, k)
				}
			}
		}
		return p, nil
	}
	return mcpCallPlan{}, errs.Newf(errs.InvalidArgument, "There is no tool %q.", name).WithHint("Run `dbview mcp tools` to see the tool names.")
}

func (p mcpCallPlan) human() string {
	raw, _ := json.Marshal(p.Arguments)
	s := fmt.Sprintf("dry run: would call %s (%s, risk %s) with %s\nnothing was sent.", p.Tool, p.Access, p.Risk.Level, raw)
	if p.ConfirmationRequired {
		s += "\na person has to approve it before it changes anything (`dbview approvals approve`)."
	}
	if len(p.Missing) > 0 {
		s += "\nmissing required arguments: " + strings.Join(p.Missing, ", ")
	}
	return s
}

func (a *app) mcpCallCmd() *cobra.Command {
	var argsJSON string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "call <tool>",
		Short: "Call one tool the way an agent would",
		Long: "Call one tool through the same server agents reach, with the same Guard and policies. With --dry-run the tool\n" +
			"is looked up and its required arguments are checked, and nothing is sent.",
		Example: "  dbview mcp call run_query --args-json '{\"connection\":\"pg\",\"sql\":\"select 1\"}'\n" +
			"  dbview mcp call run_query --args-json '{\"connection\":\"pg\"}' --dry-run",
		Args: cobra.ExactArgs(1),
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.run(func(ctx context.Context) (Result, error) {
			arguments := map[string]any{}
			if argsJSON != "" {
				if err := json.Unmarshal([]byte(argsJSON), &arguments); err != nil {
					return Result{}, errs.Wrap(errs.InvalidArgument, "--args-json must be a JSON object.", err).WithDetail("field: args-json")
				}
			}
			cs, err := a.mcpSession(ctx)
			if err != nil {
				return Result{}, err
			}
			defer func() { _ = cs.Close() }()
			if dryRun {
				list, err := cs.ListTools(ctx, nil)
				if err != nil {
					return Result{}, errs.Wrap(errs.Internal, "Could not list the tools.", err)
				}
				plan, err := planCall(list.Tools, args[0], arguments)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: plan, Human: plan.human()}, nil
			}
			res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: args[0], Arguments: arguments})
			if err != nil {
				return Result{}, errs.Wrap(errs.InvalidArgument, err.Error(), err).WithHint("Run `dbview mcp tools` to see the tool names.")
			}
			out := structured(res)
			if res.IsError {
				return Result{}, withData{err: toolFailure(out), data: out}
			}
			raw, _ := json.MarshalIndent(out, "", "  ")
			return Result{Data: out, Human: string(raw)}, nil
		})(cmd, args)
	}
	cmd.Flags().StringVar(&argsJSON, "args-json", "", "the tool arguments as one JSON object")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check the tool and its arguments and show the call; send nothing")
	return cmd
}

// structured returns the tool result as plain JSON values.
func structured(res *sdk.CallToolResult) any {
	var v any
	if raw, ok := res.StructuredContent.(json.RawMessage); ok && json.Unmarshal(raw, &v) == nil {
		return v
	}
	if b, err := json.Marshal(res.StructuredContent); err == nil && json.Unmarshal(b, &v) == nil && v != nil {
		return v
	}
	for _, c := range res.Content {
		if t, ok := c.(*sdk.TextContent); ok {
			return t.Text
		}
	}
	return nil
}

// toolFailure turns an error result back into the shared error type, so exit codes match the code.
func toolFailure(out any) error {
	m, _ := out.(map[string]any)
	body, _ := m["error"].(map[string]any)
	get := func(k string) string { s, _ := body[k].(string); return s }
	e := errs.New(errs.Code(get("code")), get("message")).WithHint(get("hint")).WithNextAction(get("nextAction")).WithRisk(get("risk")).WithDetail(get("detail"))
	if r, _ := body["retryable"].(bool); r {
		e = e.AsRetryable()
	}
	if e.Code == "" {
		return errs.New(errs.Internal, "The tool failed.")
	}
	return e
}

func (a *app) mcpConfigCmd() *cobra.Command {
	var client, transport, command string
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print a ready-to-paste client configuration",
		Long: "Print the configuration for Claude Code, Codex or any MCP client. The stdio form needs no token: the client\n" +
			"starts `dbview mcp serve --stdio` itself. The http form talks to the runtime and contains the token, so\n" +
			"treat the output as a secret.",
		Args: cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			ae, err := a.agentEnv()
			if err != nil {
				return Result{}, err
			}
			req := mcp.ConfigRequest{Client: client, Transport: transport, Command: command}
			if transport == "http" {
				s, err := a.agentServices(ctx)
				if err != nil {
					return Result{}, err
				}
				m, err := s.Agent.MCP(ctx)
				if err != nil {
					return Result{}, err
				}
				tok, tokErr := ae.Tokens.Get(mcp.TokenRef(ae.Home))
				if !m.Enabled || tokErr != nil {
					return Result{}, errs.New(errs.NotFound, "The MCP endpoint is not enabled.").WithHint("Run `dbview mcp enable` first.")
				}
				req.URL, req.Token = mcpURL(m.Port), tok.Reveal()
			}
			cfg, err := mcp.ClientConfig(req)
			if err != nil {
				return Result{}, err
			}
			human := "# " + cfg.File + "\n" + strings.TrimRight(cfg.Text, "\n")
			if cfg.AddCommand != "" {
				human += "\n\n# or:\n" + cfg.AddCommand
			}
			for _, n := range cfg.Notes {
				human += "\n# " + n
			}
			if cfg.Secret {
				_, _ = fmt.Fprintln(a.env.Err, "warning: this configuration contains the MCP token. Treat it as a secret.")
			}
			return Result{Data: cfg, Human: human}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&client, "client", mcp.ClientClaudeCode, "claude-code, codex or generic")
	f.StringVar(&transport, "transport", "stdio", "stdio (no token) or http (needs 'mcp enable')")
	f.StringVar(&command, "command", "dbview", "the dbview program as the client should start it")
	return cmd
}

func (a *app) mcpPolicyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "policy <connection> [none|read|write-with-approval]",
		Short: "Show or set what agents may do on a connection",
		Long: "none: the connection is invisible to agents (the default). read: agents run reads. write-with-approval: agents\n" +
			"may also ask to run writes, which run only after you approve them with `dbview approvals approve`; the\n" +
			"connection's own mode still applies, so a read-only connection never writes.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.agentServices(ctx)
				if err != nil {
					return Result{}, err
				}
				c, err := s.Core.ResolveConnection(ctx, args[0])
				if err != nil {
					return Result{}, err
				}
				if len(args) == 2 {
					if err := s.Agent.SetPolicy(ctx, c.ID, guard.AgentPolicy(args[1])); err != nil {
						return Result{}, err
					}
				}
				p, err := s.Agent.Policy(ctx, c.ID)
				if err != nil {
					return Result{}, err
				}
				d := map[string]any{"connection": c.Name, "id": c.ID, "mode": c.Mode, "agentPolicy": p}
				return Result{Data: d, Human: fmt.Sprintf("%s: agents %s (connection mode %s)", c.Name, p, c.Mode)}, nil
			})(cmd, args)
		},
	}
}

func (a *app) mcpServeCmd() *cobra.Command {
	var stdio bool
	var httpAddr, socket string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server in this process",
		Long: "Run the MCP server until the client hangs up or this process is stopped. --stdio (the default) is what an\n" +
			"agent client starts itself. --http and --socket serve streamable HTTP on a loopback address or an owner-only\n" +
			"socket, and need the token made by `dbview mcp enable`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ae, err := a.agentEnv()
			if err != nil {
				return err
			}
			if httpAddr != "" && socket != "" || stdio && (httpAddr != "" || socket != "") {
				return errs.New(errs.InvalidArgument, "Use one of --stdio, --http or --socket.")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			s, err := a.agentServices(ctx)
			if err != nil {
				return err
			}
			srv := mcp.NewServer(mcpDeps(ae, s))
			if httpAddr == "" && socket == "" {
				err := mcp.ServeIO(ctx, srv, a.env.In, a.env.Out)
				if errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			tok, err := ae.Tokens.Get(mcp.TokenRef(ae.Home))
			if err != nil {
				return errs.New(errs.NotFound, "There is no MCP token.").WithHint("Run `dbview mcp enable` first.")
			}
			var ln net.Listener
			if httpAddr != "" {
				ln, err = mcp.ListenAddr(httpAddr)
			} else {
				ln, err = mcp.ListenSocket(socket)
			}
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(a.env.Err, "MCP server listening on %s\n", ln.Addr())
			return mcp.Serve(ctx, ln, mcp.Handler(srv, tok))
		},
	}
	f := cmd.Flags()
	f.BoolVar(&stdio, "stdio", false, "serve one client on standard input and output (default)")
	f.StringVar(&httpAddr, "http", "", "serve streamable HTTP on this loopback address, for example 127.0.0.1:8765")
	f.StringVar(&socket, "socket", "", "serve streamable HTTP on this Unix socket path")
	return cmd
}
