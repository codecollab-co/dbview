package mcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Path is where the HTTP endpoint answers.
const Path = "/mcp"

// TokenRef names the keychain entry of the HTTP endpoint's bearer token for the data folder at home.
func TokenRef(home string) string {
	sum := sha256.Sum256([]byte(home))
	return "mcp/" + hex.EncodeToString(sum[:6])
}

// ServeIO serves one client over a reader and a writer (standard input and
// output for `mcp serve --stdio`) until it hangs up.
func ServeIO(ctx context.Context, srv *sdk.Server, r io.Reader, w io.Writer) error {
	return srv.Run(ctx, &sdk.IOTransport{Reader: io.NopCloser(r), Writer: nopWriteCloser{w}})
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// Handler serves streamable HTTP at Path behind a bearer token. Bind it to a
// loopback address or an owner-only socket: the token alone is not the boundary.
func Handler(srv *sdk.Server, token domain.Secret) http.Handler {
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	want := sha256.Sum256([]byte(token.Reveal()))
	mux := http.NewServeMux()
	mux.HandleFunc(Path, func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(got))
		if !ok || token.Empty() || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	return mux
}

// ListenLoopback listens on 127.0.0.1. Port 0 picks a free port.
func ListenLoopback(port int) (net.Listener, error) {
	return listenLoopback(net.JoinHostPort("127.0.0.1", itoa(port)))
}

// ListenAddr listens on addr, which must name a loopback address.
func ListenAddr(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "The address must look like 127.0.0.1:8765.", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errs.New(errs.InvalidArgument, "The MCP endpoint only listens on a loopback address.").
			WithHint("Use 127.0.0.1, ::1 or localhost.")
	}
	return listenLoopback(addr)
}

func listenLoopback(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, errs.Wrap(errs.ConnFailed, "Could not listen on "+addr+".", err).WithHint("The port may be in use.")
	}
	return ln, nil
}

// ListenSocket listens on a Unix socket that only the owner can open.
func ListenSocket(path string) (net.Listener, error) {
	if _, err := os.Lstat(path); err == nil {
		return nil, errs.New(errs.Conflict, "Something already exists at that socket path.").WithDetail(path).
			WithHint("Remove the old socket file if no server uses it.")
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, errs.Wrap(errs.ConnFailed, "Could not listen on the socket.", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, errs.Wrap(errs.Internal, "Could not make the socket private.", err)
	}
	return ln, nil
}

// Serve runs h on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	hs := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if hs.Shutdown(sctx) != nil {
			_ = hs.Close()
		}
		return nil
	case err := <-done:
		return err
	}
}

// Settings are the saved state of the HTTP endpoint.
type Settings struct {
	Enabled bool
	Port    int
	Token   domain.Secret
}

// Host runs the HTTP endpoint inside a long-lived process (the runtime or the
// app) and follows the saved settings each time Reload is called.
type Host struct {
	srv  *sdk.Server
	load func(context.Context) (Settings, error)

	mu      sync.Mutex
	cur     Settings
	cancel  context.CancelFunc
	stopped chan struct{}
	addr    string
}

// NewHost returns a Host that is off until Reload finds the endpoint enabled.
func NewHost(srv *sdk.Server, load func(context.Context) (Settings, error)) *Host {
	return &Host{srv: srv, load: load}
}

// Reload starts, restarts or stops the endpoint to match the settings.
func (h *Host) Reload(ctx context.Context) error {
	s, err := h.load(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil && s == h.cur {
		return nil
	}
	h.stopLocked()
	if !s.Enabled {
		return nil
	}
	if s.Token.Empty() {
		return errs.New(errs.SecretUnavailable, "The MCP endpoint has no token.").WithHint("Run `dbview mcp enable`.")
	}
	ln, err := ListenLoopback(s.Port)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = Serve(runCtx, ln, Handler(h.srv, s.Token)) }()
	h.cur, h.cancel, h.stopped, h.addr = s, cancel, stopped, ln.Addr().String()
	return nil
}

// Restart stops the endpoint and starts it again from the saved settings, even when they did not change.
func (h *Host) Restart(ctx context.Context) error {
	h.mu.Lock()
	h.stopLocked()
	h.mu.Unlock()
	return h.Reload(ctx)
}

func (h *Host) stopLocked() {
	if h.cancel != nil {
		h.cancel()
		<-h.stopped
		h.cancel, h.addr = nil, ""
	}
}

// Close stops the endpoint.
func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopLocked()
}

// Serving reports whether the endpoint is up and where.
func (h *Host) Serving() (bool, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cancel != nil, h.addr
}
