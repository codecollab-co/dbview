package tunnel_test

// SSH tests run against a Docker OpenSSH container on port 55438 that forwards to
// the test PostgreSQL on 55433 (`make pg-up`). They run only when
// DBVIEW_TEST_SSH=1; the PostgreSQL checks also need DBVIEW_TEST_PG (see `make test-tunnel`).

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/pg"
	"github.com/codecollab-co/dbview/tunnel"
)

const (
	sshAddr      = "127.0.0.1:55438"
	sshContainer = "dbview-test-ssh"
	sshPassword  = "tunnel-test-pw"
)

var (
	sshKey, sshKeyPass string // private key files; the second has the passphrase "key-pass"
)

func TestMain(m *testing.M) {
	if os.Getenv("DBVIEW_TEST_SSH") != "1" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "dbview-ssh-test")
	if err != nil {
		panic(err)
	}
	sshKey, sshKeyPass = filepath.Join(dir, "id"), filepath.Join(dir, "id-pass")
	authorized := newKey(sshKey, "") + "\n" + newKey(sshKeyPass, "key-pass")
	code := 1
	if err := startSSHD(authorized); err != nil {
		println("cannot start the SSH container:", err.Error())
	} else {
		code = m.Run()
	}
	_ = exec.Command("docker", "rm", "-f", sshContainer).Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func startSSHD(authorized string) error {
	if out, err := exec.Command("docker", "build", "-q", "-t", "dbview-test-sshd", "../../testdata/tunnel/sshd").CombinedOutput(); err != nil {
		return &execErr{"docker build", out, err}
	}
	_ = exec.Command("docker", "rm", "-f", sshContainer).Run()
	if out, err := exec.Command("docker", "run" /* #nosec G204 -- fixed test command */, "-d", "--name", sshContainer, "-p", "127.0.0.1:55438:22",
		"-e", "AUTHORIZED_KEY="+authorized, "dbview-test-sshd").CombinedOutput(); err != nil {
		return &execErr{"docker run", out, err}
	}
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", sshAddr, time.Second); err == nil {
			banner, _ := bufio.NewReader(c).ReadString('\n')
			_ = c.Close()
			if strings.HasPrefix(banner, "SSH-2.0") {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return &execErr{"wait for sshd", nil, context.DeadlineExceeded}
}

type execErr struct {
	what string
	out  []byte
	err  error
}

func (e *execErr) Error() string { return e.what + ": " + e.err.Error() + " " + string(e.out) }

// newKey writes an ed25519 key pair (path and path.pub) and returns the authorized_keys line.
func newKey(path, passphrase string) string {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	var blk *pem.Block
	if passphrase == "" {
		blk, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		blk, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		panic(err)
	}
	sp, _ := ssh.NewPublicKey(pub)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	if err := os.WriteFile(path, pem.EncodeToMemory(blk), 0o600); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path+".pub", []byte(line+"\n"), 0o600); err != nil {
		panic(err)
	}
	return line
}

// writeKey is for tests that only need a readable key file.
func writeKey(t *testing.T, passphrase string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "id")
	newKey(p, passphrase)
	return p
}

func needSSH(t *testing.T) {
	t.Helper()
	if os.Getenv("DBVIEW_TEST_SSH") != "1" {
		t.Skip("DBVIEW_TEST_SSH is not 1 (needs Docker, port 55438)")
	}
}

func sshSpec(auth tunnel.SSHAuth, target tunnel.Target, knownHosts string) tunnel.SSHSpec {
	s := tunnel.SSHSpec{Target: target, SSHHost: "127.0.0.1", SSHPort: 55438, User: "tester", Auth: auth, KnownHosts: knownHosts}
	switch auth {
	case tunnel.SSHPassword:
		s.Secret = domain.Secret(sshPassword)
	case tunnel.SSHKey:
		s.KeyFile = sshKey
	}
	return s
}

// trusting returns a trust callback that accepts and counts its calls.
func trusting(n *atomic.Int32) tunnel.Option {
	return tunnel.WithTrust(func(context.Context, tunnel.HostKey) (bool, error) { n.Add(1); return true, nil })
}

// inContainer is the test PostgreSQL as the container sees it (Docker Desktop's host alias).
var inContainer = tunnel.Target{Host: "host.docker.internal", Port: 55433}

func pgConfig(t *testing.T, addr string) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_PG")
	if raw == "" {
		t.Skip("DBVIEW_TEST_PG is not set")
	}
	u, err := url.Parse(raw)
	must(t, err)
	host, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)
	pass, _ := u.User.Password()
	return driver.OpenConfig{Host: host, Port: n, User: u.User.Username(), Secret: domain.Secret(pass), Database: u.Path[1:], TLS: domain.TLSDisable}
}

func queryOne(t *testing.T, addr string) {
	t.Helper()
	sess, err := pg.Driver{}.Open(ctx5(t), pgConfig(t, addr))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	if err := sess.Ping(ctx5(t)); err != nil {
		t.Fatal(err)
	}
}

func TestSSHPasswordAndKeyReachPostgres(t *testing.T) {
	needSSH(t)
	for _, auth := range []tunnel.SSHAuth{tunnel.SSHPassword, tunnel.SSHKey} {
		t.Run(string(auth), func(t *testing.T) {
			var trusted atomic.Int32
			var steps []tunnel.Step
			tun, err := tunnel.Open(ctx5(t), sshSpec(auth, inContainer, filepath.Join(t.TempDir(), "known_hosts")),
				trusting(&trusted), tunnel.WithProgress(func(s tunnel.Step) { steps = append(steps, s) }))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tun.Close() }()
			if got := strings.Join(stepNames(steps), ","); got != "authenticate,open tunnel,reach target" {
				t.Fatalf("steps %s", got)
			}
			if !strings.HasPrefix(tun.LocalAddr(), "127.0.0.1:") {
				t.Fatalf("must bind 127.0.0.1 only: %s", tun.LocalAddr())
			}
			queryOne(t, tun.LocalAddr())
			if trusted.Load() != 1 {
				t.Fatalf("trust asked %d times", trusted.Load())
			}
		})
	}
}

func TestSSHFirstUseAsksThenRemembers(t *testing.T) {
	needSSH(t)
	kh := filepath.Join(t.TempDir(), "sub", "known_hosts")
	spec := sshSpec(tunnel.SSHPassword, tunnel.Target{Host: "127.0.0.1", Port: 22}, kh)

	_, err := tunnel.Open(ctx5(t), spec) // no way to ask: refuse, and say how to continue
	if e := asErr(t, err); e.NextAction != "trust_host_key" || !strings.Contains(e.Detail, "SHA256:") {
		t.Fatalf("got %+v", e)
	}
	_, err = tunnel.Open(ctx5(t), spec, tunnel.WithTrust(func(context.Context, tunnel.HostKey) (bool, error) { return false, nil }))
	if errs.CodeOf(err) != errs.Cancelled {
		t.Fatalf("declined trust: %v", err)
	}
	if b, _ := readFile(kh); len(b) != 0 {
		t.Fatalf("nothing may be saved without trust: %q", b)
	}

	var asked atomic.Int32
	tun, err := tunnel.Open(ctx5(t), spec, trusting(&asked))
	must(t, err)
	_ = tun.Close()
	if b, _ := readFile(kh); !strings.HasPrefix(string(b), "[127.0.0.1]:55438 ") {
		t.Fatalf("known_hosts: %q", b)
	}
	tun, err = tunnel.Open(ctx5(t), spec, trusting(&asked)) // known now: no question
	must(t, err)
	_ = tun.Close()
	if asked.Load() != 1 {
		t.Fatalf("asked %d times", asked.Load())
	}
}

func TestSSHChangedHostKeyIsNeverAccepted(t *testing.T) {
	needSSH(t)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	pub, _ := ssh.NewPublicKey(other)
	kh := filepath.Join(t.TempDir(), "known_hosts")
	seed := "[127.0.0.1]:55438 " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + "\n"
	must(t, os.WriteFile(kh, []byte(seed), 0o600))

	var asked atomic.Int32
	_, err := tunnel.Open(ctx5(t), sshSpec(tunnel.SSHPassword, tunnel.Target{Host: "127.0.0.1", Port: 22}, kh), trusting(&asked))
	e := asErr(t, err)
	if e.Code != errs.TunnelFailed || !strings.Contains(e.Message, "host key has changed") || !strings.Contains(e.Hint, kh) {
		t.Fatalf("got %+v", e)
	}
	if asked.Load() != 0 {
		t.Fatal("a changed key must not even be offered for trust")
	}
	if b, _ := readFile(kh); string(b) != seed {
		t.Fatalf("known_hosts changed: %q", b)
	}
}

func TestSSHLoginFailures(t *testing.T) {
	needSSH(t)
	target := tunnel.Target{Host: "127.0.0.1", Port: 22}
	var n atomic.Int32
	kh := filepath.Join(t.TempDir(), "known_hosts")

	bad := sshSpec(tunnel.SSHPassword, target, kh)
	bad.Secret = "wrong"
	_, err := tunnel.Open(ctx5(t), bad, trusting(&n))
	if e := asErr(t, err); e.Code != errs.AuthFailed || !strings.Contains(e.Hint, "password") {
		t.Fatalf("wrong password: %+v", e)
	}

	enc := sshSpec(tunnel.SSHKey, target, kh)
	enc.KeyFile = sshKeyPass
	_, err = tunnel.Open(ctx5(t), enc, trusting(&n))
	if e := asErr(t, err); e.Code != errs.AuthFailed || !strings.Contains(e.Message, "needs its passphrase") {
		t.Fatalf("missing passphrase: %+v", e)
	}
	enc.Secret = "nope"
	_, err = tunnel.Open(ctx5(t), enc, trusting(&n))
	if e := asErr(t, err); e.Code != errs.AuthFailed || !strings.Contains(e.Message, "passphrase") {
		t.Fatalf("wrong passphrase: %+v", e)
	}
	enc.Secret = "key-pass"
	tun, err := tunnel.Open(ctx5(t), enc, trusting(&n))
	must(t, err)
	_ = tun.Close()

	missing := sshSpec(tunnel.SSHKey, target, kh)
	missing.KeyFile = "/no/such/key"
	if _, err = tunnel.Open(ctx5(t), missing, trusting(&n)); !strings.Contains(asErr(t, err).Message, "SSH key file") {
		t.Fatalf("missing key file: %v", err)
	}

	noAgent := sshSpec(tunnel.SSHAgent, target, kh)
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err = tunnel.Open(ctx5(t), noAgent, trusting(&n)); !strings.Contains(asErr(t, err).Message, "No SSH agent") {
		t.Fatalf("no agent: %v", err)
	}

	unreachable := sshSpec(tunnel.SSHPassword, target, kh)
	unreachable.SSHPort = 1
	if _, err = tunnel.Open(ctx5(t), unreachable, trusting(&n)); !strings.Contains(asErr(t, err).Message, "Could not connect to the SSH server") {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestSSHTargetUnreachableFromServer(t *testing.T) {
	needSSH(t)
	var n atomic.Int32
	_, err := tunnel.Open(ctx5(t), sshSpec(tunnel.SSHPassword, tunnel.Target{Host: "127.0.0.1", Port: 9}, filepath.Join(t.TempDir(), "kh")), trusting(&n))
	if e := asErr(t, err); !strings.Contains(e.Message, "could not reach the database host") || e.Hint == "" {
		t.Fatalf("got %+v", e)
	}
}

func TestSSHReconnectsAfterTheServerDrops(t *testing.T) {
	needSSH(t)
	var n atomic.Int32
	tun, err := tunnel.Open(ctx5(t), sshSpec(tunnel.SSHKey, tunnel.Target{Host: "127.0.0.1", Port: 22}, filepath.Join(t.TempDir(), "kh")),
		trusting(&n), tunnel.WithTiming(tunnel.Timing{Ready: 5 * time.Second, Health: 200 * time.Millisecond, Backoff: 500 * time.Millisecond, KillWait: time.Second, Restarts: 6}))
	must(t, err)
	defer func() { _ = tun.Close() }()
	banner := func() {
		t.Helper()
		c, err := net.DialTimeout("tcp", tun.LocalAddr(), 2*time.Second)
		must(t, err)
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || !strings.HasPrefix(line, "SSH-2.0") {
			t.Fatalf("forwarded banner %q %v", line, err)
		}
	}
	banner()
	if out, err := exec.Command("docker", "restart", sshContainer).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	eventually(t, "reconnect", 40*time.Second, func() bool { h := tun.Health(); return h.Restarts >= 1 && h.State == tunnel.StateUp })
	banner()
	if n.Load() != 1 {
		t.Fatalf("the restarted server has the same host key, so trust is asked once, not %d times", n.Load())
	}
}

func TestSSHCloseReleasesThePort(t *testing.T) {
	needSSH(t)
	var n atomic.Int32
	tun, err := tunnel.Open(ctx5(t), sshSpec(tunnel.SSHPassword, tunnel.Target{Host: "127.0.0.1", Port: 22}, filepath.Join(t.TempDir(), "kh")), trusting(&n))
	must(t, err)
	addr := tun.LocalAddr()
	must(t, tun.Close())
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		_ = c.Close()
		t.Fatal("the local port should be closed")
	}
}

func readFile(p string) ([]byte, error) { return os.ReadFile(p) } // #nosec G304 -- a path the test made
