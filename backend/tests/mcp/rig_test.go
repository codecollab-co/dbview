// Package mcp_test runs the MCP server with the official SDK client against
// real SQLite files (and PostgreSQL when DBVIEW_TEST_PG is set).
package mcp_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/mcp"
	"github.com/codecollab-co/dbview/runtime"
	"github.com/codecollab-co/dbview/secret"
)

type rig struct {
	app   *app.App
	local runtime.Local
	home  string
	deps  mcp.Deps
	conns map[string]domain.Connection
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx := context.Background()
	home, err := os.MkdirTemp("", "dbvm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	a, err := app.OpenWith(ctx, app.Options{Home: home, Secrets: secret.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	local := runtime.Local{Conns: a.Connections, Meta: a.Schema, Queries: a.Query}
	r := &rig{app: a, local: local, home: home, conns: map[string]domain.Connection{},
		deps: mcp.Deps{Backend: local, Policies: a.Agent, Approvals: a.Approvals, Version: "test"}}

	// Three SQLite connections that differ only in access mode.
	for name, mode := range map[string]domain.AccessMode{"ro": domain.ModeReadOnly, "ask": domain.ModeAsk, "full": domain.ModeFull} {
		path := filepath.Join(home, name+".db")
		seed(t, path)
		c, err := a.Connections.Save(ctx, conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "sqlite", Database: path, Mode: mode}})
		if err != nil {
			t.Fatal(err)
		}
		r.conns[name] = c
	}
	return r
}

func seed(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL, price REAL DEFAULT 0, note TEXT)`,
		`INSERT INTO items VALUES (1, 'apple', 1.5, 'fresh'), (2, 'pear', NULL, NULL), (3, 'plum', 2, 'x')`,
		`CREATE TABLE pairs (a INTEGER NOT NULL, b TEXT NOT NULL, PRIMARY KEY (a, b))`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) policy(t *testing.T, name string, p guard.AgentPolicy) {
	t.Helper()
	if err := r.app.Agent.SetPolicy(context.Background(), r.conns[name].ID, p); err != nil {
		t.Fatal(err)
	}
}

// session connects the official SDK client to a fresh server over memory transports.
func (r *rig) session(t *testing.T) *sdk.ClientSession { return r.sessionWith(t, r.deps) }

func (r *rig) sessionWith(t *testing.T, d mcp.Deps) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	t1, t2 := sdk.NewInMemoryTransports()
	ss, err := mcp.NewServer(d).Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Close() })
	return cs
}

// reply is a tool answer: the JSON body and whether the tool reported an error.
type reply struct {
	IsError bool
	Body    map[string]any
	Text    string
}

func (r reply) errCode() string {
	e, _ := r.Body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func call(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any) reply {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", tool, err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	var body map[string]any
	if err := json.Unmarshal([]byte(text), &body); err != nil {
		t.Fatalf("%s: answer is not JSON: %v\n%s", tool, err, text)
	}
	return reply{IsError: res.IsError, Body: body, Text: text}
}

func ok(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any) reply {
	t.Helper()
	r := call(t, cs, tool, args)
	if r.IsError {
		t.Fatalf("%s failed: %s", tool, r.Text)
	}
	return r
}
