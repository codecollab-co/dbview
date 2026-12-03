package cli_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
)

// fakeCloud stands in for the tunnel adapter: it reports two stages, remembers the secret and
// settings it was given, and hands back a local address.
type fakeCloud struct {
	mu       sync.Mutex
	secrets  []domain.Secret
	settings []map[string]string
}

type fakeTunnel struct{}

func (fakeTunnel) LocalAddr() string { return "127.0.0.1:6000" }
func (fakeTunnel) Close() error      { return nil }

func (f *fakeCloud) OpenTunnel(_ context.Context, req conn.TunnelRequest, report func(conn.TestStep)) (conn.Tunnel, error) {
	f.mu.Lock()
	f.secrets = append(f.secrets, req.Secret)
	f.settings = append(f.settings, req.Settings)
	f.mu.Unlock()
	report(conn.TestStep{Name: "tunnel: ssh login", OK: true, DurationMs: 3, Message: "bastion.example:22"})
	report(conn.TestStep{Name: "tunnel: forward", OK: true, DurationMs: 1, Message: req.Host})
	return fakeTunnel{}, nil
}

func (f *fakeCloud) Token(context.Context, conn.TokenRequest, func(conn.TestStep)) (domain.Secret, error) {
	return "", nil
}

func (f *fakeCloud) last() (domain.Secret, map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secrets[len(f.secrets)-1], f.settings[len(f.settings)-1]
}

func TestTunnelOptionsAndPassword(t *testing.T) {
	w := newFakeWorld(t)
	const tunnelPw = "tunnel-sentinel-pw"
	create := []string{"connections", "create", "--name", "viassh", "--host", "db.internal", "--database", "main",
		"--option", "tunnel.kind=ssh", "--option", "tunnel.ssh.host=bastion.example", "--option", "tunnel.ssh.user=jump", "--tunnel-password-stdin", "--password", "right"}
	out := w.step(t, 0, tunnelPw+"\n", append(create, "--json")...)
	if strings.Contains(out, tunnelPw) {
		t.Fatalf("the tunnel password was printed:\n%s", out)
	}
	if !strings.Contains(out, `"tunnel.ssh.host":"bastion.example"`) {
		t.Fatalf("options are shown: %s", out)
	}
	if w.secrets.Len() != 3 { // main's password, then this one's database and tunnel passwords
		t.Fatalf("secrets stored: %d", w.secrets.Len())
	}

	testOut := w.step(t, 0, "", "connections", "test", "viassh", "--json")
	golden(t, "conn_test_tunnel_json", testOut)
	golden(t, "conn_test_tunnel_human", w.step(t, 0, "", "connections", "test", "viassh"))
	if strings.Contains(testOut, tunnelPw) {
		t.Fatal("the tunnel password was printed by test")
	}
	golden(t, "conn_get_tunnel_human", w.step(t, 0, "", "connections", "get", "viassh"))

	// Update merges and removes options, and the tunnel password can be replaced or cleared.
	w.step(t, 0, "", "connections", "update", "viassh", "--option", "tunnel.ssh.port=2222", "--unset-option", "tunnel.ssh.user")
	got := w.step(t, 0, "", "connections", "get", "viassh", "--json")
	if !strings.Contains(got, `"tunnel.ssh.port":"2222"`) || strings.Contains(got, "tunnel.ssh.user") || !strings.Contains(got, `"tunnel.kind":"ssh"`) {
		t.Fatalf("%s", got)
	}
	w.step(t, 0, "second-pw", "connections", "update", "viassh", "--tunnel-password-stdin")
	w.step(t, 0, "", "connections", "update", "viassh", "--clear-tunnel-password")
	if w.secrets.Len() != 2 {
		t.Fatalf("clearing must remove the tunnel secret, %d left", w.secrets.Len())
	}
	w.step(t, 0, "", "connections", "update", "viassh", "--unset-option", "tunnel.kind", "--unset-option", "tunnel.ssh.host", "--unset-option", "tunnel.ssh.port")
	if get := w.step(t, 0, "", "connections", "get", "viassh", "--json"); strings.Contains(get, "tunnel.") {
		t.Fatalf("options not removed: %s", get)
	}

	// Refusals.
	for name, args := range map[string][]string{
		"secret in an option":  {"connections", "create", "--name", "x", "--host", "h", "--option", "tunnel.ssh.password=hunter2", "--json"},
		"not key=value":        {"connections", "create", "--name", "x", "--host", "h", "--option", "justwords", "--json"},
		"duplicate option":     {"connections", "create", "--name", "x", "--host", "h", "--option", "a=1", "--option", "a=2", "--json"},
		"two stdin secrets":    {"connections", "create", "--name", "x", "--host", "h", "--password-stdin", "--tunnel-password-stdin", "--json"},
		"both tunnel pw flags": {"connections", "update", "viassh", "--tunnel-password-stdin", "--clear-tunnel-password", "--json"},
		"set and unset":        {"connections", "update", "viassh", "--option", "a=1", "--unset-option", "a", "--json"},
	} {
		if out, errOut, code := runWith(t, w.svc, "stdin-secret", args...); code != 2 || strings.Contains(out+errOut, "hunter2") {
			t.Errorf("%s: exit %d\n%s%s", name, code, out, errOut)
		}
	}
}

func TestTunnelSecretReachesTheTunnelNotTheDatabase(t *testing.T) {
	w := newFakeWorld(t)
	fc := &fakeCloud{}
	w.svc.Connections.WithCloudAccess(fc)
	w.step(t, 0, "tunnel-only", "connections", "create", "--name", "t1", "--host", "db", "--option", "tunnel.kind=ssh", "--tunnel-password-stdin", "--password", "right")
	w.step(t, 0, "", "connections", "test", "t1")
	if sec, set := fc.last(); sec != "tunnel-only" || set["kind"] != "ssh" {
		t.Fatalf("tunnel got %q %v", sec, set)
	}
	// An unsaved test has no tunnel secret, and the database password is never handed to the tunnel.
	w.step(t, 0, "right", "connections", "test", "--host", "h", "--option", "tunnel.kind=ssh", "--password-stdin")
	if sec, _ := fc.last(); sec != "" {
		t.Fatalf("the database password reached the tunnel: %q", sec)
	}
	// Deleting the connection removes the tunnel secret too.
	before := w.secrets.Len()
	w.step(t, 0, "", "connections", "delete", "t1", "--yes")
	if w.secrets.Len() != before-2 { // its database password and its tunnel password
		t.Fatalf("secrets %d -> %d", before, w.secrets.Len())
	}
}
