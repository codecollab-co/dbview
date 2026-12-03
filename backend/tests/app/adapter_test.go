// Package app_test drives the real end-to-end adapter (a subprocess built with -tags e2e) over
// HTTP and server-sent events, exactly as the browser tests do. Database tests need
// DBVIEW_TEST_PG (see `make test-pg`); the rest use SQLite files.
package app_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

var (
	adapterBin string
	buildFlags []string // set by race_test.go
	calledMu   sync.Mutex
	called     = map[string]bool{}
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dbview-app-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	adapterBin = filepath.Join(dir, "dbview-e2e")
	build := exec.Command("go", append(append([]string{"build"}, buildFlags...), "-tags", "e2e", "-o", adapterBin, "github.com/codecollab-co/dbview/cmd/dbview-e2e")...) //nolint:gosec // test builds the adapter
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building the adapter: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// adapter is one running dbview-e2e process.
type adapter struct {
	t    *testing.T
	cmd  *exec.Cmd
	base string
	home string
	done chan struct{}
	log  *syncBuf
}

// syncBuf is a buffer the adapter's stderr copier and the test can use at the same time.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type startOpt func(*[]string)

func withArgs(a ...string) startOpt { return func(s *[]string) { *s = append(*s, a...) } }

// start runs the adapter on a free port. An empty home means a fresh temp folder.
func start(t *testing.T, home string, opts ...startOpt) *adapter {
	t.Helper()
	if home == "" {
		home = t.TempDir()
	}
	args := []string{"-addr", "127.0.0.1:0", "-home", home}
	for _, o := range opts {
		o(&args)
	}
	cmd := exec.Command(adapterBin, args...) //nolint:gosec // test runs the adapter it built
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	a := &adapter{t: t, cmd: cmd, home: home, done: make(chan struct{}), log: &syncBuf{}}
	cmd.Stderr = a.log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait(); close(a.done) }()
	line := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			line <- sc.Text()
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	select {
	case l := <-line:
		var addr string
		if _, err := fmt.Sscanf(l, "dbview-e2e ready http://%s", &addr); err != nil {
			t.Fatalf("unexpected first line %q", l)
		}
		a.base = "http://" + addr
	case <-time.After(20 * time.Second):
		t.Fatalf("adapter did not start:\n%s", a.log)
	}
	t.Cleanup(a.stop)
	return a
}

// stop sends SIGTERM and waits for a clean exit.
func (a *adapter) stop() {
	select {
	case <-a.done:
		return
	default:
	}
	_ = a.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-a.done:
	case <-time.After(10 * time.Second):
		_ = a.cmd.Process.Kill()
		a.t.Errorf("adapter did not stop on SIGTERM:\n%s", a.log)
	}
}

// call posts one RPC. On a contract error it returns the body; resp may be nil.
func (a *adapter) call(method string, req, resp any) *app.ErrorBody {
	a.t.Helper()
	return a.callCtx(context.Background(), method, req, resp)
}

func (a *adapter) callCtx(ctx context.Context, method string, req, resp any) *app.ErrorBody {
	a.t.Helper()
	calledMu.Lock()
	called[method] = true
	calledMu.Unlock()
	body, err := json.Marshal(req)
	if err != nil {
		a.t.Fatal(err)
	}
	r, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/rpc/"+method, bytes.NewReader(body))
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return &app.ErrorBody{Code: errs.Cancelled, Message: err.Error()}
		}
		a.t.Fatalf("%s: %v", method, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		var env struct {
			Error app.ErrorBody `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil || env.Error.Code == "" {
			a.t.Fatalf("%s: status %d, body %s", method, res.StatusCode, raw)
		}
		if env.Error.RequestID == "" {
			a.t.Errorf("%s: error without requestId", method)
		}
		return &env.Error
	}
	if resp != nil {
		if err := json.Unmarshal(raw, resp); err != nil {
			a.t.Fatalf("%s: decoding %s: %v", method, raw, err)
		}
	}
	return nil
}

// must calls and fails the test on a contract error.
func (a *adapter) must(method string, req, resp any) {
	a.t.Helper()
	if e := a.call(method, req, resp); e != nil {
		a.t.Fatalf("%s: %s: %s (%s)", method, e.Code, e.Message, e.Detail)
	}
}

// wantCode calls and requires the contract error code.
func (a *adapter) wantCode(method string, req any, code errs.Code) *app.ErrorBody {
	a.t.Helper()
	e := a.call(method, req, nil)
	if e == nil {
		a.t.Fatalf("%s: want %s, got success", method, code)
	}
	if e.Code != code {
		a.t.Fatalf("%s: want %s, got %s: %s", method, code, e.Code, e.Message)
	}
	return e
}

// event is one server-sent event.
type event struct {
	Name string
	Data json.RawMessage
}

func (e event) into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(e.Data, v); err != nil {
		t.Fatalf("event %s: %v: %s", e.Name, err, e.Data)
	}
}

// stream is an open /events connection that collects events in order.
type stream struct {
	t      *testing.T
	mu     sync.Mutex
	events []event
	change chan struct{}
	cancel context.CancelFunc
}

// subscribe opens /events and returns once the server says it is subscribed.
func (a *adapter) subscribe(names ...string) *stream {
	a.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	url := a.base + "/events"
	if len(names) > 0 {
		url += "?names=" + strings.Join(names, ",")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		a.t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		a.t.Fatalf("content type %q", ct)
	}
	s := &stream{t: a.t, change: make(chan struct{}, 1), cancel: cancel}
	ready := make(chan struct{})
	go func() {
		defer func() { _ = res.Body.Close() }()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		var cur event
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == ": ready":
				close(ready)
			case strings.HasPrefix(line, "event: "):
				cur.Name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.Data = json.RawMessage(strings.TrimPrefix(line, "data: "))
			case line == "" && cur.Name != "":
				s.mu.Lock()
				s.events = append(s.events, cur)
				s.mu.Unlock()
				select {
				case s.change <- struct{}{}:
				default:
				}
				cur = event{}
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		a.t.Fatal("no ': ready' from /events")
	}
	a.t.Cleanup(cancel)
	return s
}

// all returns a copy of what arrived so far.
func (s *stream) all() []event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]event(nil), s.events...)
}

// forExecution returns the names of the events of one execution, in order.
func (s *stream) forExecution(id string) []string {
	var out []string
	for _, e := range s.all() {
		var h struct {
			ExecutionID string `json:"executionId"`
		}
		_ = json.Unmarshal(e.Data, &h)
		if h.ExecutionID == id {
			out = append(out, e.Name)
		}
	}
	return out
}

// waitFor blocks until pred accepts an event (checked against everything seen so far) or times out.
func (s *stream) waitFor(timeout time.Duration, what string, pred func(event) bool) event {
	s.t.Helper()
	deadline := time.After(timeout)
	seen := 0
	for {
		evs := s.all()
		for ; seen < len(evs); seen++ {
			if pred(evs[seen]) {
				return evs[seen]
			}
		}
		select {
		case <-s.change:
		case <-deadline:
			s.t.Fatalf("timed out waiting for %s; saw %d events: %s", what, len(evs), s.names())
		}
	}
}

// waitTerminal waits for query.done or query.failed of an execution.
func (s *stream) waitTerminal(id string, timeout time.Duration) event {
	s.t.Helper()
	return s.waitFor(timeout, "end of "+id, func(e event) bool {
		if e.Name != app.EventQueryDone && e.Name != app.EventQueryFailed {
			return false
		}
		var h struct {
			ExecutionID string `json:"executionId"`
		}
		_ = json.Unmarshal(e.Data, &h)
		return h.ExecutionID == id
	})
}

// getExec reads an execution's state.
func (a *adapter) getExec(id domain.ExecutionID) execInfo {
	a.t.Helper()
	var info execInfo
	a.must("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: id}, &info)
	return info
}

func terminal(status string) bool {
	return status == app.StatusDone || status == app.StatusFailed || status == app.StatusCancelled
}

// waitDone polls until the execution ended.
func (a *adapter) waitDone(id domain.ExecutionID) execInfo {
	a.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if info := a.getExec(id); terminal(info.Status) {
			return info
		}
	}
	a.t.Fatalf("execution %s did not end", id)
	return execInfo{}
}

// waitRows polls until the first rows exist (the cursor may stay open).
func (a *adapter) waitRows(id domain.ExecutionID) execInfo {
	a.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if info := a.getExec(id); info.RowsBuffered > 0 || terminal(info.Status) {
			return info
		}
	}
	a.t.Fatalf("execution %s produced no rows", id)
	return execInfo{}
}

// execute starts a script and returns its executions.
func (a *adapter) execute(req api.ExecuteRequest) []execInfo {
	a.t.Helper()
	var r executeResp
	a.must("QueryService.Execute", req, &r)
	return r.Executions
}

// runOne runs one statement to its end and returns up to 5000 rows (JSON scalars).
func (a *adapter) runOne(t *testing.T, sid domain.SessionID, sql string) [][]any {
	t.Helper()
	ex := a.execute(api.ExecuteRequest{SessionID: sid, SQL: sql})
	if len(ex) != 1 {
		t.Fatalf("want one statement, got %d", len(ex))
	}
	if info := a.waitDone(ex[0].ExecutionID); info.Status != app.StatusDone {
		t.Fatalf("%s ended %s: %+v", sql, info.Status, info.Error)
	}
	var p struct {
		Rows [][]any `json:"rows"`
	}
	a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 0, Count: 5000}, &p)
	return p.Rows
}

func httpPost(url string) (int, error) {
	res, err := http.Post(url, "application/json", nil) //nolint:gosec // test URL points at the local adapter
	if err != nil {
		return 0, err
	}
	_ = res.Body.Close()
	return res.StatusCode, nil
}

// The wire types the server marshals but the UI (not Go) reads: cells have no Go decoder, so the tests keep
// their own shapes. They double as a check that the JSON has the documented field names.
type column struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	TypeName string `json:"typeName"`
	Kind     string `json:"kind"`
}

type execInfo struct {
	ExecutionID       domain.ExecutionID `json:"executionId"`
	SessionID         domain.SessionID   `json:"sessionId"`
	StatementIndex    int                `json:"statementIndex"`
	StatementCount    int                `json:"statementCount"`
	SQL               string             `json:"sql"`
	Kind              string             `json:"kind"`
	Mode              string             `json:"mode"`
	PageSize          int                `json:"pageSize"`
	Status            string             `json:"status"`
	Columns           []column           `json:"columns"`
	RowsBuffered      int                `json:"rowsBuffered"`
	HasMore           bool               `json:"hasMore"`
	ForwardOnly       bool               `json:"forwardOnly"`
	FirstAvailableRow int                `json:"firstAvailableRow"`
	RowCount          *int               `json:"rowCount"`
	RowsAffected      *int64             `json:"rowsAffected"`
	DurationMs        *int64             `json:"durationMs"`
	Error             *app.ErrorBody     `json:"error"`
}

type pageT struct {
	ExecutionID  domain.ExecutionID  `json:"executionId"`
	FirstRow     int                 `json:"firstRow"`
	Rows         [][]any             `json:"rows"`
	Truncated    []app.TruncatedCell `json:"truncated"`
	HasMore      bool                `json:"hasMore"`
	ForwardOnly  bool                `json:"forwardOnly"`
	RowsBuffered int                 `json:"rowsBuffered"`
	Page         *int                `json:"page"`
}

type rowsEvent struct {
	ExecutionID domain.ExecutionID  `json:"executionId"`
	FirstRow    int                 `json:"firstRow"`
	Rows        [][]any             `json:"rows"`
	Truncated   []app.TruncatedCell `json:"truncated"`
	HasMore     bool                `json:"hasMore"`
}

type colsEvent struct {
	ExecutionID domain.ExecutionID `json:"executionId"`
	Columns     []column           `json:"columns"`
}

type executeResp struct {
	Executions []execInfo `json:"executions"`
}

func (s *stream) names() string {
	var n []string
	for _, e := range s.all() {
		n = append(n, e.Name)
	}
	return strings.Join(n, ",")
}
