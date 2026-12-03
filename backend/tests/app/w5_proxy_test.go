package app_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// recordingProxy refuses every tunnel (502) and answers plain requests with an OpenAI-style model list. It records
// what it was asked, which proves a request went through it.
type recordingProxy struct {
	*httptest.Server
	mu  sync.Mutex
	got []string
}

func newRecordingProxy(t *testing.T) *recordingProxy {
	t.Helper()
	p := &recordingProxy{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.URL.String()
		if r.Method == http.MethodConnect {
			target = r.Host
		}
		p.mu.Lock()
		p.got = append(p.got, r.Method+" "+target)
		p.mu.Unlock()
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"model-via-proxy"}]}`))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *recordingProxy) saw(want string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, g := range p.got {
		if g == want {
			return true
		}
	}
	return false
}

func (p *recordingProxy) hostPort() (string, int) {
	h, port, _ := net.SplitHostPort(p.Listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return h, n
}

func TestW5ProxySettingsAndTest(t *testing.T) {
	a := start(t, "")
	p := newRecordingProxy(t)
	host, port := p.hostPort()
	manual, pw := netproxy.Manual, "p@ss w/rd:1" //nolint:gosec // a made-up password for a fake proxy

	var v api.ProxyView
	a.must("SettingsService.GetProxy", api.Empty{}, &v)
	if v.Mode != netproxy.System || v.HasPassword || v.Port != 0 {
		t.Fatalf("defaults: %+v", v)
	}
	// A wrong value changes nothing and names the field.
	bad := 99999
	if e := a.wantCode("SettingsService.SetProxy", api.SetProxyRequest{ProxyInput: api.ProxyInput{Mode: &manual, Host: &host, Port: &bad}}, errs.InvalidArgument); e.Detail != "field: proxy.port" {
		t.Fatalf("detail %q", e.Detail)
	}
	a.must("SettingsService.GetProxy", api.Empty{}, &v)
	if v.Mode != netproxy.System {
		t.Fatalf("a refused update changed the setting: %+v", v)
	}
	user := "alice"
	a.must("SettingsService.SetProxy", api.SetProxyRequest{ProxyInput: api.ProxyInput{Mode: &manual, Host: &host, Port: &port, User: &user, Password: &pw}}, &v)
	if v.Mode != netproxy.Manual || v.Host != host || v.Port != port || v.User != "alice" || !v.HasPassword {
		t.Fatalf("saved: %+v", v)
	}

	// The password is write-only: no response carries it.
	for _, m := range []string{"SettingsService.GetProxy", "SettingsService.Get"} {
		resp, err := http.Post(a.base+"/rpc/"+m, "application/json", strings.NewReader("{}")) //nolint:gosec // local adapter
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(body), "p@ss") || strings.Contains(string(body), "w/rd") {
			t.Fatalf("%s returned the password: %s", m, body)
		}
	}

	var res netproxy.Result
	target := "http://files.example.test/lib.jar"
	a.must("SettingsService.TestProxy", api.TestProxyRequest{Target: target}, &res)
	if !res.OK || !res.ViaProxy || res.Status != 200 || !p.saw("HEAD "+target) {
		t.Fatalf("test: %+v proxy saw %v", res, p.got)
	}
	// Fields in the request are tried without being saved.
	other := "9"
	a.must("SettingsService.TestProxy", api.TestProxyRequest{ProxyInput: api.ProxyInput{Host: &other, Port: ptrInt(1)}, Target: target}, &res)
	if res.OK || res.Stage != netproxy.StageProxyUnreachable || !strings.Contains(res.Message, "Cannot reach the proxy at 9:1") {
		t.Fatalf("unreachable: %+v", res)
	}
	a.must("SettingsService.GetProxy", api.Empty{}, &v)
	if v.Host != host || v.Port != port {
		t.Fatalf("a test saved its fields: %+v", v)
	}
	a.wantCode("SettingsService.TestProxy", api.TestProxyRequest{Target: "ftp://x/"}, errs.InvalidArgument)

	// Clearing the password, then going direct.
	a.must("SettingsService.SetProxy", api.SetProxyRequest{ProxyInput: api.ProxyInput{ClearPassword: true}}, &v)
	if v.HasPassword {
		t.Fatalf("%+v", v)
	}
	off := netproxy.Off
	a.must("SettingsService.SetProxy", api.SetProxyRequest{ProxyInput: api.ProxyInput{Mode: &off}}, &v)
	if v.Mode != netproxy.Off {
		t.Fatalf("%+v", v)
	}
}

func ptrInt(n int) *int { return &n }

// The driver download and the AI client really use the saved proxy, and follow a change without a restart.
func TestW5DownloadsAndAIGoThroughTheProxy(t *testing.T) {
	a := start(t, "")
	p := newRecordingProxy(t)
	host, port := p.hostPort()
	manual := netproxy.Manual
	a.must("SettingsService.SetProxy", api.SetProxyRequest{ProxyInput: api.ProxyInput{Mode: &manual, Host: &host, Port: &port}}, nil)

	// Maven Central is https, so the first thing the proxy sees is the tunnel request; it refuses and the task fails.
	var tk task.Task
	a.must("DriverService.Download", api.DriverRequest{ID: "oracle", Approved: true}, &tk)
	done := settle(t, a, tk.ID, task.Failed)
	if done.Error == nil || done.Error.Code != errs.ConnFailed || !p.saw("CONNECT repo1.maven.org:443") {
		t.Fatalf("download: %+v, proxy saw %v", done.Error, p.got)
	}

	// An AI provider on a non-local address reaches its server through the proxy.
	key := "sk-test-0123456789abcdef"
	var prov ai.ProviderConfig
	a.must("AIService.SaveProvider", api.SaveProviderRequest{
		Provider: ai.ProviderConfig{Name: "remote", Kind: ai.KindOpenAICompatible, BaseURL: "http://llm.example.test/v1", DefaultModel: "m"}, APIKey: &key,
	}, &prov)
	var models api.ListModelsResponse
	a.must("AIService.ListModels", api.ProviderIDRequest{ProviderID: prov.ID}, &models)
	if !p.saw("GET http://llm.example.test/v1/models") {
		t.Fatalf("the model list did not go through the proxy: %v", p.got)
	}
	raw, _ := json.Marshal(models)
	if !strings.Contains(string(raw), "model-via-proxy") {
		t.Fatalf("%s", raw)
	}
}
