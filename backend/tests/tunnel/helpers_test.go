// Package tunnel_test tests the tunnel package. Cloud providers run against the
// fake CLIs in testdata/tunnel/bin and never touch a real cloud or the machine's
// credentials. The SSH tests need Docker (see ssh_test.go).
package tunnel_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/tunnel"
)

var fastTiming = tunnel.Timing{Ready: 5 * time.Second, Health: 100 * time.Millisecond, Backoff: 50 * time.Millisecond, KillWait: 300 * time.Millisecond, Restarts: 3}

// fakes is a runner whose PATH holds the fake CLIs and whose HOME is a temp folder.
type fakes struct {
	home   string
	runner tunnel.ExecRunner
}

func newFakes(t *testing.T) *fakes {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed by the fake CLIs")
	}
	bin, err := filepath.Abs("../../testdata/tunnel/bin")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(home, "mode"), 0o750))
	return &fakes{home: home, runner: tunnel.ExecRunner{PATH: bin + ":/usr/bin:/bin", HOME: home}}
}

// without returns a runner that lacks the named fake CLIs.
func (f *fakes) without(t *testing.T, names ...string) tunnel.ExecRunner {
	t.Helper()
	dir := t.TempDir()
	skip := map[string]bool{"lib.sh": true}
	for _, n := range names {
		skip[n] = true
	}
	entries, _ := os.ReadDir("../../testdata/tunnel/bin")
	for _, e := range entries {
		if !skip[e.Name()] {
			src, _ := filepath.Abs("../../testdata/tunnel/bin/" + e.Name())
			must(t, os.Symlink(src, filepath.Join(dir, e.Name())))
		}
	}
	// the fakes find lib.sh next to themselves, so link it too
	lib, _ := filepath.Abs("../../testdata/tunnel/bin/lib.sh")
	must(t, os.Symlink(lib, filepath.Join(dir, "lib.sh")))
	return tunnel.ExecRunner{PATH: dir + ":/usr/bin:/bin", HOME: f.home}
}

func (f *fakes) mode(t *testing.T, tool, mode string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.home, "mode", tool), []byte(mode), 0o600))
}

func (f *fakes) calls(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.home, "calls.log"))
	return string(b)
}

func (f *fakes) childPID(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.home, "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func (f *fakes) opts(extra ...tunnel.Option) []tunnel.Option {
	return append([]tunnel.Option{tunnel.WithRunner(f.runner), tunnel.WithTiming(fastTiming)}, extra...)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// echo sends a line through the tunnel's local address and reads it back.
func echo(t *testing.T, addr string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := c.Read(buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo got %q, %v", buf, err)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func eventually(t *testing.T, what string, within time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func asErr(t *testing.T, err error) *errs.Error {
	t.Helper()
	e, ok := errs.As(err)
	if !ok {
		t.Fatalf("want a coded error, got %v", err)
	}
	return e
}

func stepNames(steps []tunnel.Step) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Name)
	}
	return out
}
