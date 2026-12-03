package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Runner does the work of one kind of task. It must stop soon after ctx is cancelled and return ctx's error
// (or any error): the engine decides from why the task was stopped whether it is cancelled, paused or failed.
type Runner interface {
	Run(ctx context.Context, h *Handle) error
}

// RunnerFunc makes a function a Runner.
type RunnerFunc func(ctx context.Context, h *Handle) error

// Run implements Runner.
func (f RunnerFunc) Run(ctx context.Context, h *Handle) error { return f(ctx, h) }

// Listener hears about tasks. The engine calls it from its own goroutines, so it must not block.
type Listener interface {
	TaskState(Task)
	TaskProgress(Task)
	TaskLog(id domain.TaskID, line LogLine)
}

// Options tune an Engine. Zero values mean the defaults.
type Options struct {
	MaxConcurrent int           // default 4
	Heartbeat     time.Duration // how often a running task proves it is alive (default 2 s)
	StaleAfter    time.Duration // a running task without a heartbeat for this long is recovered as failed (default 15 s)
	FlushEvery    time.Duration // progress is saved and announced at most this often (default 250 ms)
}

func (o *Options) defaults() {
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = 4
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = 2 * time.Second
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = 15 * time.Second
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 250 * time.Millisecond
	}
}

// why a running task's context was cancelled.
type reason uint8

const (
	reasonNone reason = iota
	reasonCancel
	reasonPause
	reasonAbandon // a simulated crash: nothing more is written
)

// Engine runs tasks with a bounded number of workers and keeps their state in a Repo.
type Engine struct {
	repo  Repo
	ids   domain.IDGenerator
	now   func() time.Time
	opts  Options
	owner string

	mu        sync.Mutex
	runners   map[string]Runner
	listeners []Listener
	pending   []domain.TaskID
	running   map[domain.TaskID]*run
	hbOn      bool
	wg        sync.WaitGroup
	closed    bool
}

// New returns an Engine.
func New(repo Repo, ids domain.IDGenerator, now func() time.Time, opts Options) *Engine {
	opts.defaults()
	return &Engine{repo: repo, ids: ids, now: now, opts: opts, owner: ids.New(),
		runners: map[string]Runner{}, running: map[domain.TaskID]*run{}}
}

// Register sets the runner of a kind. A kind registered twice is a programming error.
func (e *Engine) Register(kind string, r Runner) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, dup := e.runners[kind]; dup {
		panic("task: duplicate runner for " + kind)
	}
	e.runners[kind] = r
}

// Observe adds a listener.
func (e *Engine) Observe(l Listener) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listeners = append(e.listeners, l)
}

func (e *Engine) each(fn func(Listener)) {
	e.mu.Lock()
	ls := slices.Clone(e.listeners)
	e.mu.Unlock()
	for _, l := range ls {
		fn(l)
	}
}

// NewTask describes a task to start.
type NewTask struct {
	Kind         string
	Title        string
	ConnectionID domain.ConnectionID
	Spec         any
	// Totals are known up front (a file size); the runner may refine them.
	TotalBytes *int64
}

// Submit stores a queued task and starts it as soon as a worker is free.
func (e *Engine) Submit(ctx context.Context, n NewTask) (Task, error) {
	e.mu.Lock()
	_, known := e.runners[n.Kind]
	closed := e.closed
	e.mu.Unlock()
	switch {
	case closed:
		return Task{}, errs.New(errs.Conflict, "DBView is closing, so no new task can start.")
	case !known:
		return Task{}, errs.Newf(errs.InvalidArgument, "There is no task kind %q.", n.Kind)
	}
	spec, err := json.Marshal(n.Spec)
	if err != nil {
		return Task{}, errs.Wrap(errs.Internal, "The task could not be described.", err)
	}
	t := Task{ID: domain.TaskID(e.ids.New()), Kind: n.Kind, Title: n.Title, ConnectionID: n.ConnectionID, State: Queued,
		Spec: spec, Artifacts: []Artifact{}, CreatedAt: e.now().UTC(), Owner: e.owner, Heartbeat: e.now().UTC()}
	t.Progress.TotalBytes = n.TotalBytes
	t.Normalize()
	if err := e.repo.Create(ctx, t); err != nil {
		return Task{}, err
	}
	e.each(func(l Listener) { l.TaskState(t) })
	e.enqueue(t.ID)
	return t, nil
}

func (e *Engine) enqueue(id domain.TaskID) {
	e.mu.Lock()
	e.pending = append(e.pending, id)
	e.mu.Unlock()
	e.pump()
}

// pump starts queued tasks while there are free workers.
func (e *Engine) pump() {
	for {
		e.mu.Lock()
		if e.closed || len(e.running) >= e.opts.MaxConcurrent || len(e.pending) == 0 {
			e.mu.Unlock()
			return
		}
		id := e.pending[0]
		e.pending = e.pending[1:]
		r := &run{e: e, id: id, done: make(chan struct{})}
		e.running[id] = r
		if !e.hbOn {
			e.hbOn = true
			e.wg.Add(1)
			go e.heartbeat()
		}
		e.wg.Add(1)
		e.mu.Unlock()
		go r.start()
	}
}

// heartbeat proves the running tasks are alive and passes on cancel requests made by another process.
func (e *Engine) heartbeat() {
	defer e.wg.Done()
	tick := time.NewTicker(e.opts.Heartbeat)
	defer tick.Stop()
	for range tick.C {
		e.mu.Lock()
		ids := make([]domain.TaskID, 0, len(e.running))
		runs := make([]*run, 0, len(e.running))
		for id, r := range e.running {
			ids, runs = append(ids, id), append(runs, r)
		}
		if len(ids) == 0 {
			e.hbOn = false
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()
		ctx := context.Background()
		_ = e.repo.Touch(ctx, e.owner, ids, e.now().UTC())
		for _, r := range runs {
			if t, err := e.repo.Get(ctx, r.id); err == nil && t.CancelRequested {
				r.stop(reasonCancel)
			}
		}
	}
}

// Get returns a task. Tasks left running by a process that died are recovered first.
func (e *Engine) Get(ctx context.Context, id domain.TaskID) (Task, error) {
	_, _ = e.Recover(ctx)
	return e.repo.Get(ctx, id)
}

// List returns tasks, newest first.
func (e *Engine) List(ctx context.Context, f Filter) ([]Task, error) {
	if f.Limit < 0 || f.Limit > 1000 {
		return nil, errs.New(errs.InvalidArgument, "The limit must be between 1 and 1000.").WithDetail("field: limit")
	}
	for _, s := range f.States {
		if !s.Valid() {
			return nil, errs.Newf(errs.InvalidArgument, "%q is not a task state.", s).WithDetail("field: state").
				WithHint("States: queued, running, paused, succeeded, failed, cancelled.")
		}
	}
	_, _ = e.Recover(ctx)
	return e.repo.List(ctx, f)
}

// Log returns up to limit log lines after the line with sequence number after (0 for the start).
func (e *Engine) Log(ctx context.Context, id domain.TaskID, after int64, limit int) ([]LogLine, error) {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	if _, err := e.repo.Get(ctx, id); err != nil {
		return nil, err
	}
	// Lines of a running task sit in memory for up to one flush interval; push them out first.
	e.mu.Lock()
	r := e.running[id]
	e.mu.Unlock()
	if r != nil {
		r.flush(true)
	}
	return e.repo.Log(ctx, id, after, limit)
}

// Cancel stops a task (a task that already ended is left as it is; a paused one becomes cancelled). A running task finishes as cancelled and can be resumed; a task another process runs is asked to stop.
func (e *Engine) Cancel(ctx context.Context, id domain.TaskID) error {
	return e.stopTask(ctx, id, reasonCancel, Cancelled)
}

// Pause stops a task like Cancel but leaves it paused; Resume continues from the checkpoint.
func (e *Engine) Pause(ctx context.Context, id domain.TaskID) error {
	return e.stopTask(ctx, id, reasonPause, Paused)
}

func (e *Engine) stopTask(ctx context.Context, id domain.TaskID, why reason, queuedTo State) error {
	e.mu.Lock()
	r := e.running[id]
	if r == nil {
		if i := slices.Index(e.pending, id); i >= 0 {
			e.pending = slices.Delete(e.pending, i, i+1)
			e.mu.Unlock()
			return e.finishQueued(ctx, id, queuedTo)
		}
	}
	e.mu.Unlock()
	if r != nil {
		r.stop(why)
		return nil
	}
	t, err := e.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case t.State.Live():
		// Another process owns it: leave a request its engine will see at the next heartbeat.
		return e.repo.RequestCancel(ctx, id)
	case t.State == Paused && why == reasonCancel:
		return e.finishQueued(ctx, id, Cancelled) // give up on a paused task for good
	default:
		return nil // already stopped
	}
}

func (e *Engine) finishQueued(ctx context.Context, id domain.TaskID, to State) error {
	t, err := e.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	now := e.now().UTC()
	t.State, t.FinishedAt = to, &now
	t.Normalize()
	if err := e.repo.Save(ctx, t); err != nil {
		return err
	}
	e.each(func(l Listener) { l.TaskState(t) })
	return nil
}

// Resume queues a failed, cancelled or paused task again; it continues from its checkpoint.
func (e *Engine) Resume(ctx context.Context, id domain.TaskID) (Task, error) {
	_, _ = e.Recover(ctx)
	t, err := e.repo.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if t.State == Succeeded {
		return Task{}, errs.New(errs.Conflict, "The task already finished.").WithHint("Start a new one.")
	}
	if t.State.Live() {
		return Task{}, errs.Newf(errs.Conflict, "The task is %s.", t.State)
	}
	e.mu.Lock()
	_, known := e.runners[t.Kind]
	closed := e.closed
	e.mu.Unlock()
	if closed || !known {
		return Task{}, errs.New(errs.Conflict, "This process cannot run that task now.")
	}
	t.State, t.Error, t.FinishedAt, t.CancelRequested = Queued, nil, nil, false
	t.Owner, t.Heartbeat = e.owner, e.now().UTC()
	t.Normalize()
	if err := e.repo.Save(ctx, t); err != nil {
		return Task{}, err
	}
	_ = e.repo.AppendLog(ctx, id, []LogLine{{At: e.now().UTC(), Level: "info", Line: "Resumed."}})
	e.each(func(l Listener) { l.TaskState(t) })
	e.enqueue(id)
	return t, nil
}

// Delete removes a task that is not live, with its log.
func (e *Engine) Delete(ctx context.Context, id domain.TaskID) error {
	t, err := e.repo.Get(ctx, id)
	if err != nil {
		if errs.CodeOf(err) == errs.NotFound {
			return nil // deleting a missing id succeeds quietly
		}
		return err
	}
	if t.State.Live() {
		return errs.New(errs.Conflict, "The task is still running.").WithHint("Cancel it first.")
	}
	return e.repo.Delete(ctx, id)
}

// Wait blocks until the task is not live any more (or ctx ends) and returns its last state.
func (e *Engine) Wait(ctx context.Context, id domain.TaskID) (Task, error) {
	for delay := 10 * time.Millisecond; ; delay = min(delay*2, 200*time.Millisecond) {
		t, err := e.Get(ctx, id)
		if err != nil {
			return Task{}, err
		}
		if !t.State.Live() {
			return t, nil
		}
		select {
		case <-ctx.Done():
			return t, errs.From(ctx.Err())
		case <-time.After(delay):
		}
	}
}

// Active lists the tasks this engine is running or has queued: what the app shows when the user quits.
func (e *Engine) Active(ctx context.Context) ([]Task, error) {
	e.mu.Lock()
	ids := slices.Clone(e.pending)
	for id := range e.running {
		ids = append(ids, id)
	}
	e.mu.Unlock()
	out := make([]Task, 0, len(ids))
	for _, id := range ids {
		t, err := e.repo.Get(ctx, id)
		if err != nil {
			continue
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Task) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// QuitAction is what to do with live tasks when the app quits.
type QuitAction string

// The quit actions: wait for the tasks to finish, pause them (resume later from their checkpoint), or cancel them.
const (
	QuitWait   QuitAction = "wait"
	QuitPause  QuitAction = "pause"
	QuitCancel QuitAction = "cancel"
)

// Quit applies an action to every live task of this engine, waits until none runs (or ctx ends), and then
// refuses new tasks. Queued tasks that never started become paused (or cancelled).
func (e *Engine) Quit(ctx context.Context, action QuitAction) error {
	switch action {
	case QuitWait, QuitPause, QuitCancel:
	default:
		return errs.New(errs.InvalidArgument, "The quit action must be wait, pause or cancel.").WithDetail("field: action")
	}
	e.mu.Lock()
	var queued []domain.TaskID
	if action != QuitWait {
		queued, e.pending = e.pending, nil
	}
	runs := make([]*run, 0, len(e.running))
	for _, r := range e.running {
		runs = append(runs, r)
	}
	if action != QuitWait {
		e.closed = true
	}
	e.mu.Unlock()
	for _, id := range queued {
		to := Paused
		if action == QuitCancel {
			to = Cancelled
		}
		if err := e.finishQueued(ctx, id, to); err != nil {
			return err
		}
	}
	if action != QuitWait {
		why := reasonPause
		if action == QuitCancel {
			why = reasonCancel
		}
		for _, r := range runs {
			r.stop(why)
		}
	}
	done := make(chan struct{})
	go func() {
		for {
			e.mu.Lock()
			n, p := len(e.running), len(e.pending)
			e.mu.Unlock()
			if n+p == 0 {
				close(done)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	select {
	case <-done:
		if action == QuitWait {
			e.mu.Lock()
			e.closed = true
			e.mu.Unlock()
		}
		return nil
	case <-ctx.Done():
		return errs.From(ctx.Err())
	}
}

// CancelAll cancels every live task of this engine and waits until none is left (or ctx ends). The engine stays open.
func (e *Engine) CancelAll(ctx context.Context) error {
	e.mu.Lock()
	queued := e.pending
	e.pending = nil
	runs := make([]*run, 0, len(e.running))
	for _, r := range e.running {
		runs = append(runs, r)
	}
	e.mu.Unlock()
	for _, id := range queued {
		if err := e.finishQueued(ctx, id, Cancelled); err != nil {
			return err
		}
	}
	for _, r := range runs {
		r.stop(reasonCancel)
	}
	for _, r := range runs {
		select {
		case <-r.done:
		case <-ctx.Done():
			return errs.From(ctx.Err())
		}
	}
	return nil
}

// Abandon stops every running task without writing anything more, as if the process had been killed. It exists
// so tests can check crash recovery without killing the test process.
func (e *Engine) Abandon() {
	e.mu.Lock()
	e.closed = true
	e.pending = nil
	runs := make([]*run, 0, len(e.running))
	for _, r := range e.running {
		runs = append(runs, r)
	}
	e.mu.Unlock()
	for _, r := range runs {
		r.stop(reasonAbandon)
	}
	for _, r := range runs {
		<-r.done
	}
}

// Recover marks queued and running tasks of dead processes as failed ("app closed"). A task is dead when its
// heartbeat is older than StaleAfter and another engine owns it. It returns how many it changed.
func (e *Engine) Recover(ctx context.Context) (int, error) {
	stale, err := e.repo.Stale(ctx, e.now().Add(-e.opts.StaleAfter).UTC(), e.owner)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range stale {
		now := e.now().UTC()
		t.State, t.FinishedAt = Failed, &now
		t.Error = &ErrorInfo{Code: errs.TaskFailed, Message: "The app closed while the task was running.", Hint: "Resume it to continue from the last checkpoint."}
		t.Normalize()
		if err := e.repo.Save(ctx, t); err != nil {
			return n, err
		}
		_ = e.repo.AppendLog(ctx, t.ID, []LogLine{{At: now, Level: "error", Line: "The app closed while the task was running."}})
		e.each(func(l Listener) { l.TaskState(t) })
		n++
	}
	return n, nil
}

// run is one running task.
type run struct {
	e    *Engine
	id   domain.TaskID
	done chan struct{}

	mu        sync.Mutex
	t         Task
	cancel    context.CancelFunc
	why       reason
	logBuf    []LogLine
	lastFlush time.Time
	dirty     bool
}

func (r *run) stop(why reason) {
	r.mu.Lock()
	if r.why == reasonNone || why == reasonAbandon {
		r.why = why
	}
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *run) start() {
	e := r.e
	defer e.wg.Done()
	defer func() {
		e.mu.Lock()
		delete(e.running, r.id)
		e.mu.Unlock()
		close(r.done)
		e.pump()
	}()
	bg := context.Background()
	t, err := e.repo.Get(bg, r.id)
	if err != nil {
		return
	}
	e.mu.Lock()
	runner := e.runners[t.Kind]
	e.mu.Unlock()
	now := e.now().UTC()
	t.State, t.Owner, t.Heartbeat, t.StartedAt, t.FinishedAt, t.Error = Running, e.owner, now, &now, nil, nil
	t.Normalize()
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	r.mu.Lock()
	r.t, r.cancel, r.lastFlush = t, cancel, e.now()
	pre := r.why // a stop that arrived before the goroutine started
	r.mu.Unlock()
	if pre != reasonNone {
		cancel()
	}
	if err := e.repo.Save(bg, t); err != nil {
		return
	}
	e.each(func(l Listener) { l.TaskState(t) })

	runErr := safeRun(ctx, runner, &Handle{r: r})

	r.mu.Lock()
	why := r.why
	r.mu.Unlock()
	if why == reasonAbandon {
		return // a crash writes nothing
	}
	r.flush(true)
	r.mu.Lock()
	t = r.t
	r.mu.Unlock()
	fin := e.now().UTC()
	t.FinishedAt = &fin
	var line LogLine
	switch {
	case runErr == nil:
		t.State, line = Succeeded, LogLine{Level: "info", Line: "Finished."}
	case why == reasonPause:
		t.State, line = Paused, LogLine{Level: "info", Line: "Paused. Resume continues from the last checkpoint."}
	case why == reasonCancel:
		t.State, line = Cancelled, LogLine{Level: "warn", Line: "Cancelled. Resume continues from the last checkpoint."}
	default:
		pe := errs.From(runErr)
		t.State = Failed
		t.Error = &ErrorInfo{Code: pe.Code, Message: pe.Message, Hint: pe.Hint}
		if pe.Code == errs.Cancelled {
			t.Error.Code = errs.TaskFailed
		}
		line = LogLine{Level: "error", Line: "Failed: " + pe.Message}
	}
	t.Normalize()
	line.At = fin
	_ = e.repo.Save(bg, t)
	_ = e.repo.AppendLog(bg, r.id, []LogLine{line})
	e.each(func(l Listener) { l.TaskLog(r.id, line); l.TaskState(t) })
}

func safeRun(ctx context.Context, runner Runner, h *Handle) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errs.New(errs.Internal, fmt.Sprintf("The task crashed: %v", p))
		}
	}()
	return runner.Run(ctx, h)
}

// flush saves progress and buffered log lines, and announces them. Unless force is set it does so at most once per FlushEvery.
func (r *run) flush(force bool) {
	r.mu.Lock()
	if !force && (!r.dirty || r.e.now().Sub(r.lastFlush) < r.e.opts.FlushEvery) {
		r.mu.Unlock()
		return
	}
	if r.why == reasonAbandon {
		r.mu.Unlock()
		return
	}
	r.lastFlush, r.dirty = r.e.now(), false
	r.t.Progress.percent()
	t, lines := r.t, r.logBuf
	r.logBuf = nil
	r.mu.Unlock()
	bg := context.Background()
	_ = r.e.repo.Save(bg, t)
	if len(lines) > 0 {
		_ = r.e.repo.AppendLog(bg, r.id, lines)
	}
	r.e.each(func(l Listener) {
		for _, ln := range lines {
			l.TaskLog(r.id, ln)
		}
		l.TaskProgress(t)
	})
}

// Handle is what a runner uses to read its input and report progress.
type Handle struct{ r *run }

// Task returns a snapshot of the task (spec and checkpoint included).
func (h *Handle) Task() Task {
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	return h.r.t
}

// Spec decodes the task's spec into v.
func (h *Handle) Spec(v any) error {
	if err := json.Unmarshal(h.Task().Spec, v); err != nil {
		return errs.Wrap(errs.Internal, "The task's description is damaged.", err)
	}
	return nil
}

// Checkpoint decodes the saved checkpoint into v; ok is false when there is none (a first run).
func (h *Handle) Checkpoint(v any) (ok bool, err error) {
	cp := h.Task().Checkpoint
	if len(cp) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(cp, v); err != nil {
		return false, errs.Wrap(errs.Internal, "The task's checkpoint is damaged.", err)
	}
	return true, nil
}

// SaveCheckpoint stores v as the checkpoint, together with the current progress, before it returns.
func (h *Handle) SaveCheckpoint(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return errs.Wrap(errs.Internal, "The checkpoint could not be saved.", err)
	}
	h.r.mu.Lock()
	h.r.t.Checkpoint = raw
	h.r.dirty = true
	h.r.mu.Unlock()
	h.r.flush(true)
	return nil
}

// SetTotals tells the engine how much there is to do (nil leaves a total as it is).
func (h *Handle) SetTotals(rows, bytes *int64) {
	h.r.mu.Lock()
	if rows != nil {
		h.r.t.Progress.TotalRows = rows
	}
	if bytes != nil {
		h.r.t.Progress.TotalBytes = bytes
	}
	h.r.dirty = true
	h.r.mu.Unlock()
}

// SetProgress records how much is done; it is saved and announced at most every FlushEvery.
func (h *Handle) SetProgress(rows, bytes int64) {
	h.r.mu.Lock()
	h.r.t.Progress.Rows, h.r.t.Progress.Bytes = rows, bytes
	h.r.dirty = true
	h.r.mu.Unlock()
	h.r.flush(false)
}

// Logf adds a log line. level is info, warn or error.
func (h *Handle) Logf(level, format string, args ...any) {
	line := LogLine{At: h.r.e.now().UTC(), Level: level, Line: fmt.Sprintf(format, args...)}
	h.r.mu.Lock()
	h.r.logBuf = append(h.r.logBuf, line)
	h.r.dirty = true
	n := len(h.r.logBuf)
	h.r.mu.Unlock()
	h.r.flush(n >= 200)
}

// AddArtifact records a file the task made.
func (h *Handle) AddArtifact(kind, path string) {
	h.r.mu.Lock()
	if !slices.Contains(h.r.t.Artifacts, Artifact{Kind: kind, Path: path}) {
		h.r.t.Artifacts = append(h.r.t.Artifacts, Artifact{Kind: kind, Path: path})
	}
	h.r.dirty = true
	h.r.mu.Unlock()
}

// SetResult stores the summary shown when the task ends.
func (h *Handle) SetResult(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.r.mu.Lock()
	h.r.t.Result = raw
	h.r.dirty = true
	h.r.mu.Unlock()
}

// IsStop reports whether err is only the result of stopping the task (cancel or pause), not a failure of the work.
func IsStop(err error) bool {
	return errors.Is(err, context.Canceled) || errs.CodeOf(err) == errs.Cancelled
}
