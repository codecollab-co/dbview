package cli_test

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"
)

// proxyWorld is the settings and proxy services over a real store and an in-memory secret store.
type proxyWorld struct {
	svc     *cli.Services
	secrets *secret.Memory
}

func newProxyWorld(t *testing.T) *proxyWorld {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	secrets := secret.NewMemory()
	return &proxyWorld{secrets: secrets, svc: &cli.Services{
		Settings: settings.New(db.Settings(), time.Now),
		Proxy:    netproxy.New(settings.New(db.Settings(), time.Now), secrets, time.Now),
	}}
}

func (w *proxyWorld) run(t *testing.T, wantCode int, stdin string, args ...string) string {
	t.Helper()
	out, errb, code := runWith(t, w.svc, stdin, args...)
	if code != wantCode {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, out, errb)
	}
	if strings.Contains(out+errb, "s3cret") {
		t.Fatalf("%v printed the proxy password:\n%s\n%s", args, out, errb)
	}
	return out + errb
}

// fakeProxy answers every plain request itself, and wants alice / s3cret!.
func fakeProxy(t *testing.T) (host string, port int) {
	t.Helper()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret!"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != want {
			w.WriteHeader(http.StatusProxyAuthRequired)
		}
	}))
	t.Cleanup(srv.Close)
	h, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	n, _ := strconv.Atoi(p)
	return h, n
}

// scrubPort makes the output of a test independent of the port the fake proxy got.
func scrubPort(out string, port int) string {
	return strings.ReplaceAll(out, strconv.Itoa(port), "<port>")
}

func TestProxySettingsKeysAndPassword(t *testing.T) {
	w := newProxyWorld(t)
	golden(t, "settings_get_all_proxy_human", w.run(t, 0, "", "settings", "get"))
	golden(t, "settings_get_proxy_password_unset_human", w.run(t, 0, "", "settings", "get", "proxy.password"))
	w.run(t, 0, "", "settings", "set", "proxy.mode", "manual")
	w.run(t, 0, "", "settings", "set", "proxy.host", "proxy.corp.example")
	w.run(t, 0, "", "settings", "set", "proxy.port", "3128")
	w.run(t, 0, "", "settings", "set", "proxy.user", "alice")
	golden(t, "settings_set_proxy_bypass_json", w.run(t, 0, "", "settings", "set", "proxy.bypass", "*.corp.example, 10.0.0.0/8", "--json"))
	w.run(t, 2, "", "settings", "set", "proxy.port", "70000", "--json")
	w.run(t, 2, "", "settings", "set", "proxy.mode", "pac", "--json")

	// The password is read from standard input only, and kept in the secret store only.
	golden(t, "settings_set_proxy_password_argument_json", w.run(t, 2, "", "settings", "set", "proxy.password", "s3cret!", "--json"))
	if _, err := w.secrets.Get(netproxy.PasswordRef); err == nil {
		t.Fatal("a password given as an argument was stored")
	}
	golden(t, "settings_set_proxy_password_json", w.run(t, 0, "s3cret!\n", "settings", "set", "proxy.password", "-", "--json"))
	if got, err := w.secrets.Get(netproxy.PasswordRef); err != nil || got.Reveal() != "s3cret!" {
		t.Fatalf("secret store: %v", err)
	}
	w.run(t, 2, "", "settings", "set", "proxy.password", "-", "--json") // empty standard input
	golden(t, "settings_get_proxy_password_human", w.run(t, 0, "", "settings", "get", "proxy.password"))
	golden(t, "settings_get_all_proxy_set_human", w.run(t, 0, "", "settings", "get"))
	golden(t, "settings_unset_proxy_password_json", w.run(t, 0, "", "settings", "unset", "proxy.password", "--json"))
	if _, err := w.secrets.Get(netproxy.PasswordRef); err == nil {
		t.Fatal("unset left the password in the secret store")
	}
}

func TestProxyTestCommand(t *testing.T) {
	host, port := fakeProxy(t)
	w := newProxyWorld(t)
	target := "http://files.example.test/lib.jar"
	set := func(k, v string) { w.run(t, 0, "", "settings", "set", k, v) }

	// Not set up yet: system mode with no proxy in the environment would go direct, so test a manual one.
	w.run(t, 2, "", "proxy", "test", "--mode", "manual", "--target", target, "--json") // no host or port
	set("proxy.mode", "manual")
	set("proxy.host", host)
	set("proxy.port", strconv.Itoa(port))

	// A user and password are needed: 407.
	golden(t, "proxy_test_auth_json", scrubPort(w.run(t, 3, "", "proxy", "test", "--target", target, "--json"), port))
	golden(t, "proxy_test_auth_human", scrubPort(w.run(t, 3, "", "proxy", "test", "--target", target), port))

	// Flags try values for one run and save nothing.
	golden(t, "proxy_test_flags_json", scrubPort(w.run(t, 0, "s3cret!\n", "proxy", "test", "--target", target, "--user", "alice", "--password-stdin", "--json"), port))
	if got := w.run(t, 0, "", "settings", "get", "proxy.user"); strings.TrimSpace(got) != "" {
		t.Fatalf("proxy test saved a user: %q", got)
	}

	// Saved user and password.
	set("proxy.user", "alice")
	w.run(t, 0, "s3cret!", "settings", "set", "proxy.password", "-")
	golden(t, "proxy_test_ok_human", scrubPort(w.run(t, 0, "", "proxy", "test", "--target", target), port))
	w.run(t, 3, "wrong", "proxy", "test", "--target", target, "--password-stdin", "--json")

	// A proxy nobody listens at.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	set("proxy.port", strconv.Itoa(dead))
	golden(t, "proxy_test_unreachable_json", scrubPort(w.run(t, 3, "", "proxy", "test", "--target", target, "--json"), dead))
	golden(t, "proxy_test_unreachable_human", scrubPort(w.run(t, 3, "", "proxy", "test", "--target", target), dead))

	// Bad target and the off mode.
	w.run(t, 2, "", "proxy", "test", "--target", "ftp://x/", "--json")
	set("proxy.mode", "off")
	if out := w.run(t, 3, "", "proxy", "test", "--target", target, "--json"); !strings.Contains(out, `"viaProxy":false`) { // direct: the name does not resolve
		t.Fatalf("off mode: %s", out)
	}
}
