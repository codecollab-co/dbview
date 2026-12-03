package transfer_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/store"
)

// engineRig is an engine over a real app store, with the fast timings tests need.
type engineRig struct {
	t    *testing.T
	db   *store.DB
	eng  *task.Engine
	path string
}

func newEngine(t *testing.T, path string, opts task.Options) *engineRig {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "app.db")
	}
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if opts.Heartbeat == 0 {
		opts.Heartbeat = 20 * time.Millisecond
	}
	if opts.StaleAfter == 0 {
		opts.StaleAfter = 200 * time.Millisecond
	}
	eng := task.New(db.Tasks(), domain.UUIDv7{}, time.Now, opts)
	return &engineRig{t: t, db: db, eng: eng, path: path}
}

type spec struct {
	N int `json:"n"`
}

func waitState(t *testing.T, e *task.Engine, id domain.TaskID, want task.State) task.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		tk, err := e.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if tk.State == want {
			return tk
		}
		select {
		case <-ctx.Done():
			t.Fatalf("task is %s, want %s", tk.State, want)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestTaskLifecycleProgressLogAndResult(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	var seen []task.State
	var mu sync.Mutex
	r.eng.Observe(listener{state: func(tk task.Task) { mu.Lock(); seen = append(seen, tk.State); mu.Unlock() }})
	r.eng.Register("count", task.RunnerFunc(func(ctx context.Context, h *task.Handle) error {
		var s spec
		if err := h.Spec(&s); err != nil {
			return err
		}
		total := int64(s.N)
		h.SetTotals(&total, nil)
		for i := 1; i <= s.N; i++ {
			h.SetProgress(int64(i), int64(i)*10)
		}
		h.Logf("info", "counted %d", s.N)
		h.AddArtifact("output", "/tmp/x")
		h.SetResult(map[string]int{"n": s.N})
		return nil
	}))
	tk, err := r.eng.Submit(context.Background(), task.NewTask{Kind: "count", Title: "count to 50", Spec: spec{N: 50}})
	if err != nil || tk.State != task.Queued {
		t.Fatalf("%+v %v", tk, err)
	}
	done, err := r.eng.Wait(context.Background(), tk.ID)
	if err != nil || done.State != task.Succeeded {
		t.Fatalf("%+v %v", done, err)
	}
	if done.Progress.Rows != 50 || done.Progress.Bytes != 500 || done.Progress.Percent == nil || *done.Progress.Percent != 100 {
		t.Errorf("progress: %+v", done.Progress)
	}
	if len(done.Artifacts) != 1 || string(done.Result) != `{"n":50}` || done.StartedAt == nil || done.FinishedAt == nil || done.Resumable {
		t.Errorf("task: %+v", done)
	}
	lines, err := r.eng.Log(context.Background(), tk.ID, 0, 100)
	if err != nil || len(lines) < 2 || lines[0].Line != "counted 50" || lines[len(lines)-1].Line != "Finished." {
		t.Errorf("log: %+v %v", lines, err)
	}
	if after, _ := r.eng.Log(context.Background(), tk.ID, lines[0].Seq, 100); len(after) != len(lines)-1 {
		t.Errorf("log after a cursor: %+v", after)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 3 || seen[0] != task.Queued || seen[1] != task.Running || seen[len(seen)-1] != task.Succeeded {
		t.Errorf("state events: %v", seen)
	}
}

type listener struct {
	state    func(task.Task)
	progress func(task.Task)
}

func (l listener) TaskState(t task.Task) {
	if l.state != nil {
		l.state(t)
	}
}
func (l listener) TaskProgress(t task.Task) {
	if l.progress != nil {
		l.progress(t)
	}
}
func (listener) TaskLog(domain.TaskID, task.LogLine) {}

// blocker is a runner that works until released and keeps a checkpoint of how far it got.
type blocker struct {
	started chan struct{}
	release chan struct{}
	runs    atomic.Int32
	from    atomic.Int64 // the checkpoint the last run started from
}

func newBlocker() *blocker {
	return &blocker{started: make(chan struct{}, 16), release: make(chan struct{})}
}

func (b *blocker) Run(ctx context.Context, h *task.Handle) error {
	b.runs.Add(1)
	var cp struct{ At int }
	if ok, err := h.Checkpoint(&cp); err != nil {
		return err
	} else if ok {
		b.from.Store(int64(cp.At))
	} else {
		b.from.Store(-1)
	}
	if err := h.SaveCheckpoint(struct{ At int }{cp.At + 10}); err != nil {
		return err
	}
	b.started <- struct{}{}
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestCancelPauseAndResumeFromCheckpoint(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	b := newBlocker()
	r.eng.Register("block", b)
	ctx := context.Background()
	tk, _ := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-b.started
	if err := r.eng.Cancel(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	got := waitState(t, r.eng, tk.ID, task.Cancelled)
	if !got.Resumable || got.FinishedAt == nil {
		t.Errorf("cancelled: %+v", got)
	}
	if _, err := r.eng.Resume(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	<-b.started
	if b.from.Load() != 10 {
		t.Errorf("resumed from checkpoint %d, want 10", b.from.Load())
	}
	if err := r.eng.Pause(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, r.eng, tk.ID, task.Paused)
	if _, err := r.eng.Resume(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	<-b.started
	if b.from.Load() != 20 {
		t.Errorf("resumed from checkpoint %d, want 20", b.from.Load())
	}
	close(b.release)
	waitState(t, r.eng, tk.ID, task.Succeeded)
	if _, err := r.eng.Resume(ctx, tk.ID); errs.CodeOf(err) != errs.Conflict {
		t.Errorf("resuming a finished task: %v", err)
	}
}

func TestConcurrencyLimitQueuesTheRest(t *testing.T) {
	r := newEngine(t, "", task.Options{MaxConcurrent: 2})
	b := newBlocker()
	r.eng.Register("block", b)
	ctx := context.Background()
	var ids []domain.TaskID
	for range 4 {
		tk, err := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tk.ID)
	}
	<-b.started
	<-b.started
	time.Sleep(50 * time.Millisecond)
	running, _ := r.eng.List(ctx, task.Filter{States: []task.State{task.Running}})
	queued, _ := r.eng.List(ctx, task.Filter{States: []task.State{task.Queued}})
	if len(running) != 2 || len(queued) != 2 || b.runs.Load() != 2 {
		t.Fatalf("running %d queued %d runs %d", len(running), len(queued), b.runs.Load())
	}
	// A queued task can be cancelled before it ever runs.
	if err := r.eng.Cancel(ctx, ids[3]); err != nil {
		t.Fatal(err)
	}
	waitState(t, r.eng, ids[3], task.Cancelled)
	close(b.release)
	for _, id := range ids[:3] {
		waitState(t, r.eng, id, task.Succeeded)
	}
	if b.runs.Load() != 3 {
		t.Errorf("the cancelled task ran: %d runs", b.runs.Load())
	}
}

func TestListFiltersAndLimits(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	r.eng.Register("ok", task.RunnerFunc(func(context.Context, *task.Handle) error { return nil }))
	r.eng.Register("bad", task.RunnerFunc(func(context.Context, *task.Handle) error {
		return errs.New(errs.ConstraintViolation, "nope").WithHint("fix it")
	}))
	ctx := context.Background()
	mk := func(kind string, conn domain.ConnectionID) task.Task {
		tk, err := r.eng.Submit(ctx, task.NewTask{Kind: kind, ConnectionID: conn, Spec: spec{}})
		if err != nil {
			t.Fatal(err)
		}
		done, _ := r.eng.Wait(ctx, tk.ID)
		return done
	}
	mk("ok", "c1")
	mk("ok", "c2")
	bad := mk("bad", "c1")
	if bad.State != task.Failed || bad.Error == nil || bad.Error.Code != errs.ConstraintViolation || bad.Error.Hint != "fix it" || !bad.Resumable {
		t.Fatalf("failed task: %+v", bad)
	}
	count := func(f task.Filter) int {
		l, err := r.eng.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	if n := count(task.Filter{}); n != 3 {
		t.Errorf("all: %d", n)
	}
	if n := count(task.Filter{States: []task.State{task.Failed}}); n != 1 {
		t.Errorf("failed: %d", n)
	}
	if n := count(task.Filter{Kind: "ok"}); n != 2 {
		t.Errorf("kind: %d", n)
	}
	if n := count(task.Filter{ConnectionID: "c1"}); n != 2 {
		t.Errorf("connection: %d", n)
	}
	if n := count(task.Filter{Limit: 1}); n != 1 {
		t.Errorf("limit: %d", n)
	}
	if l, _ := r.eng.List(ctx, task.Filter{}); l[0].Kind != "bad" {
		t.Errorf("not newest first: %s", l[0].Kind)
	}
	if _, err := r.eng.List(ctx, task.Filter{States: []task.State{"nonsense"}}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("bad state: %v", err)
	}
	if _, err := r.eng.List(ctx, task.Filter{Limit: 5000}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("bad limit: %v", err)
	}
	if _, err := r.eng.Get(ctx, domain.TaskID(domain.UUIDv7{}.New())); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("missing task: %v", err)
	}
	if err := r.eng.Delete(ctx, bad.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.eng.Delete(ctx, bad.ID); err != nil {
		t.Errorf("deleting twice: %v", err)
	}
	if n := count(task.Filter{}); n != 2 {
		t.Errorf("after delete: %d", n)
	}
}

func TestDeleteRefusesALiveTask(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	b := newBlocker()
	r.eng.Register("block", b)
	ctx := context.Background()
	tk, _ := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-b.started
	if err := r.eng.Delete(ctx, tk.ID); errs.CodeOf(err) != errs.Conflict {
		t.Errorf("delete a running task: %v", err)
	}
	close(b.release)
	waitState(t, r.eng, tk.ID, task.Succeeded)
}

func TestPanicBecomesAFailedTask(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	r.eng.Register("boom", task.RunnerFunc(func(context.Context, *task.Handle) error { panic("oops") }))
	tk, _ := r.eng.Submit(context.Background(), task.NewTask{Kind: "boom", Spec: spec{}})
	done, _ := r.eng.Wait(context.Background(), tk.ID)
	if done.State != task.Failed || done.Error == nil || done.Error.Code != errs.Internal {
		t.Errorf("%+v", done)
	}
}

// A process that dies leaves its task running; another process recovers it as failed and can resume it from the checkpoint.
func TestCrashRecoveryThenResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	a := newEngine(t, path, task.Options{})
	ba := newBlocker()
	a.eng.Register("block", ba)
	ctx := context.Background()
	tk, _ := a.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-ba.started
	a.eng.Abandon() // the "crash": nothing more is written, the row stays running

	b := newEngine(t, path, task.Options{})
	bb := newBlocker()
	b.eng.Register("block", bb)
	got, _ := b.eng.Get(ctx, tk.ID)
	if got.State != task.Running {
		t.Fatalf("right after the crash the row still says %s", got.State) // the heartbeat is still fresh
	}
	time.Sleep(300 * time.Millisecond) // longer than StaleAfter
	got, _ = b.eng.Get(ctx, tk.ID)
	if got.State != task.Failed || got.Error == nil || got.Error.Message != "The app closed while the task was running." || !got.Resumable {
		t.Fatalf("after recovery: %+v", got)
	}
	if _, err := b.eng.Resume(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	<-bb.started
	if bb.from.Load() != 10 {
		t.Errorf("resumed from checkpoint %d, want 10", bb.from.Load())
	}
	close(bb.release)
	waitState(t, b.eng, tk.ID, task.Succeeded)
}

// Another process can ask the engine that runs a task to stop it.
func TestCancelFromAnotherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	a := newEngine(t, path, task.Options{})
	ba := newBlocker()
	a.eng.Register("block", ba)
	ctx := context.Background()
	tk, _ := a.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-ba.started
	b := newEngine(t, path, task.Options{})
	b.eng.Register("block", newBlocker())
	if err := b.eng.Cancel(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, a.eng, tk.ID, task.Cancelled)
}

func TestQuitHook(t *testing.T) {
	r := newEngine(t, "", task.Options{MaxConcurrent: 1})
	b := newBlocker()
	r.eng.Register("block", b)
	ctx := context.Background()
	one, _ := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	two, _ := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-b.started
	active, err := r.eng.Active(ctx)
	if err != nil || len(active) != 2 {
		t.Fatalf("active: %+v %v", active, err)
	}
	if err := r.eng.Quit(ctx, "bogus"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("bad action: %v", err)
	}
	if err := r.eng.Quit(ctx, task.QuitPause); err != nil {
		t.Fatal(err)
	}
	if g, _ := r.eng.Get(ctx, one.ID); g.State != task.Paused {
		t.Errorf("running task after quit: %s", g.State)
	}
	if g, _ := r.eng.Get(ctx, two.ID); g.State != task.Paused {
		t.Errorf("queued task after quit: %s", g.State)
	}
	if _, err := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}}); errs.CodeOf(err) != errs.Conflict {
		t.Errorf("submit after quit: %v", err)
	}
}

func TestQuitWaitLetsTasksFinish(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	b := newBlocker()
	r.eng.Register("block", b)
	ctx := context.Background()
	tk, _ := r.eng.Submit(ctx, task.NewTask{Kind: "block", Spec: spec{}})
	<-b.started
	go func() { time.Sleep(50 * time.Millisecond); close(b.release) }()
	if err := r.eng.Quit(ctx, task.QuitWait); err != nil {
		t.Fatal(err)
	}
	if g, _ := r.eng.Get(ctx, tk.ID); g.State != task.Succeeded {
		t.Errorf("after waiting: %s", g.State)
	}
}

func TestSpecAndCheckpointAreDecoded(t *testing.T) {
	r := newEngine(t, "", task.Options{})
	var got spec
	r.eng.Register("s", task.RunnerFunc(func(_ context.Context, h *task.Handle) error {
		if err := h.Spec(&got); err != nil {
			return err
		}
		var cp struct{ X int }
		if ok, err := h.Checkpoint(&cp); ok || err != nil {
			return errors.New("a first run has no checkpoint")
		}
		return nil
	}))
	tk, _ := r.eng.Submit(context.Background(), task.NewTask{Kind: "s", Spec: spec{N: 7}})
	done, _ := r.eng.Wait(context.Background(), tk.ID)
	if done.State != task.Succeeded || got.N != 7 {
		t.Errorf("%+v %+v", done, got)
	}
	if _, err := r.eng.Submit(context.Background(), task.NewTask{Kind: "unknown", Spec: spec{}}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("unknown kind: %v", err)
	}
	_ = json.Marshal
}
