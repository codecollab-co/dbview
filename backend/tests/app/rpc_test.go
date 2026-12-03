package app_test

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func TestRPCShape(t *testing.T) {
	a := start(t, "")
	var info api.AppInfo
	a.must("SystemService.GetAppInfo", map[string]any{}, &info)
	if info.ContractVersion != contract.Version || info.DataDir != a.home {
		t.Fatalf("info = %+v", info)
	}
	// An empty body is {}.
	res, err := http.Post(a.base+"/rpc/SystemService.GetAppInfo", "application/json", nil)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("empty body: %v %v", err, res)
	}
	_ = res.Body.Close()

	e := a.wantCode("Nope.Nothing", map[string]any{}, errs.NotFound)
	if !strings.Contains(e.Message, "Nope.Nothing") {
		t.Fatalf("message %q", e.Message)
	}
	a.wantCode("ConnectionService.ListConnections", map[string]any{"typo": 1}, errs.InvalidArgument)
	a.wantCode("ConnectionService.GetConnection", map[string]any{"id": "not-a-uuid"}, errs.NotFound)
	a.wantCode("QueryService.Cancel", "a string is not an object", errs.InvalidArgument)

	var ready api.Empty
	a.must("SystemService.UIReady", api.UIReadyRequest{UI: "test", Text: "hello"}, &ready)
	for end := time.Now().Add(3 * time.Second); !strings.Contains(a.log.String(), "ui ready"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("UIReady not logged:\n%s", a.log)
		}
	}
}

func TestHeartbeatAndFilter(t *testing.T) {
	a := start(t, "")
	all := a.subscribe()
	only := a.subscribe(app.EventConnectionState)
	all.waitFor(5*time.Second, "heartbeat", func(e event) bool { return e.Name == app.EventHeartbeat })
	var hb app.HeartbeatEvent
	all.all()[0].into(t, &hb)
	if hb.Seq < 1 {
		t.Fatalf("heartbeat %+v", hb)
	}
	time.Sleep(1200 * time.Millisecond)
	if n := len(only.all()); n != 0 {
		t.Fatalf("the names filter let %d events through", n)
	}
}

// The adapter must never listen on a network address, answer a foreign Host or take a cross-site Origin.
func TestLoopbackOnly(t *testing.T) {
	out, err := exec.Command(adapterBin, "-addr", "0.0.0.0:0", "-home", t.TempDir()).CombinedOutput() //nolint:gosec // test runs the adapter it built
	if err == nil || !strings.Contains(string(out), "loopback") {
		t.Fatalf("0.0.0.0 accepted: %v %s", err, out)
	}
	a := start(t, "")
	raw := func(headers string) string {
		t.Helper()
		c, err := net.Dial("tcp", strings.TrimPrefix(a.base, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		_, _ = fmt.Fprintf(c, "GET /health HTTP/1.1\r\n%sConnection: close\r\n\r\n", headers)
		line, _ := bufio.NewReader(c).ReadString('\n')
		return line
	}
	if l := raw("Host: 127.0.0.1\r\n"); !strings.Contains(l, "200") {
		t.Fatalf("good host: %s", l)
	}
	if l := raw("Host: evil.example\r\n"); !strings.Contains(l, "403") {
		t.Fatalf("foreign Host header not refused: %s", l)
	}
	if l := raw("Host: 127.0.0.1\r\nOrigin: https://evil.example\r\n"); !strings.Contains(l, "403") {
		t.Fatalf("foreign Origin not refused: %s", l)
	}
	if l := raw("Host: localhost\r\nOrigin: http://localhost:5173\r\n"); !strings.Contains(l, "200") {
		t.Fatalf("local dev origin refused: %s", l)
	}
}

// Quitting with a streaming cursor open must still end cleanly and promptly.
func TestGracefulShutdownWithOpenCursor(t *testing.T) {
	cfg, pw := pgConn(t, "pg-shutdown")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	st := a.subscribe(app.EventQueryRows)
	var ex executeResp
	a.must("QueryService.Execute", api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT generate_series(1, 200000000)"}, &ex)
	st.waitFor(10*time.Second, "first rows", func(e event) bool { return e.Name == app.EventQueryRows })
	start := time.Now()
	a.stop()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("shutdown took %s", d)
	}
	if strings.Contains(a.log.String(), "panic") {
		t.Fatalf("panic during shutdown:\n%s", a.log)
	}
}
