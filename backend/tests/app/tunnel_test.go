package app_test

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// The SSH tests use the Docker OpenSSH server of backend/tests/tunnel (port 55438, forwarding to the
// test PostgreSQL), so they need DBVIEW_TEST_SSH=1 and DBVIEW_TEST_PG, and they cannot run at the same
// time as `make test-tunnel`.
const (
	sshAddr      = "127.0.0.1:55438"
	sshContainer = "dbview-test-ssh"
	sshPassword  = "tunnel-test-pw"
)

func startSSHD(t *testing.T) {
	t.Helper()
	if os.Getenv("DBVIEW_TEST_SSH") != "1" {
		t.Skip("DBVIEW_TEST_SSH is not 1 (needs Docker, port 55438)")
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil { //nolint:gosec // fixed test commands
			t.Fatalf("docker %s: %v\n%s", args[0], err, out)
		}
	}
	run("build", "-q", "-t", "dbview-test-sshd", "../../testdata/tunnel/sshd")
	_ = exec.Command("docker", "rm", "-f", sshContainer).Run()
	run("run", "-d", "--name", sshContainer, "-p", "127.0.0.1:55438:22", "-e", "AUTHORIZED_KEY=", "dbview-test-sshd")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", sshContainer).Run() })
	for range 100 {
		if c, err := net.DialTimeout("tcp", sshAddr, time.Second); err == nil {
			_ = c.Close()
			time.Sleep(300 * time.Millisecond)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("sshd did not start")
}

// hostKeyOf reads the key from the Detail of a trust_host_key error: "<host:port> <type> <fingerprint>".
func hostKeyOf(t *testing.T, e *app.ErrorBody) (host, fingerprint string) {
	t.Helper()
	if e == nil || e.NextAction != "trust_host_key" {
		t.Fatalf("want NextAction trust_host_key, got %+v", e)
	}
	f := strings.Fields(e.Detail)
	if len(f) != 3 || !strings.HasPrefix(f[2], "SHA256:") {
		t.Fatalf("detail %q is not \"host type fingerprint\"", e.Detail)
	}
	return f[0], f[2]
}

func TestSSHTunnelTrustHostKeyAndState(t *testing.T) {
	in, pw := pgConn(t, "via-ssh")
	startSSHD(t)
	in.Host = "host.docker.internal" // as the SSH server sees the database
	in.Options = map[string]string{
		"tunnel.kind": "ssh", "tunnel.ssh.host": "127.0.0.1", "tunnel.ssh.port": "55438", "tunnel.ssh.user": "tester", "tunnel.ssh.auth": "password",
	}
	a := start(t, "", withArgs("-prefetch", "10"))
	st := a.subscribe(app.EventTunnelState, app.EventConnectionState)
	v := saveConn(t, a, in, pw)
	a.must("ConnectionService.SetTunnelSecret", api.SetTunnelSecretRequest{ConnectionID: v.ID, Secret: sshPassword}, nil)

	// First contact: refused, with the fingerprint to show.
	host, fp := hostKeyOf(t, a.call("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, nil))
	if host != sshAddr {
		t.Fatalf("host %q", host)
	}
	// Bad requests and a wrong fingerprint do not trust anything.
	a.wantCode("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{ConnectionID: v.ID, Host: host, Fingerprint: "nope"}, errs.InvalidArgument)
	e := a.call("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{ConnectionID: v.ID, Host: host, Fingerprint: "SHA256:not-the-servers-key"}, nil)
	if _, got := hostKeyOf(t, e); got != fp {
		t.Fatalf("second refusal shows %q, want %q", got, fp)
	}
	if data, _ := os.ReadFile(a.home + "/known_hosts"); strings.Contains(string(data), "55438") {
		t.Fatal("a wrong fingerprint was saved")
	}

	// The form's flow: the test fails the same way; trusting without a connection id only records the answer.
	test := func() api.TestConnectionResponse {
		var tr api.TestConnectionResponse
		in.ID = v.ID
		a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: in}, &tr)
		return tr
	}
	if tr := test(); tr.OK || tr.Error == nil || tr.Error.NextAction != "trust_host_key" {
		t.Fatalf("test before trust: %+v", tr)
	}
	var echoed api.TrustHostKeyResponse
	a.must("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{Host: host, Fingerprint: fp}, &echoed)
	if echoed.Connection != nil {
		t.Fatalf("no connection was named, yet one was opened: %+v", echoed)
	}
	if tr := test(); !tr.OK {
		t.Fatalf("test after trust: %+v", tr)
	}
	if err := os.Remove(a.home + "/known_hosts"); err != nil { // forget the server again
		t.Fatal(err)
	}
	e = a.call("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, nil)
	if _, got := hostKeyOf(t, e); got != fp {
		t.Fatalf("refusal after forgetting shows %q", got)
	}

	// The right fingerprint: trusted once, the connection opens, tunnel.state says up.
	var tru api.TrustHostKeyResponse
	a.must("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{ConnectionID: v.ID, Host: host, Fingerprint: fp}, &tru)
	if tru.Connection == nil || tru.Connection.State != "open" || tru.Fingerprint != fp {
		t.Fatalf("trust: %+v", tru)
	}
	var up app.TunnelStateEvent
	st.waitFor(10*time.Second, "tunnel up", func(e event) bool {
		return e.Name == app.EventTunnelState && json.Unmarshal(e.Data, &up) == nil && up.State == "up"
	})
	if up.ConnectionID != v.ID || up.Kind != "ssh" {
		t.Fatalf("tunnel.state: %+v", up)
	}
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	if rows := a.runOne(t, s.SessionID, "SELECT 1"); len(rows) != 1 {
		t.Fatalf("query through the tunnel: %v", rows)
	}

	// Closing the connection closes the tunnel and says so. The key is now known: no second question.
	a.must("ConnectionService.CloseConnection", api.IDRequest{ID: v.ID}, nil)
	st.waitFor(10*time.Second, "tunnel closed", func(e event) bool {
		var x app.TunnelStateEvent
		return e.Name == app.EventTunnelState && json.Unmarshal(e.Data, &x) == nil && x.State == "closed" && x.ConnectionID == v.ID
	})
	var info api.ConnectionInfo
	a.must("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, &info)
	if info.State != "open" {
		t.Fatalf("reopen: %+v", info)
	}
}

// The tunnel calls that need no SSH server: the secret is write-only and a trust needs a real fingerprint.
func TestTunnelCallsWithoutAServer(t *testing.T) {
	a := start(t, "")
	v := saveConn(t, a, api.ConnectionInput{Name: "t", TypeID: "sqlite", Database: sqliteFile(t)}, "")
	a.must("ConnectionService.SetTunnelSecret", api.SetTunnelSecretRequest{ConnectionID: v.ID, Secret: "pw"}, nil)
	a.must("ConnectionService.SetTunnelSecret", api.SetTunnelSecretRequest{ConnectionID: v.ID, Secret: ""}, nil) // removes it
	a.wantCode("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{Host: "h:22", Fingerprint: "md5:x"}, errs.InvalidArgument)
	var r api.TrustHostKeyResponse
	a.must("ConnectionService.TrustHostKey", api.TrustHostKeyRequest{Host: "h:22", Fingerprint: "SHA256:abc"}, &r)
	if r.Connection != nil || r.Fingerprint != "SHA256:abc" {
		t.Fatalf("trust: %+v", r)
	}
}
