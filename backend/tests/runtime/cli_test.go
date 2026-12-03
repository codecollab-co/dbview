package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/cli"
)

type ids struct{}

func (ids) New() string { return domain.UUIDv7{}.New() }

func (r *rig) agentEnv() *cli.AgentEnv {
	return &cli.AgentEnv{
		Home: r.home, Tokens: r.tokens, Version: "test",
		Open: func(context.Context) (*cli.AgentServices, func() error, error) {
			return &cli.AgentServices{Core: r.local, Approvals: r.app.Approvals, Agent: r.app.Agent}, func() error { return nil }, nil
		},
	}
}

func (r *rig) execute(ctx context.Context, stdin io.Reader, args ...string) (out, errOut string, code int) {
	var o, e bytes.Buffer
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	code = cli.Execute(ctx, args, cli.Env{
		In: stdin, Out: &o, Err: &e, Now: time.Now, IDs: ids{}, OS: "test", Arch: "test", GoVer: "test",
		Agent: r.agentEnv(),
	})
	return o.String(), e.String(), code
}

type envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (r *rig) runJSON(t *testing.T, wantCode int, args ...string) (data map[string]any, errCode string) {
	t.Helper()
	out, errOut, code := r.execute(context.Background(), nil, append(args, "--json")...)
	if code != wantCode {
		t.Fatalf("dbview %s = exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, wantCode, out, errOut)
	}
	var env envelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	_ = json.Unmarshal(env.Data, &data)
	if env.Error != nil {
		errCode = env.Error.Code
	}
	return data, errCode
}

func TestCLIRuntimeLifecycleAndAttachedStatus(t *testing.T) {
	r := newRig(t)
	if d, _ := r.runJSON(t, 0, "runtime", "status"); d["running"] != false {
		t.Fatalf("status before start = %v", d)
	}
	if d, _ := r.runJSON(t, 0, "runtime", "stop"); d["stopped"] == true {
		t.Fatalf("stop with nothing running = %v", d)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { _, _, code := r.execute(ctx, nil, "runtime", "start", "--foreground"); done <- code }()
	waitRunning(t, r)

	d, _ := r.runJSON(t, 0, "runtime", "status")
	st, _ := d["status"].(map[string]any)
	if d["running"] != true || st["version"] != "test" || st["contractVersion"] != float64(1) {
		t.Fatalf("status = %v", d)
	}
	// start again is a no-op that reports the running one
	if d, _ := r.runJSON(t, 0, "runtime", "start"); d["running"] != true || d["started"] == true {
		t.Fatalf("second start = %v", d)
	}
	if d, _ := r.runJSON(t, 0, "runtime", "stop"); d["stopped"] != true {
		t.Fatalf("stop = %v", d)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("foreground runtime exited with %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the foreground runtime did not stop")
	}
	cancel()
	if d, _ := r.runJSON(t, 0, "runtime", "status"); d["running"] != false {
		t.Fatalf("status after stop = %v", d)
	}
}

func waitRunning(t *testing.T, r *rig) {
	t.Helper()
	for range 200 {
		out, _, _ := r.execute(context.Background(), nil, "runtime", "status", "--json")
		if strings.Contains(out, `"running":true`) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("the runtime never came up")
}

func TestCLIMCPEnableConfigPolicyAndApprovals(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()

	if d, _ := r.runJSON(t, 0, "mcp", "status"); d["enabled"] != false || d["exposedConnections"] != float64(0) {
		t.Fatalf("status = %v", d)
	}

	// enable makes a stable URL and shows the token once
	first, _ := r.runJSON(t, 0, "mcp", "enable")
	token, _ := first["token"].(string)
	url, _ := first["url"].(string)
	if len(token) < 40 || !strings.HasPrefix(url, "http://127.0.0.1:") || !strings.HasSuffix(url, "/mcp") {
		t.Fatalf("enable = %v", first)
	}
	if again, _ := r.runJSON(t, 0, "mcp", "enable"); again["token"] != nil || again["url"] != url {
		t.Fatalf("a second enable must keep the token and URL: %v", again)
	}
	if reset, _ := r.runJSON(t, 0, "mcp", "enable", "--reset-token"); reset["token"] == nil || reset["token"] == token {
		t.Fatalf("--reset-token = %v", reset)
	}

	// config: stdio holds no token; http holds it and warns
	out, errOut, code := r.execute(ctx, nil, "mcp", "config", "--client", "claude-code")
	if code != 0 || strings.Contains(out, "Bearer") || !strings.Contains(out, "mcp serve --stdio") || errOut != "" {
		t.Fatalf("stdio config = %d\n%s\n%s", code, out, errOut)
	}
	out, errOut, code = r.execute(ctx, nil, "mcp", "config", "--client", "generic", "--transport", "http")
	if code != 0 || !strings.Contains(out, url) || !strings.Contains(out, "Bearer ") || !strings.Contains(errOut, "secret") {
		t.Fatalf("http config = %d\n%s\n%s", code, out, errOut)
	}
	if _, errCode := r.runJSON(t, 2, "mcp", "config", "--client", "vim"); errCode != string(errs.InvalidArgument) {
		t.Fatalf("bad client = %s", errCode)
	}

	// policy starts at none; the tool list is the same either way
	if d, _ := r.runJSON(t, 0, "mcp", "policy", "sample"); d["agentPolicy"] != "none" {
		t.Fatalf("default policy = %v", d)
	}
	if _, errCode := r.runJSON(t, 2, "mcp", "policy", "sample", "everything"); errCode != string(errs.InvalidArgument) {
		t.Fatalf("bad policy = %s", errCode)
	}
	if _, errCode := r.runJSON(t, 4, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"SELECT 1"}`); errCode != string(errs.PermissionDenied) {
		t.Fatalf("call on a hidden connection = %s", errCode)
	}
	r.runJSON(t, 0, "mcp", "policy", "sample", "write-with-approval")
	if d, _ := r.runJSON(t, 0, "mcp", "status"); d["exposedConnections"] != float64(1) {
		t.Fatalf("status = %v", d)
	}
	if out, _, code := r.execute(ctx, nil, "mcp", "tools"); code != 0 || !strings.Contains(out, "run_query") || strings.Contains(out, "approve") {
		t.Fatalf("tools = %d\n%s", code, out)
	}

	// a read works
	d, _ := r.runJSON(t, 0, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"SELECT count(*) FROM items"}`)
	if d["rowCount"] != float64(1) {
		t.Fatalf("call = %v", d)
	}
	if _, errCode := r.runJSON(t, 2, "mcp", "call", "run_query", "--args-json", `[1]`); errCode != string(errs.InvalidArgument) {
		t.Fatalf("args that are not an object = %s", errCode)
	}

	// a write on a read-only connection is blocked (exit 4) even with write-with-approval
	if _, errCode := r.runJSON(t, 4, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"DELETE FROM items"}`); errCode != string(errs.ReadonlyBlocked) {
		t.Fatalf("write on read-only = %s", errCode)
	}

	// switch the connection to ask: now the write waits for a person
	if _, err := r.local.SaveConnection(ctx, saveMode(r, domain.ModeAsk)); err != nil {
		t.Fatal(err)
	}
	failed, errCode := r.runJSON(t, 4, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"DELETE FROM items WHERE id = 1"}`)
	id, _ := failed["approvalId"].(string)
	if errCode != string(errs.NeedsApproval) || id == "" {
		t.Fatalf("write on ask = %s %v", errCode, failed)
	}
	out, _, _ = r.execute(ctx, nil, "approvals", "list")
	if !strings.Contains(out, id) || !strings.Contains(out, "DELETE FROM items WHERE id = 1") {
		t.Fatalf("approvals list = %s", out)
	}

	// approve needs --yes, and shows the statement
	_, errOut, code = r.execute(ctx, nil, "approvals", "approve", id)
	if code != 4 || !strings.Contains(errOut, "DELETE FROM items WHERE id = 1") {
		t.Fatalf("approve without --yes = %d %s", code, errOut)
	}
	if got, _ := r.app.Approvals.Get(ctx, id); got.Status != "pending" {
		t.Fatalf("approval is %s after a refused approve", got.Status)
	}
	r.runJSON(t, 0, "approvals", "approve", id, "--yes")
	done, _ := r.runJSON(t, 0, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"DELETE FROM items WHERE id = 1","approvalId":"`+id+`"}`)
	if done["rowsAffected"] != float64(1) {
		t.Fatalf("approved run = %v", done)
	}
	if _, errCode := r.runJSON(t, 1, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"DELETE FROM items WHERE id = 1","approvalId":"`+id+`"}`); errCode != string(errs.Conflict) {
		t.Fatalf("second use = %s", errCode)
	}
	if _, errCode := r.runJSON(t, 1, "approvals", "approve", id, "--yes"); errCode != string(errs.Conflict) {
		t.Fatalf("approve twice = %s", errCode)
	}

	// reject
	again, _ := r.runJSON(t, 4, "mcp", "call", "run_query", "--args-json", `{"connection":"sample","sql":"DELETE FROM items"}`)
	rid := again["approvalId"].(string)
	if d, _ := r.runJSON(t, 0, "approvals", "reject", rid); d["status"] != "rejected" {
		t.Fatalf("reject = %v", d)
	}
	if out, _, code := r.execute(ctx, nil, "approvals", "list", "--status", "all"); code != 0 || !strings.Contains(out, "rejected") || !strings.Contains(out, "used") {
		t.Fatalf("list all = %d\n%s", code, out)
	}
	if _, errCode := r.runJSON(t, 5, "approvals", "approve", "nope", "--yes"); errCode != string(errs.NotFound) {
		t.Fatalf("approve unknown = %s", errCode)
	}

	r.runJSON(t, 0, "mcp", "disable")
	if d, _ := r.runJSON(t, 0, "mcp", "status"); d["enabled"] != false {
		t.Fatalf("status after disable = %v", d)
	}
}

// With a runtime up, enabling MCP makes it serve the endpoint at once, and disabling stops it.
func TestCLIEnableReloadsTheRunningRuntime(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.execute(ctx, nil, "runtime", "start", "--foreground") }()
	t.Cleanup(func() { cancel(); <-done })
	waitRunning(t, r)

	d, _ := r.runJSON(t, 0, "mcp", "enable")
	if d["runtimeReloaded"] != true {
		t.Fatalf("enable = %v", d)
	}
	st, _ := r.runJSON(t, 0, "runtime", "status")
	if mcp, _ := st["status"].(map[string]any)["mcp"].(map[string]any); mcp["serving"] != true {
		t.Fatalf("runtime status = %v", st)
	}
	r.runJSON(t, 0, "mcp", "disable")
	st, _ = r.runJSON(t, 0, "runtime", "status")
	if mcp, _ := st["status"].(map[string]any)["mcp"].(map[string]any); mcp["serving"] == true {
		t.Fatalf("runtime still serving MCP after disable: %v", st)
	}
}

// `mcp serve --stdio` speaks MCP on the command's input and output.
func TestCLIServeStdio(t *testing.T) {
	r := newRig(t)
	r.runJSON(t, 0, "mcp", "policy", "sample", "read")
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var e bytes.Buffer
		cli.Execute(ctx, []string{"mcp", "serve", "--stdio"}, cli.Env{In: inR, Out: outW, Err: &e, Now: time.Now, IDs: ids{}, Agent: r.agentEnv()})
		_ = outW.Close()
	}()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, &sdk.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_connections"})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].(*sdk.TextContent).Text, `"sample"`) {
		t.Fatalf("list_connections = %v %v", res, err)
	}
	_ = cs.Close()
	cancel()
	wg.Wait()
}

func TestCLIWithoutAgentSupportFailsClearly(t *testing.T) {
	var o, e bytes.Buffer
	code := cli.Execute(context.Background(), []string{"runtime", "status", "--json"}, cli.Env{Out: &o, Err: &e, Now: time.Now, IDs: ids{}})
	if code != 1 || !strings.Contains(o.String(), "INTERNAL") {
		t.Fatalf("runtime status without support = %d %s", code, o.String())
	}
}

func saveMode(r *rig, mode domain.AccessMode) conn.SaveInput {
	c := r.conn
	c.Mode = mode
	return conn.SaveInput{Connection: c}
}
