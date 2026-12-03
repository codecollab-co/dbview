package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
)

// maxRequestBytes bounds one request; the CLI reads SQL files up to 10 MB.
const maxRequestBytes = 32 << 20

// MCPInfo says whether the runtime serves the MCP endpoint.
type MCPInfo struct {
	Serving bool   `json:"serving"`
	Address string `json:"address,omitempty"`
}

// Status is what `runtime status` shows.
type Status struct {
	PID             int       `json:"pid"`
	Version         string    `json:"version"`
	ContractVersion int       `json:"contractVersion"`
	StartedAt       time.Time `json:"startedAt"`
	Socket          string    `json:"socket"`
	MCP             MCPInfo   `json:"mcp"`
}

// Handler serves one socket method. params is the raw JSON the client sent.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Options configure a Server.
type Options struct {
	Socket  string
	Core    Core
	Tokens  Tokens
	Version string
	// IdleTimeout stops the runtime after this long without a call; zero means never.
	IdleTimeout time.Duration
	// Busy reports work that keeps the runtime useful without socket calls (a serving MCP endpoint).
	Busy func() bool
	// ContractVersion is what Status reports; zero means the current contract.
	ContractVersion int
	// MCP describes the MCP endpoint for status; nil means none.
	MCP func() MCPInfo
}

// Server is the control socket. Create it with NewServer and run it with Run.
type Server struct {
	opts     Options
	handlers map[string]Handler
	started  time.Time
	tokenSum [32]byte // SHA-256 of the token; compared in constant time
	active   atomic.Int64
	inFlight atomic.Int64
	stop     chan struct{}
	stopOnce sync.Once
}

// NewServer registers the Core methods and the runtime's own.
func NewServer(o Options) *Server {
	s := &Server{opts: o, handlers: map[string]Handler{}, stop: make(chan struct{})}
	registerCore(s, o.Core)
	s.Handle("runtime.status", func(context.Context, json.RawMessage) (any, error) { return s.status(), nil })
	s.Handle("runtime.shutdown", func(context.Context, json.RawMessage) (any, error) {
		s.stopOnce.Do(func() { close(s.stop) })
		return struct{}{}, nil
	})
	return s
}

// Handle adds a method. It must be called before Run.
func (s *Server) Handle(method string, h Handler) { s.handlers[method] = h }

func (s *Server) status() Status {
	st := Status{PID: os.Getpid(), Version: s.opts.Version, ContractVersion: contract.Version, StartedAt: s.started, Socket: s.opts.Socket}
	if s.opts.ContractVersion != 0 {
		st.ContractVersion = s.opts.ContractVersion
	}
	if s.opts.MCP != nil {
		st.MCP = s.opts.MCP()
	}
	return st
}

// Run listens on the socket until ctx ends, the client calls runtime.shutdown,
// or the idle timeout passes. It makes a fresh token on each start.
func (s *Server) Run(ctx context.Context) error {
	ln, err := listenPrivate(s.opts.Socket)
	if err != nil {
		return err
	}
	token, err := newToken()
	if err != nil {
		_ = ln.Close()
		return err
	}
	ref := TokenRef(s.opts.Socket)
	if err := s.opts.Tokens.Set(ref, token); err != nil {
		_ = ln.Close()
		return errs.Wrap(errs.SecretUnavailable, "Could not store the runtime token.", err).
			WithHint("Check that the system keychain is unlocked and DBView may use it.")
	}
	defer func() { _ = s.opts.Tokens.Delete(ref) }()
	s.tokenSum = sha256.Sum256([]byte(token.Reveal()))
	s.started = time.Now().UTC()
	s.active.Store(time.Now().UnixNano())

	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	idle := time.NewTicker(time.Second)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return shutdown(srv)
		case <-s.stop:
			return shutdown(srv)
		case err := <-served:
			return errs.Wrap(errs.Internal, "The runtime socket stopped.", err)
		case <-idle.C:
			if s.opts.IdleTimeout > 0 && s.inFlight.Load() == 0 && (s.opts.Busy == nil || !s.opts.Busy()) &&
				time.Since(time.Unix(0, s.active.Load())) > s.opts.IdleTimeout {
				return shutdown(srv)
			}
		}
	}
}

func shutdown(srv *http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close() // a call that will not finish must not keep the runtime alive
	}
	return nil
}

// listenPrivate creates the socket inside a private folder, owner-only. A
// socket left behind by a dead runtime is removed; a live one is an error.
func listenPrivate(path string) (net.Listener, error) {
	if err := checkSocketPath(path); err != nil {
		return nil, err
	}
	dir := pathDir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not create the runtime folder.", err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not read the runtime folder.", err)
	}
	if err := requirePrivate(fi, currentUID(), "runtime folder"); err != nil {
		if chErr := os.Chmod(dir, 0o700); chErr != nil { //nolint:gosec // a folder needs the execute bit; 0700 is owner-only // a folder of ours that was loosened is tightened
			return nil, err
		}
		if fi, err = os.Stat(dir); err != nil {
			return nil, errs.Wrap(errs.Internal, "Could not read the runtime folder.", err)
		}
		if err := requirePrivate(fi, currentUID(), "runtime folder"); err != nil {
			return nil, err
		}
	}

	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, errs.New(errs.Conflict, "Something that is not a socket is in the way of the runtime socket.").WithDetail(path)
		}
		c, derr := net.DialTimeout("unix", path, time.Second)
		if derr == nil {
			_ = c.Close()
			return nil, errs.New(errs.Conflict, "The DBView runtime is already running.").WithHint("Run `dbview runtime status`.")
		}
		if !isRefused(derr) {
			return nil, errs.Wrap(errs.Internal, "Could not check the old runtime socket.", derr)
		}
		if err := os.Remove(path); err != nil { // stale: nobody listens
			return nil, errs.Wrap(errs.Internal, "Could not remove the stale runtime socket.", err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not open the runtime socket.", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, errs.Wrap(errs.Internal, "Could not make the runtime socket private.", err)
	}
	return ln, nil
}

func pathDir(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[:i]
	}
	return "."
}

type request struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// ServeHTTP is the whole protocol: POST /v1/call with a bearer token and
// {"method", "params"}; the answer is an envelope with a result or an error.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		reply(w, http.StatusUnauthorized, envelope{Error: toWireError(errs.New(errs.PermissionDenied, "The runtime token is wrong or missing."))})
		return
	}
	if r.URL.Path != "/v1/call" || r.Method != http.MethodPost {
		reply(w, http.StatusNotFound, envelope{Error: toWireError(errs.New(errs.NotFound, "Unknown runtime endpoint."))})
		return
	}
	s.active.Store(time.Now().UnixNano())
	s.inFlight.Add(1)
	defer func() { s.inFlight.Add(-1); s.active.Store(time.Now().UnixNano()) }()

	var req request
	body := http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := decodeStrict(body, &req); err != nil {
		reply(w, http.StatusBadRequest, envelope{Error: toWireError(err)})
		return
	}
	h, ok := s.handlers[req.Method]
	if !ok {
		reply(w, http.StatusOK, envelope{Error: toWireError(errs.Newf(errs.NotSupported, "The runtime has no method %q.", req.Method).
			WithHint("The runtime may be older than this CLI; restart it with `dbview runtime stop` and `start`."))})
		return
	}
	res, err := h(r.Context(), req.Params)
	env := envelope{OK: err == nil}
	if res != nil {
		raw, mErr := json.Marshal(res)
		if mErr != nil {
			reply(w, http.StatusOK, envelope{Error: toWireError(errs.Wrap(errs.Internal, "Could not encode the answer.", mErr))})
			return
		}
		env.Result = raw
	}
	if err != nil {
		env.Error = toWireError(err)
	}
	reply(w, http.StatusOK, env)
}

func (s *Server) authorized(r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	sum := sha256.Sum256([]byte(tok))
	return subtle.ConstantTimeCompare(sum[:], s.tokenSum[:]) == 1
}

func reply(w http.ResponseWriter, code int, env envelope) {
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(env) // envelope holds only encodable values
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}

// decodeStrict reads one JSON value and rejects unknown fields and trailing data.
func decodeStrict(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errs.Wrap(errs.InvalidArgument, "The request is not valid: "+err.Error(), err)
	}
	if dec.More() {
		return errs.New(errs.InvalidArgument, "The request has data after the JSON value.")
	}
	return nil
}

func decodeParams(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	return decodeStrict(bytes.NewReader(raw), v)
}

// method adapts a typed function to a Handler.
func method[P, R any](fn func(ctx context.Context, p P) (R, error)) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p P
		if err := decodeParams(raw, &p); err != nil {
			return nil, err
		}
		return fn(ctx, p)
	}
}

type (
	refParams struct {
		Ref      string `json:"ref"`
		Database string `json:"database,omitempty"`
		Schema   string `json:"schema,omitempty"`
		Kind     string `json:"kind,omitempty"`
		Name     string `json:"name,omitempty"`
	}
	searchParams struct {
		Ref      string              `json:"ref"`
		Database string              `json:"database,omitempty"`
		Schema   string              `json:"schema,omitempty"`
		Text     string              `json:"text"`
		Kinds    []domain.ObjectKind `json:"kinds,omitempty"`
		Columns  bool                `json:"columns,omitempty"`
		Limit    int                 `json:"limit,omitempty"`
	}
	historyParams struct {
		Connection string `json:"connection,omitempty"`
		Limit      int    `json:"limit,omitempty"`
	}
	none struct{}
)

func registerCore(s *Server, c Core) {
	h := s.Handle
	h("types", method(func(ctx context.Context, _ none) (any, error) { return c.Types(ctx) }))
	h("connections.list", method(func(ctx context.Context, _ none) (any, error) { return c.ListConnections(ctx) }))
	h("connections.resolve", method(func(ctx context.Context, p refParams) (any, error) { return c.ResolveConnection(ctx, p.Ref) }))
	h("connections.save", method(func(ctx context.Context, p saveParams) (any, error) { return c.SaveConnection(ctx, p.input()) }))
	h("connections.delete", method(func(ctx context.Context, p struct {
		ID domain.ConnectionID `json:"id"`
	}) (any, error) {
		return struct{}{}, c.DeleteConnection(ctx, p.ID)
	}))
	h("connections.test", method(func(ctx context.Context, p struct {
		Connection domain.Connection `json:"connection"`
	}) (any, error) {
		rep, err := c.TestConnection(ctx, p.Connection)
		return toWireReport(rep), err
	}))
	h("schema.databases", method(func(ctx context.Context, p refParams) (any, error) { return c.Databases(ctx, p.Ref) }))
	h("schema.schemas", method(func(ctx context.Context, p refParams) (any, error) { return c.Schemas(ctx, p.Ref, p.Database) }))
	h("schema.objects", method(func(ctx context.Context, p refParams) (any, error) {
		return c.Objects(ctx, p.Ref, p.Database, p.Schema, domain.ObjectKind(p.Kind))
	}))
	h("schema.table", method(func(ctx context.Context, p refParams) (any, error) {
		return c.Table(ctx, p.Ref, p.Database, p.Schema, p.Name)
	}))
	h("schema.ddl", method(func(ctx context.Context, p struct {
		Ref      string           `json:"ref"`
		Database string           `json:"database"`
		Object   domain.ObjectRef `json:"object"`
	}) (any, error) {
		return c.DDL(ctx, p.Ref, p.Database, p.Object)
	}))
	h("schema.search", method(func(ctx context.Context, p searchParams) (any, error) {
		return c.Search(ctx, p.Ref, schema.SearchQuery{Database: p.Database, Schema: p.Schema, Text: p.Text, Kinds: p.Kinds, Columns: p.Columns, Limit: p.Limit})
	}))
	h("query.run", method(func(ctx context.Context, p query.RunRequest) (any, error) {
		// A socket client is the CLI. It cannot claim to be the UI, a task or an agent with a better policy.
		p.Caller = guard.Caller{Type: guard.CallerCLI}
		res, err := c.Run(ctx, p)
		return toWireRun(res), err
	}))
	h("query.history", method(func(ctx context.Context, p historyParams) (any, error) { return c.History(ctx, p.Connection, p.Limit) }))
}
