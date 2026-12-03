package mcp_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/mcp"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connectHTTP(ctx context.Context, url, token string) (*sdk.ClientSession, error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "http-client", Version: "1"}, nil)
	return client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearer{token}}}, nil)
}

func serve(t *testing.T, r *rig, token string) string {
	t.Helper()
	ln, err := mcp.ListenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = mcp.Serve(ctx, ln, mcp.Handler(mcp.NewServer(r.deps), domain.Secret(token)))
	}()
	t.Cleanup(func() { cancel(); <-done })
	return "http://" + ln.Addr().String() + mcp.Path
}

func TestHTTPNeedsTheBearerToken(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	url := serve(t, r, "s3cret-token")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for name, token := range map[string]string{"none": "", "wrong": "nope", "prefix": "s3cret"} {
		if cs, err := connectHTTP(ctx, url, token); err == nil {
			_ = cs.Close()
			t.Fatalf("connected with a %s token", name)
		}
	}
	cs, err := connectHTTP(ctx, url, "s3cret-token")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	q := ok(t, cs, "run_query", map[string]any{"connection": "ro", "sql": "SELECT count(*) FROM items"})
	if q.Body["rows"].([]any)[0].([]any)[0] != float64(3) {
		t.Fatalf("over HTTP: %s", q.Text)
	}

	// other paths and a hostile Host header (DNS rebinding) get nothing
	resp, err := http.Get(strings.TrimSuffix(url, mcp.Path) + "/other")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/other = %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(`{}`))
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer s3cret-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign Host header gave %d, want 403", resp.StatusCode)
	}
}

func TestOnlyLoopbackAddressesAreAccepted(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "192.168.1.5:80", "example.com:80", ":0", "[::]:0", "nonsense"} {
		if ln, err := mcp.ListenAddr(addr); err == nil {
			_ = ln.Close()
			t.Errorf("ListenAddr(%q) succeeded", addr)
		} else if errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("ListenAddr(%q) = %v, want INVALID_ARGUMENT", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:0"} {
		ln, err := mcp.ListenAddr(addr)
		if err != nil {
			t.Errorf("ListenAddr(%q) = %v", addr, err)
			continue
		}
		_ = ln.Close()
	}
}

func TestSocketTransportIsOwnerOnly(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	path := filepath.Join(r.home, "mcp.sock")
	ln, err := mcp.ListenSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, want 0600", fi.Mode().Perm())
	}
	if _, err := mcp.ListenSocket(path); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("listening twice = %v, want CONFLICT", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = mcp.Serve(ctx, ln, mcp.Handler(mcp.NewServer(r.deps), "tok")) }()
	t.Cleanup(func() { cancel(); <-done })

	hc := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer tok")
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}}
		return tr.RoundTrip(req)
	})}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "sock", Version: "1"}, nil).
		Connect(ctx, &sdk.StreamableClientTransport{Endpoint: "http://localhost" + mcp.Path, HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	ok(t, cs, "list_connections", nil)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostFollowsTheSettings(t *testing.T) {
	r := newRig(t)
	r.policy(t, "ro", guard.PolicyRead)
	var settings atomic.Pointer[mcp.Settings]
	settings.Store(&mcp.Settings{})
	host := mcp.NewHost(mcp.NewServer(r.deps), func(context.Context) (mcp.Settings, error) { return *settings.Load(), nil })
	defer host.Close()
	ctx := context.Background()

	if err := host.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if on, _ := host.Serving(); on {
		t.Fatal("serving while disabled")
	}

	settings.Store(&mcp.Settings{Enabled: true, Port: 0, Token: ""})
	if err := host.Reload(ctx); errs.CodeOf(err) != errs.SecretUnavailable {
		t.Fatalf("enabled without a token = %v, want SECRET_UNAVAILABLE", err)
	}

	settings.Store(&mcp.Settings{Enabled: true, Token: "one"})
	if err := host.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	on, addr := host.Serving()
	if !on || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("Serving = %v %q, want loopback", on, addr)
	}
	url := "http://" + addr + mcp.Path
	cs, err := connectHTTP(ctx, url, "one")
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	// a reset token takes effect at the next reload, and the old one stops working
	settings.Store(&mcp.Settings{Enabled: true, Token: "two"})
	if err := host.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	_, addr = host.Serving()
	url = "http://" + addr + mcp.Path
	if cs, err := connectHTTP(ctx, url, "one"); err == nil {
		_ = cs.Close()
		t.Fatal("the old token still works")
	}
	cs, err = connectHTTP(ctx, url, "two")
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	settings.Store(&mcp.Settings{})
	if err := host.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if on, _ := host.Serving(); on {
		t.Fatal("still serving after disable")
	}
	if c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr); err == nil {
		_ = c.Close()
		t.Fatal("the port still accepts connections after disable")
	}
}

func TestClientConfigs(t *testing.T) {
	for _, tc := range []struct {
		req          mcp.ConfigRequest
		secret       bool
		contains     []string
		notContained []string
	}{
		{mcp.ConfigRequest{Client: "claude-code", Transport: "stdio"}, false,
			[]string{`"command": "dbview"`, `"serve"`, `claude mcp add --transport stdio dbview -- dbview mcp serve --stdio`}, []string{"Bearer"}},
		{mcp.ConfigRequest{Client: "claude-code", Transport: "http", URL: "http://127.0.0.1:9/mcp", Token: "t0k3n-value"}, true,
			[]string{`"type": "http"`, `Bearer t0k3n-value`, `claude mcp add --transport http dbview http://127.0.0.1:9/mcp --header`}, nil},
		{mcp.ConfigRequest{Client: "codex", Transport: "stdio"}, false, []string{"[mcp_servers.dbview]", `command = "dbview"`}, nil},
		{mcp.ConfigRequest{Client: "codex", Transport: "http", URL: "http://127.0.0.1:9/mcp", Token: "t0k3n-value"}, false,
			[]string{`url = "http://127.0.0.1:9/mcp"`, "bearer_token_env_var"}, []string{"t0k3n-value"}},
		{mcp.ConfigRequest{Client: "generic", Transport: "http", URL: "http://127.0.0.1:9/mcp", Token: "t0k3n-value"}, true, []string{`"mcpServers"`, `Bearer t0k3n-value`}, nil},
	} {
		c, err := mcp.ClientConfig(tc.req)
		if err != nil {
			t.Fatalf("%+v: %v", tc.req, err)
		}
		all := c.Text + "\n" + c.AddCommand
		if c.Secret != tc.secret {
			t.Errorf("%s/%s: Secret = %v", tc.req.Client, tc.req.Transport, c.Secret)
		}
		for _, s := range tc.contains {
			if !strings.Contains(all, s) {
				t.Errorf("%s/%s lacks %q:\n%s", tc.req.Client, tc.req.Transport, s, all)
			}
		}
		for _, s := range tc.notContained {
			if strings.Contains(all, s) {
				t.Errorf("%s/%s must not contain %q:\n%s", tc.req.Client, tc.req.Transport, s, all)
			}
		}
		if tc.req.Client != "codex" && !json.Valid([]byte(c.Text)) {
			t.Errorf("%s/%s is not valid JSON:\n%s", tc.req.Client, tc.req.Transport, c.Text)
		}
	}
	for _, bad := range []mcp.ConfigRequest{
		{Client: "nope", Transport: "stdio"}, {Client: "codex", Transport: "pipe"}, {Client: "codex", Transport: "http"},
	} {
		if _, err := mcp.ClientConfig(bad); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%+v = %v, want INVALID_ARGUMENT", bad, err)
		}
	}
}
