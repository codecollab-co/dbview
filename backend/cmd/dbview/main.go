// Command dbview is the DBView command line and MCP entry point.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/buildinfo"
	"github.com/codecollab-co/dbview/internal/cli"
	dbrt "github.com/codecollab-co/dbview/runtime"
	"github.com/codecollab-co/dbview/secret"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// After the first Ctrl-C the command is cancelled and cleans up; a second one ends the process at once.
	go func() { <-ctx.Done(); stop() }()

	env := cli.Env{
		In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		Open: openServices,
		Now:  time.Now, IDs: domain.UUIDv7{},
		OS: runtime.GOOS, Arch: runtime.GOARCH, GoVer: runtime.Version(),
	}
	env.Home, _ = app.Home() // without a home folder nothing is logged and `status` shows no data folder
	env.UserHome, _ = os.UserHomeDir()
	env.CodexHome = os.Getenv("CODEX_HOME")
	env.Agent = agentEnv(env.Home)
	env.Drivers = jdbc.Default
	code := cli.Execute(ctx, os.Args[1:], env)
	stop()
	os.Exit(code)
}

// openServices builds the real services in the user's data folder.
func openServices(ctx context.Context) (*cli.Services, func() error, error) {
	home, err := app.Home()
	if err != nil {
		return nil, nil, err
	}
	a, err := app.Open(ctx, home)
	if err != nil {
		return nil, nil, err
	}
	return &cli.Services{
		Connections: a.Connections, Schema: a.Schema, Query: a.Query, AI: a.AI, DataEdit: a.DataEdit, History: a.History, Transfer: a.Transfer, Tasks: a.Tasks, TestData: a.TestData, Dashboards: a.Dashboards, Proxy: a.Proxy,
		Saved:    query.NewSaved(a.Connections, a.Saved, domain.UUIDv7{}, time.Now),
		Settings: settings.New(a.Settings, time.Now),
	}, a.Close, nil
}

// agentEnv wires the runtime, mcp and approvals commands. The control token and the MCP token live in the
// system keychain, in the same service as the connection passwords.
func agentEnv(home string) *cli.AgentEnv {
	return &cli.AgentEnv{
		Home: home, Tokens: secret.NewKeychain("dbview"), Version: buildinfo.Get().Version,
		Open: func(ctx context.Context) (*cli.AgentServices, func() error, error) {
			a, err := app.Open(ctx, home)
			if err != nil {
				return nil, nil, err
			}
			return &cli.AgentServices{
				Core:      dbrt.Local{Conns: a.Connections, Meta: a.Schema, Queries: a.Query},
				Approvals: a.Approvals, Agent: a.Agent, Txn: a.Txn,
			}, a.Close, nil
		},
	}
}
