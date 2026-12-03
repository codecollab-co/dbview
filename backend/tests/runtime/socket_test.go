package runtime_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/runtime"
)

func TestDialWithoutRuntimeIsNotRunning(t *testing.T) {
	r := newRig(t)
	if _, err := runtime.Dial(context.Background(), r.dialOptions()); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatalf("Dial with no socket = %v, want ErrNotRunning", err)
	}
}

func TestSocketIsOwnerOnlyAndStatusWorks(t *testing.T) {
	r := newRig(t)
	c, _ := r.start(t, 0)
	fi, err := os.Stat(r.socket())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, want 0600", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(r.socket()))
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode = %v, want 0700", di.Mode().Perm())
	}
	st, err := c.Status(context.Background())
	if err != nil || st.PID != os.Getpid() || st.Version != "test" || st.ContractVersion != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func TestWrongTokenIsRefused(t *testing.T) {
	r := newRig(t)
	r.start(t, 0)
	if err := r.tokens.Set(runtime.TokenRef(r.socket()), "not-the-token"); err != nil {
		t.Fatal(err)
	}
	_, err := runtime.Dial(context.Background(), r.dialOptions())
	if errs.CodeOf(err) != errs.PermissionDenied {
		t.Fatalf("Dial with a wrong token = %v, want PERMISSION_DENIED", err)
	}
}

func TestNoTokenIsRefusedWithHTTP401(t *testing.T) {
	r := newRig(t)
	r.start(t, 0)
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", r.socket())
	}}}
	for _, auth := range []string{"", "Bearer ", "Bearer nope", "Basic abc"} {
		req, _ := http.NewRequest(http.MethodPost, "http://runtime/v1/call", strings.NewReader(`{"method":"runtime.status"}`))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Authorization %q gave %d, want 401", auth, resp.StatusCode)
		}
	}
}

// A socket that someone else owns, or that others can open, never receives the token.
func TestTokenIsNotSentToAForeignOrOpenSocket(t *testing.T) {
	r := newRig(t)
	if err := os.MkdirAll(filepath.Dir(r.socket()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", r.socket())
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) })}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	if err := os.Chmod(r.socket(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.tokens.Set(runtime.TokenRef(r.socket()), "secret-token"); err != nil {
		t.Fatal(err)
	}

	other := os.Getuid() + 1
	o := r.dialOptions()
	o.OwnerUID = &other
	if _, err := runtime.Dial(context.Background(), o); errs.CodeOf(err) != errs.PermissionDenied {
		t.Fatalf("Dial to a socket owned by someone else = %v, want PERMISSION_DENIED", err)
	}

	if err := os.Chmod(r.socket(), 0o666); err != nil { //nolint:gosec // the test makes the socket world-accessible on purpose
		t.Fatal(err)
	}
	if _, err := runtime.Dial(context.Background(), r.dialOptions()); errs.CodeOf(err) != errs.PermissionDenied {
		t.Fatalf("Dial to a socket others can open = %v, want PERMISSION_DENIED", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("the foreign socket received %d request(s); the token must never be sent", calls.Load())
	}
}

func TestStaleSocketIsNotRunningAndIsReplacedOnStart(t *testing.T) {
	r := newRig(t)
	if err := os.MkdirAll(filepath.Dir(r.socket()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", r.socket())
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false) // what a crashed runtime leaves behind
	_ = ln.Close()
	if err := os.Chmod(r.socket(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.tokens.Set(runtime.TokenRef(r.socket()), "old-token"); err != nil {
		t.Fatal(err)
	}

	if _, err := runtime.Dial(context.Background(), r.dialOptions()); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatalf("Dial to a stale socket = %v, want ErrNotRunning", err)
	}
	c, _ := r.start(t, 0) // start removes the stale socket and takes its place
	if _, err := c.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStartRefusesALiveRuntimeAndAFileInTheWay(t *testing.T) {
	r := newRig(t)
	r.start(t, 0)
	srv := runtime.NewServer(runtime.Options{Socket: r.socket(), Core: r.local, Tokens: r.tokens})
	if err := srv.Run(context.Background()); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("second runtime = %v, want CONFLICT", err)
	}

	r2 := newRig(t)
	if err := os.MkdirAll(filepath.Dir(r2.socket()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r2.socket(), []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv = runtime.NewServer(runtime.Options{Socket: r2.socket(), Core: r2.local, Tokens: r2.tokens})
	if err := srv.Run(context.Background()); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("start over a regular file = %v, want CONFLICT", err)
	}
	if b, _ := os.ReadFile(r2.socket()); string(b) != "not a socket" {
		t.Fatal("start must not delete a file that is not a socket")
	}
}

func TestLongSocketPathIsRefusedClearly(t *testing.T) {
	r := newRig(t)
	long := filepath.Join(r.home, strings.Repeat("x", 120), "c.sock")
	srv := runtime.NewServer(runtime.Options{Socket: long, Core: r.local, Tokens: r.tokens})
	if err := srv.Run(context.Background()); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("long path = %v, want INVALID_ARGUMENT", err)
	}
}

func TestStopRemovesSocketAndToken(t *testing.T) {
	r := newRig(t)
	_, done := r.start(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runtime.Stop(ctx, r.dialOptions()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
	done <- nil // the cleanup waits on the channel once more
	if _, err := os.Lstat(r.socket()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still there: %v", err)
	}
	if _, err := r.tokens.Get(runtime.TokenRef(r.socket())); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("token still stored: %v", err)
	}
	if err := runtime.Stop(ctx, r.dialOptions()); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatalf("stopping twice = %v, want ErrNotRunning", err)
	}
}

func TestIdleTimeoutStopsTheRuntime(t *testing.T) {
	r := newRig(t)
	_, done := r.start(t, 300*time.Millisecond)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		done <- nil
	case <-time.After(5 * time.Second):
		t.Fatal("the idle runtime did not stop")
	}
}

func TestUnknownMethodAndBadParams(t *testing.T) {
	r := newRig(t)
	c, _ := r.start(t, 0)
	ctx := context.Background()
	if err := c.Call(ctx, "no.such", nil, nil); errs.CodeOf(err) != errs.NotSupported {
		t.Fatalf("unknown method = %v, want NOT_SUPPORTED", err)
	}
	if err := c.Call(ctx, "schema.databases", map[string]any{"ref": "sample", "bogus": 1}, nil); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("unknown param = %v, want INVALID_ARGUMENT", err)
	}
}

func TestIncompatibleRuntimeIsRefusedBeforeAnyCall(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	srv := runtime.NewServer(runtime.Options{Socket: r.socket(), Core: r.local, Tokens: r.tokens, Version: "old", ContractVersion: 99})
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Logf("runtime stopped: %v", err)
		}
	})
	var err error
	for range 200 {
		if _, err = runtime.Dial(ctx, r.dialOptions()); errs.CodeOf(err) == errs.NotSupported {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("Dial to a runtime with another contract = %v, want NOT_SUPPORTED", err)
}
