// Package ai_test tests the AI layer with fake provider servers and a real SQLite database.
package ai_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/sqlite"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"
)

// fakeProvider answers each call from a script. A step returns the events of
// one model call and may look at the request it received.
type fakeProvider struct {
	mu    sync.Mutex
	steps []func(req ai.ChatRequest) []ai.Event
	reqs  []ai.ChatRequest
}

func (f *fakeProvider) ListModels(context.Context) ([]ai.Model, error) {
	return []ai.Model{{ID: "fake-1"}}, nil
}

func (f *fakeProvider) Stream(ctx context.Context, req ai.ChatRequest) (<-chan ai.Event, error) {
	f.mu.Lock()
	n := len(f.reqs)
	f.reqs = append(f.reqs, req)
	var step func(ai.ChatRequest) []ai.Event
	if n < len(f.steps) {
		step = f.steps[n]
	} else if len(f.steps) > 0 {
		step = f.steps[len(f.steps)-1] // the last step repeats
	}
	f.mu.Unlock()
	ch := make(chan ai.Event, 16)
	go func() {
		defer close(ch)
		if step == nil {
			ch <- ai.DoneEvent{Stop: ai.StopEnd}
			return
		}
		evs := make(chan []ai.Event, 1)
		go func() { evs <- step(req) }()
		select {
		case list := <-evs:
			for _, ev := range list {
				select {
				case ch <- ev:
				case <-ctx.Done():
					return
				}
			}
		case <-ctx.Done(): // like a real provider: a cancelled call ends the stream
		}
	}()
	return ch, nil
}

func (f *fakeProvider) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeProvider) request(i int) ai.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[i]
}

func say(text string) func(ai.ChatRequest) []ai.Event {
	return func(ai.ChatRequest) []ai.Event {
		return []ai.Event{ai.TextEvent{Text: text}, ai.DoneEvent{Stop: ai.StopEnd, Usage: ai.Usage{InputTokens: 100, OutputTokens: 20}, Content: []ai.Block{ai.TextBlock{Text: text}}}}
	}
}

func callTool(id, name, input string) func(ai.ChatRequest) []ai.Event {
	return func(ai.ChatRequest) []ai.Event {
		call := ai.ToolUseBlock{ID: id, Name: name, Input: json.RawMessage(input)}
		return []ai.Event{ai.ToolCallEvent{Call: call}, ai.DoneEvent{Stop: ai.StopToolUse, Usage: ai.Usage{InputTokens: 1000, OutputTokens: 50}, Content: []ai.Block{call}}}
	}
}

// world is a full stack on a real SQLite file: store, connections, query, schema, approvals and the AI service.
type world struct {
	t         *testing.T
	ctx       context.Context
	db        *store.DB
	secrets   *secret.Memory
	conns     *conn.Service
	q         *query.Service
	approvals *approval.Service
	svc       *ai.Service
	dbPath    string
	connID    domain.ConnectionID
	provider  ai.ProviderConfig
}

type worldOpts struct {
	fake     *fakeProvider
	policy   guard.AgentPolicy
	approver ai.Approver
	mode     domain.AccessMode
	limits   ai.AgentLimits
	sample   bool
	// realApprover wires the real approval service (polled every 10 ms) as the approver.
	realApprover bool
}

func newWorld(t *testing.T, o worldOpts) *world {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := driver.NewRegistry()
	reg.Register(sqlite.Type, sqlite.Driver{})
	ids := domain.UUIDv7{}
	secrets := secret.NewMemory()
	conns := conn.New(db.Connections(), secrets, reg, ids, time.Now)
	q := query.New(conns, db.History(), ids, time.Now)
	appr := approval.New(db.Approvals(), ids, time.Now)

	path := sampleDB(t)
	mode := o.mode
	if mode == "" {
		mode = domain.ModeAsk
	}
	c, err := conns.Save(ctx, conn.SaveInput{Connection: domain.Connection{
		Name: "shop", TypeID: "sqlite", Database: path, Mode: mode, Environment: "dev", TLS: domain.TLSDisable,
	}})
	if err != nil {
		t.Fatal(err)
	}
	policy := o.policy
	if policy == "" {
		policy = guard.PolicyRead
	}
	if o.realApprover {
		o.approver = ai.NewApprover(appr, 10*time.Millisecond)
	}
	d := ai.Deps{
		Repo: db.AI(), Secrets: secrets, Schema: schema.New(conns), Runner: q, Conns: conns,
		Policies: ai.FixedPolicy(policy), Approver: o.approver, IDs: ids, Now: time.Now, Limits: o.limits,
	}
	if o.fake != nil {
		d.Factory = func(ai.ProviderConfig, domain.Secret) (ai.Provider, error) { return o.fake, nil }
	}
	svc := ai.New(d)
	w := &world{t: t, ctx: ctx, db: db, secrets: secrets, conns: conns, q: q, approvals: appr, svc: svc, dbPath: path, connID: c.ID}
	w.provider, err = svc.SaveProvider(ctx, ai.SaveProviderInput{ //nolint:gosec // fake key in a test
		Config: ai.ProviderConfig{Name: "fake", Kind: ai.KindAnthropic, DefaultModel: "claude-opus-5-5"},
		APIKey: "sk-ant-test-key-0123456789",
	})
	if err != nil {
		t.Fatal(err)
	}
	if o.sample {
		if err := svc.SetContextPolicy(ctx, c.ID, ai.ContextPolicy{AllowSampleRows: true}); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// sampleDB creates the eval shop database from testdata and returns its path.
func sampleDB(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "ai-eval", "sample.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "shop.db")
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	return path
}

// sql runs a statement on the sample database directly, outside every guard (for test setup and checks).
func (w *world) sql(q string, args ...any) *sql.Rows {
	w.t.Helper()
	u := url.URL{Scheme: "file", Path: w.dbPath}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = db.Close() })
	rows, err := db.Query(q, args...)
	if err != nil {
		w.t.Fatal(err)
	}
	return rows
}

func (w *world) count(q string) int {
	w.t.Helper()
	rows := w.sql(q)
	defer func() { _ = rows.Close() }()
	var n int
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			w.t.Fatal(err)
		}
	}
	return n
}

func (w *world) ask(req ai.SendRequest) (ai.SendResult, []ai.Update) {
	w.t.Helper()
	var mu sync.Mutex
	var ups []ai.Update
	if req.ProviderID == "" {
		req.ProviderID = w.provider.ID
	}
	res, err := w.svc.Ask(w.ctx, req, func(u ai.Update) { mu.Lock(); ups = append(ups, u); mu.Unlock() })
	if err != nil {
		w.t.Fatalf("ask: %v", err)
	}
	return res, ups
}

// sseServer serves a fixed response and records the requests it got.
type sseServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
	heads  []http.Header
	urls   []string
}

func newServer(t *testing.T, handler func(n int, w http.ResponseWriter, r *http.Request)) *sseServer {
	t.Helper()
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		s.mu.Lock()
		n := len(s.bodies)
		s.bodies = append(s.bodies, sb.String())
		s.heads = append(s.heads, r.Header.Clone())
		s.urls = append(s.urls, r.URL.String())
		s.mu.Unlock()
		handler(n, w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *sseServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func (s *sseServer) body(i int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[i]
}

func (s *sseServer) head(i int) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heads[i]
}

func (s *sseServer) url(i int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.urls[i]
}

func sseHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
}

func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func writeSSE(w http.ResponseWriter, event, data string) {
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	flush(w)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"api_error","message":%q}}`, msg)
}

func collect(t *testing.T, p ai.Provider, req ai.ChatRequest) (ai.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ch, err := p.Stream(ctx, req)
	if err != nil {
		return ai.Result{}, err
	}
	return ai.Collect(ch, nil)
}

func provider(t *testing.T, cfg ai.ProviderConfig, key string) ai.Provider {
	t.Helper()
	p, err := ai.NewProvider(cfg, domain.Secret(key))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// exec runs a statement directly on the sample database, bypassing every guard (test setup only).
func (w *world) exec(q string) {
	w.t.Helper()
	u := url.URL{Scheme: "file", Path: w.dbPath}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(q); err != nil {
		w.t.Fatal(err)
	}
}

// toolResults returns the tool results in the last message of request i.
func toolResults(f *fakeProvider, i int) []ai.ToolResultBlock {
	msgs := f.request(i).Messages
	var out []ai.ToolResultBlock
	for _, b := range msgs[len(msgs)-1].Blocks {
		if r, ok := b.(ai.ToolResultBlock); ok {
			out = append(out, r)
		}
	}
	return out
}

// recordingApprover records requests and answers with a fixed state.
type recordingApprover struct {
	mu       sync.Mutex
	requests []ai.ApprovalRequest
	consumed int
	answer   ai.ApprovalState
	block    bool
}

func (a *recordingApprover) Request(_ context.Context, r ai.ApprovalRequest) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r)
	return fmt.Sprintf("act-%d", len(a.requests)), nil
}

func (a *recordingApprover) Wait(ctx context.Context, _ string) (ai.ApprovalState, error) {
	if a.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return a.answer, nil
}

func (a *recordingApprover) Consume(context.Context, string, domain.ConnectionID, string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.consumed++
	return nil
}

func (a *recordingApprover) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.requests)
}
