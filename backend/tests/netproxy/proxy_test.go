// Package netproxy_test tests the proxy settings against a fake HTTP proxy: plain and CONNECT requests, credentials,
// the bypass list, a proxy nobody listens at, and a change of the settings between two requests.
package netproxy_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
)

// seen is one request that reached the fake proxy.
type seen struct{ Method, Target, Auth string }

// fakeProxy is an HTTP proxy. Plain requests (absolute URI) are answered by itself; CONNECT tunnels to tunnelTo.
type fakeProxy struct {
	*httptest.Server
	user, pass string // empty: no credentials needed
	tunnelTo   string
	mu         sync.Mutex
	got        []seen
}

func newProxy(t *testing.T, user, pass, tunnelTo string) *fakeProxy {
	t.Helper()
	p := &fakeProxy{user: user, pass: pass, tunnelTo: tunnelTo}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProxy) serve(w http.ResponseWriter, r *http.Request) {
	target := r.URL.String()
	if r.Method == http.MethodConnect {
		target = r.Host
	}
	p.mu.Lock()
	p.got = append(p.got, seen{r.Method, target, r.Header.Get("Proxy-Authorization")})
	p.mu.Unlock()
	if p.user != "" && r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(p.user+":"+p.pass)) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="fake"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method != http.MethodConnect {
		w.Header().Set("X-Fake-Proxy", "1")
		return
	}
	up, err := net.Dial("tcp", p.tunnelTo)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	c, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	_, _ = c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
	go func() { _, _ = io.Copy(c, up); _ = c.Close() }()
}

func (p *fakeProxy) seen() []seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]seen(nil), p.got...)
}

func (p *fakeProxy) cfg() netproxy.Config {
	host, port, _ := net.SplitHostPort(p.Listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return netproxy.Config{Mode: netproxy.Manual, Host: host, Port: n}
}

// deadAddr is a local address that refuses connections.
func deadAddr(t *testing.T) (string, int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return "127.0.0.1", port
}

// secureTarget is an HTTPS server and a Tester that trusts it. Requests name example.com, which the certificate covers
// and which is never resolved: the client hands the name to the proxy.
func secureTarget(t *testing.T) (addr string, tester netproxy.Tester) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(srv.Close)
	base := srv.Client().Transport.(*http.Transport)
	return srv.Listener.Addr().String(), netproxy.Tester{Base: base, Timeout: 5 * time.Second}
}

func test(t *testing.T, tester netproxy.Tester, cfg netproxy.Config, target string) netproxy.Result {
	t.Helper()
	res, err := tester.Test(context.Background(), cfg, target)
	if err != nil {
		t.Fatalf("Test(%s): %v", target, err)
	}
	return res
}

func TestPlainRequestGoesThroughTheProxy(t *testing.T) {
	p := newProxy(t, "", "", "")
	res := test(t, netproxy.Tester{}, p.cfg(), "http://files.example.test/lib.jar")
	if !res.OK || !res.ViaProxy || res.Stage != netproxy.StageOK || res.Status != 200 || res.Proxy != p.Listener.Addr().String() {
		t.Fatalf("%+v", res)
	}
	got := p.seen()
	if len(got) != 1 || got[0].Method != "HEAD" || got[0].Target != "http://files.example.test/lib.jar" {
		t.Fatalf("the proxy saw %+v", got)
	}
}

func TestHTTPSRequestUsesConnect(t *testing.T) {
	addr, tester := secureTarget(t)
	p := newProxy(t, "", "", addr)
	res := test(t, tester, p.cfg(), "https://example.com/maven2/")
	if !res.OK || !res.ViaProxy || res.Status != http.StatusNoContent {
		t.Fatalf("%+v", res)
	}
	if got := p.seen(); len(got) != 1 || got[0].Method != "CONNECT" || got[0].Target != "example.com:443" {
		t.Fatalf("the proxy saw %+v", got)
	}
}

func TestProxyCredentials(t *testing.T) {
	addr, tester := secureTarget(t)
	p := newProxy(t, "alice", "s3cret!", addr)
	for name, target := range map[string]string{"plain": "http://files.example.test/", "connect": "https://example.com/"} {
		t.Run(name, func(t *testing.T) {
			cfg := p.cfg()
			res := test(t, tester, cfg, target)
			if res.OK || res.Stage != netproxy.StageProxyAuth || !strings.Contains(res.Message, "user name and password") {
				t.Fatalf("no credentials: %+v", res)
			}
			cfg.User, cfg.Password = "alice", "wrong"
			if res = test(t, tester, cfg, target); res.OK || res.Stage != netproxy.StageProxyAuth || !strings.Contains(res.Message, "did not accept") {
				t.Fatalf("wrong password: %+v", res)
			}
			cfg.Password = "s3cret!"
			if res = test(t, tester, cfg, target); !res.OK || !res.ViaProxy {
				t.Fatalf("right credentials: %+v", res)
			}
			for _, s := range p.seen() { // the secret travels to the proxy only, and never into a result
				if strings.Contains(res.Message, "s3cret") || strings.Contains(s.Target, "s3cret") {
					t.Fatalf("leak: %+v %+v", res, s)
				}
			}
		})
	}
}

func TestHostsOnTheBypassListSkipTheProxy(t *testing.T) {
	p := newProxy(t, "", "", "")
	direct := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(direct.Close)

	// Loopback never uses a proxy, with or without a list.
	res := test(t, netproxy.Tester{}, p.cfg(), direct.URL)
	if !res.OK || res.ViaProxy || len(p.seen()) != 0 || !strings.Contains(res.Message, "without a proxy") {
		t.Fatalf("loopback: %+v seen %v", res, p.seen())
	}

	cfg := p.cfg()
	cfg.Bypass = netproxy.ParseBypass("*.corp.test, 10.0.0.0/8 intranet.test")
	for host, want := range map[string]bool{
		"build.corp.test": true, "corp.test": false, "x.build.corp.test": true, "10.1.2.3": true, "11.1.2.3": false,
		"intranet.test": true, "wiki.intranet.test": true, "notintranet.test": false, "localhost": true, "[::1]": true,
		"Intranet.Test.": true, "files.example.test": false,
	} {
		if got := cfg.Bypasses(host); got != want {
			t.Errorf("Bypasses(%q) = %v, want %v", host, got, want)
		}
	}
	for _, host := range []string{"build.corp.test", "intranet.test", "10.9.9.9"} {
		u, _ := url.Parse("http://" + host + "/")
		if proxy, err := cfg.Func()(&http.Request{URL: u}); err != nil || proxy != nil {
			t.Errorf("%s: proxy %v, %v", host, proxy, err)
		}
	}
	u, _ := url.Parse("http://files.example.test/")
	if proxy, err := cfg.Func()(&http.Request{URL: u}); err != nil || proxy.Host != p.Listener.Addr().String() {
		t.Errorf("a host off the list: %v, %v", proxy, err)
	}
	cfg.Bypass = []string{"*"}
	if proxy, _ := cfg.Func()(&http.Request{URL: u}); proxy != nil {
		t.Error("* must bypass everything")
	}
}

func TestUnreachableProxyHasAClearMessage(t *testing.T) {
	_, tester := secureTarget(t)
	host, port := deadAddr(t)
	cfg := netproxy.Config{Mode: netproxy.Manual, Host: host, Port: port, User: "bob", Password: "hunter2"}
	for _, target := range []string{"http://files.example.test/", "https://example.com/"} {
		res := test(t, tester, cfg, target)
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if res.OK || res.Stage != netproxy.StageProxyUnreachable || !strings.Contains(res.Message, "Cannot reach the proxy at "+addr) ||
			!strings.Contains(res.Message, "connection refused") || strings.Contains(res.Message, "hunter2") {
			t.Fatalf("%s: %+v", target, res)
		}
	}
}

func TestProxyRefusingTheTunnelAndATargetThatFails(t *testing.T) {
	_, tester := secureTarget(t)
	// A proxy that cannot reach the target answers CONNECT with 502.
	p := newProxy(t, "", "", "127.0.0.1:1")
	res := test(t, tester, p.cfg(), "https://example.com/")
	if res.OK || res.Stage != netproxy.StageProxyRefused || !strings.Contains(res.Message, "Bad Gateway") {
		t.Fatalf("%+v", res)
	}
	// Plain request answered 5xx by the proxy itself.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(bad.Close)
	cfg := netproxy.Config{Mode: netproxy.Manual, Host: "127.0.0.1", Port: bad.Listener.Addr().(*net.TCPAddr).Port}
	if res := test(t, tester, cfg, "http://files.example.test/"); res.OK || res.Stage != netproxy.StageTargetFailed || res.Status != 502 {
		t.Fatalf("%+v", res)
	}
}

func TestOffGoesDirectAndBadInputIsRefused(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(direct.Close)
	res := test(t, netproxy.Tester{}, netproxy.Config{Mode: netproxy.Off}, direct.URL)
	if !res.OK || res.ViaProxy || res.Proxy != "" {
		t.Fatalf("%+v", res)
	}
	for name, tc := range map[string]struct {
		cfg    netproxy.Config
		target string
		field  string
	}{
		"no host":      {netproxy.Config{Mode: netproxy.Manual, Port: 3128}, "", "proxy.host"},
		"url as host":  {netproxy.Config{Mode: netproxy.Manual, Host: "http://p:3128", Port: 3128}, "", "proxy.host"},
		"no port":      {netproxy.Config{Mode: netproxy.Manual, Host: "p"}, "", "proxy.port"},
		"password":     {netproxy.Config{Mode: netproxy.Manual, Host: "p", Port: 1, Password: "x"}, "", "proxy.user"},
		"bad mode":     {netproxy.Config{Mode: "pac"}, "", "proxy.mode"},
		"bad target":   {netproxy.Config{Mode: netproxy.Off}, "ftp://x/", "target"},
		"target creds": {netproxy.Config{Mode: netproxy.Off}, "https://u:p@x/", "target"},
	} {
		_, err := netproxy.Tester{}.Test(context.Background(), tc.cfg, tc.target)
		var e *errs.Error
		if errs.CodeOf(err) != errs.InvalidArgument || !errorsAs(err, &e) || e.Detail != "field: "+tc.field {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func errorsAs(err error, target **errs.Error) bool {
	e, ok := errs.As(err)
	*target = e
	return ok
}

// A change of the settings reaches the next request of a client that already exists.
func TestClientFollowsTheSettingsWithoutARestart(t *testing.T) {
	p := newProxy(t, "", "", "")
	var mu sync.Mutex
	cfg := netproxy.Config{Mode: netproxy.Off}
	client := netproxy.NewClient(func() (netproxy.Config, error) { mu.Lock(); defer mu.Unlock(); return cfg, nil })
	get := func() error {
		resp, err := client.Get("http://files.example.test/x")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get(); err == nil { // off: direct, and the name does not resolve
		t.Fatal("a direct request to an unknown name should fail")
	}
	if len(p.seen()) != 0 {
		t.Fatal("proxy used while off")
	}
	mu.Lock()
	cfg = p.cfg()
	mu.Unlock()
	if err := get(); err != nil || len(p.seen()) != 1 {
		t.Fatalf("manual: %v, proxy saw %v", err, p.seen())
	}
	mu.Lock()
	cfg.Host = ""
	mu.Unlock()
	if err := get(); err == nil || !strings.Contains(err.Error(), "needs a host") || len(p.seen()) != 1 {
		t.Fatalf("an incomplete proxy must fail the request, not go direct: %v", err)
	}
}

// System mode is Go's ProxyFromEnvironment, which reads the environment once per process, so it runs in a child.
func TestSystemModeFollowsTheEnvironment(t *testing.T) {
	if os.Getenv("DBVIEW_PROXY_CHILD") != "" {
		res, err := netproxy.Tester{Timeout: 5 * time.Second}.Test(context.Background(), netproxy.Config{Mode: netproxy.System}, os.Getenv("DBVIEW_PROXY_CHILD"))
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewEncoder(os.Stdout).Encode(res)
		return
	}
	p := newProxy(t, "", "", "")
	run := func(env ...string) netproxy.Result {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSystemModeFollowsTheEnvironment$") //nolint:gosec // re-runs this test binary
		cmd.Env = append(os.Environ(), append([]string{"DBVIEW_PROXY_CHILD=http://files.example.test/", "HTTP_PROXY=", "http_proxy=", "NO_PROXY=", "no_proxy="}, env...)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("child: %v\n%s", err, out)
		}
		var res netproxy.Result
		for line := range strings.SplitSeq(string(out), "\n") {
			if json.Unmarshal([]byte(line), &res) == nil && res.Target != "" {
				return res
			}
		}
		t.Fatalf("no result in %q", out)
		return res
	}
	if res := run("HTTP_PROXY=" + p.URL); !res.OK || !res.ViaProxy || len(p.seen()) != 1 {
		t.Fatalf("HTTP_PROXY: %+v", res)
	}
	if res := run("HTTP_PROXY="+p.URL, "NO_PROXY=files.example.test"); res.ViaProxy || len(p.seen()) != 1 {
		t.Fatalf("NO_PROXY: %+v", res) // went direct, where the name does not resolve
	}
}

func TestMessagesNeverHoldThePassword(t *testing.T) {
	cfg := netproxy.Config{Mode: netproxy.Manual, Host: "p", Port: 3128, User: "u", Password: "topsecret"}
	if b, _ := json.Marshal(cfg); strings.Contains(string(b), "topsecret") {
		t.Fatalf("marshalled: %s", b)
	}
}
