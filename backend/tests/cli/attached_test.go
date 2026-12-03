package cli_test

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/runtime"
	"github.com/codecollab-co/dbview/secret"
)

// attachedRig is one data folder with a real app behind it, and a way to run CLI commands against it
// with or without a runtime listening on the control socket.
type attachedRig struct {
	home   string
	app    *app.App
	tokens *secret.Memory
	svc    *cli.Services
	calls  atomic.Int32 // calls the runtime served
}

// countingCore counts the calls that reach the runtime, so a test can tell attached from headless.
type countingCore struct {
	runtime.Local
	n *atomic.Int32
}

func (c countingCore) Types(ctx context.Context) ([]driver.DatabaseType, error) {
	c.n.Add(1)
	return c.Local.Types(ctx)
}
func (c countingCore) ListConnections(ctx context.Context) ([]domain.Connection, error) {
	c.n.Add(1)
	return c.Local.ListConnections(ctx)
}
func (c countingCore) ResolveConnection(ctx context.Context, ref string) (domain.Connection, error) {
	c.n.Add(1)
	return c.Local.ResolveConnection(ctx, ref)
}
func (c countingCore) SaveConnection(ctx context.Context, in conn.SaveInput) (domain.Connection, error) {
	c.n.Add(1)
	return c.Local.SaveConnection(ctx, in)
}
func (c countingCore) Run(ctx context.Context, req query.RunRequest) (query.RunResult, error) {
	c.n.Add(1)
	return c.Local.Run(ctx, req)
}
func (c countingCore) Databases(ctx context.Context, ref string) ([]domain.Catalog, error) {
	c.n.Add(1)
	return c.Local.Databases(ctx, ref)
}
func (c countingCore) Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error) {
	c.n.Add(1)
	return c.Local.Schemas(ctx, ref, database)
}
func (c countingCore) Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	c.n.Add(1)
	return c.Local.Objects(ctx, ref, database, schema, kind)
}
func (c countingCore) Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error) {
	c.n.Add(1)
	return c.Local.Table(ctx, ref, database, schema, name)
}

func newAttachedRig(t *testing.T) *attachedRig {
	t.Helper()
	home, err := os.MkdirTemp("", "dbv") // short: socket paths are limited to about 100 characters
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	tokens := secret.NewMemory()
	a, err := app.OpenWith(context.Background(), app.Options{Home: home, Secrets: tokens})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Millisecond)
	r := &attachedRig{home: home, app: a, tokens: tokens, svc: &cli.Services{
		Connections: a.Connections, Schema: a.Schema, Query: a.Query,
		Saved: query.NewSaved(a.Connections, a.Saved, &testkit.SeqIDs{}, clock), Settings: settings.New(a.Settings, clock),
		History: a.History,
	}}
	file := home + "/data.db"
	makeSQLiteFile(t, file)
	return r
}

func (r *attachedRig) startRuntime(t *testing.T) {
	t.Helper()
	core := countingCore{Local: runtime.Local{Conns: r.app.Connections, Meta: r.app.Schema, Queries: r.app.Query}, n: &r.calls}
	srv := runtime.NewServer(runtime.Options{Socket: runtime.SocketPath(r.home), Core: core, Tokens: r.tokens, Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the runtime stopped with %v", err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := runtime.Dial(ctx, runtime.DialOptions{Socket: runtime.SocketPath(r.home), Tokens: r.tokens}); err == nil {
			c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the runtime did not start")
		}
	}
}

var timing = regexp.MustCompile(`"durationMs":\s*\d+|\b\d+ ms\b`)

// run executes one command and returns stdout (timings removed) and the exit code.
func (r *attachedRig) run(t *testing.T, stdin string, args ...string) (string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	n := 0
	code := cli.Execute(context.Background(), args, cli.Env{
		In: strings.NewReader(stdin), Out: &out, Err: &errb, IDs: fixedIDs{}, OS: "x", Arch: "y", GoVer: "z", Home: r.home,
		Now: func() time.Time { n++; return time.Date(2026, 12, 2, 10, 0, n, 0, time.UTC) },
		Open: func(context.Context) (*cli.Services, func() error, error) {
			return r.svc, func() error { return nil }, nil
		},
		Agent: &cli.AgentEnv{Home: r.home, Tokens: r.tokens, Version: "test"},
	})
	return timing.ReplaceAllString(out.String()+"|stderr|"+errb.String(), `"durationMs":0`), code
}

func TestAttachedAndHeadlessGiveTheSameOutput(t *testing.T) {
	r := newAttachedRig(t)
	file := r.home + "/data.db"
	if _, code := r.run(t, "", "connections", "create", "--name", "main", "--type", "sqlite", "--database", file, "--json"); code != 0 {
		t.Fatal("create")
	}
	r.startRuntime(t)

	commands := [][]string{
		{"types", "--json"},
		{"connections", "list", "--json"},
		{"connections", "list"},
		{"connections", "get", "main", "--json"},
		{"connections", "get", "ghost", "--json"},
		{"connections", "test", "main", "--json"},
		{"meta", "databases", "main", "--json"},
		{"meta", "schemas", "main", "--json"},
		{"meta", "tables", "main", "--json"},
		{"meta", "table", "main", "_init", "--json"},
		{"meta", "table", "main", "nope", "--json"},
		{"sql", "query", "main", "--sql", "SELECT 1 AS a, 'x' AS b", "--json"},
		{"sql", "query", "main", "--sql", "SELECT 1 AS a; SELECT 2 AS b", "--result-set", "2"},
		{"sql", "query", "main", "--sql", "DELETE FROM _init", "--json"},
		{"sql", "query", "main", "--sql", "SELEC 1", "--json"},
		{"sql", "query", "ghost", "--sql", "SELECT 1", "--json"},
	}
	for _, args := range commands {
		before := r.calls.Load()
		attached, aCode := r.run(t, "", args...)
		served := r.calls.Load() - before
		headlessArgs := append(append([]string{}, args...), "--headless")
		headless, hCode := r.run(t, "", headlessArgs...)
		if r.calls.Load()-before != served {
			t.Errorf("%v: --headless still reached the runtime", args)
		}
		if served == 0 {
			t.Errorf("%v: the command did not go through the runtime", args)
		}
		if aCode != hCode || attached != headless {
			t.Errorf("%v differs\nattached (exit %d):\n%s\nheadless (exit %d):\n%s", args, aCode, attached, hCode, headless)
		}
	}
}

func TestWithoutARuntimeTheCliFallsBackToHeadless(t *testing.T) {
	r := newAttachedRig(t) // nothing listens on the socket
	out, code := r.run(t, "", "connections", "create", "--name", "main", "--type", "sqlite", "--database", r.home+"/data.db", "--json")
	if code != 0 || !strings.Contains(out, `"name":"main"`) {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code := r.run(t, "", "sql", "query", "main", "--sql", "SELECT 7 AS n", "--format", "csv"); code != 0 || !strings.Contains(out, "7") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if r.calls.Load() != 0 {
		t.Fatal("no runtime was running")
	}
}

func TestAttachedWritesLandInTheSameStore(t *testing.T) {
	r := newAttachedRig(t)
	r.startRuntime(t)
	create := []string{"connections", "create", "--name", "viaruntime", "--type", "sqlite", "--database", r.home + "/data.db", "--json"}
	if _, code := r.run(t, "", create...); code != 0 {
		t.Fatal("create")
	}
	if r.calls.Load() == 0 {
		t.Fatal("create did not go through the runtime")
	}
	if _, code := r.run(t, "", "connections", "get", "viaruntime", "--headless", "--json"); code != 0 {
		t.Fatal("a connection saved through the runtime must be visible in-process")
	}
	// A refusal in the runtime keeps its code and exit status.
	if out, code := r.run(t, "", "sql", "query", "viaruntime", "--sql", "DELETE FROM _init", "--allow-write", "--yes", "--json"); code != 4 || !strings.Contains(out, "READONLY_BLOCKED") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestStatusShowsTheRuntime(t *testing.T) {
	r := newAttachedRig(t)
	if out, code := r.run(t, "", "status"); code != 0 || !strings.Contains(out, "runtime: not running") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	r.startRuntime(t)
	out, code := r.run(t, "", "status", "--json")
	if code != 0 || !strings.Contains(out, `"runtime":{`) || !strings.Contains(out, `"running":true`) || !strings.Contains(out, `"mcp":false`) {
		t.Fatalf("exit %d\n%s", code, out)
	}
}
