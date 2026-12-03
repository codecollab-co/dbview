package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/internal/cli"
)

func (r *rig) executeWith(ctx context.Context, env *cli.AgentEnv, args ...string) (out, errOut string, code int) {
	var o, e bytes.Buffer
	code = cli.Execute(ctx, args, cli.Env{
		In: strings.NewReader(""), Out: &o, Err: &e, Now: time.Now, IDs: ids{}, OS: "test", Arch: "test", GoVer: "test", Agent: env,
	})
	return o.String(), e.String(), code
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// A runtime serves the MCP endpoint; `mcp restart` makes it listen again on the same address.
func TestCLIMCPRestartKeepsTheAddressAndTheEndpointAnswers(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.execute(ctx, nil, "runtime", "start", "--foreground") }()
	t.Cleanup(func() { cancel(); <-done })
	waitRunning(t, r)

	if off, _ := r.runJSON(t, 0, "mcp", "restart"); off["enabled"] != false || off["restarted"] != false || !strings.Contains(toJSON(off["note"]), "mcp enable") {
		t.Fatalf("restart with MCP off = %v, want a status with a note", off)
	}
	enabled, _ := r.runJSON(t, 0, "mcp", "enable")
	url, _ := enabled["url"].(string)
	d, _ := r.runJSON(t, 0, "mcp", "restart")
	if d["restarted"] != true || d["runtimeStarted"] != false || d["url"] != url {
		t.Fatalf("restart = %v, want restarted at %s", d, url)
	}
	st, _ := r.runJSON(t, 0, "runtime", "status")
	mcp, _ := st["status"].(map[string]any)["mcp"].(map[string]any)
	if mcp["serving"] != true {
		t.Fatalf("not serving after restart: %v", st)
	}
	conn, err := net.Dial("tcp", strings.TrimSuffix(strings.TrimPrefix(url, "http://"), "/mcp"))
	if err != nil {
		t.Fatalf("the endpoint does not listen after the restart: %v", err)
	}
	_ = conn.Close()
}

// With no runtime, restart tries to start one; a program that exits at once is reported with the runtime log.
func TestCLIMCPRestartReportsARuntimeThatDoesNotStart(t *testing.T) {
	r := newRig(t)
	r.runJSON(t, 0, "mcp", "enable")
	fake := filepath.Join(r.home, "fake-dbview")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho boom >&2\nexit 3\n"), 0o700); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	env := r.agentEnv()
	env.Executable = fake
	if _, _, code := r.executeWith(ctx(), env, "mcp", "restart", "--json"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}

func ctx() context.Context { return context.Background() }

func TestCLIMCPCallDryRunSendsNothing(t *testing.T) {
	r := newRig(t)
	r.runJSON(t, 0, "mcp", "policy", "sample", "write-with-approval")

	d, _ := r.runJSON(t, 0, "mcp", "call", "run_query", "--dry-run", "--args-json", `{"connection":"sample","sql":"DELETE FROM items"}`)
	if d["dryRun"] != true || d["tool"] != "run_query" || d["access"] != "write with approval" || d["missingArguments"] != nil {
		t.Fatalf("dry run = %v", d)
	}
	if risk, _ := d["risk"].(map[string]any); risk["level"] != "high" || risk["action"] != "write" || d["confirmationRequired"] != true {
		t.Fatalf("dry run lacks the risk of the tool: %v", d)
	}
	if hist, _, _ := r.execute(ctx(), nil, "history", "list"); strings.Contains(hist, "DELETE") {
		t.Fatalf("a dry run reached the history: %s", hist)
	}
	// the row is still there: nothing ran
	out, _ := r.runJSON(t, 0, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"SELECT count(*) AS n FROM items"}`)
	if !strings.Contains(toJSON(out), "3") {
		t.Fatalf("count = %v", out)
	}

	m, _ := r.runJSON(t, 0, "mcp", "call", "run_query", "--dry-run", "--args-json", `{"connection":"sample"}`)
	if got, _ := m["missingArguments"].([]any); len(got) != 1 || got[0] != "sql" {
		t.Fatalf("missing = %v", m["missingArguments"])
	}
	if _, code := r.runJSON(t, 2, "mcp", "call", "no_such_tool", "--dry-run"); code != "INVALID_ARGUMENT" {
		t.Fatalf("unknown tool = %q", code)
	}
}
