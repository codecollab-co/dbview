// Package task is the durable task engine behind import, export and run-file. A task has a kind, a
// JSON spec, a state, progress, a log and an optional checkpoint. The state lives in the app store, so
// a crash or restart keeps it: the engine marks tasks that were running as failed ("app closed") and
// Resume starts them again from their checkpoint.
package task

import (
	"context"
	"encoding/json"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// State is where a task is in its life.
type State string

// The states. queued, running and paused are live; the rest are final (failed, cancelled and paused can be resumed).
const (
	Queued    State = "queued"
	Running   State = "running"
	Paused    State = "paused"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Valid reports whether s is a known state.
func (s State) Valid() bool {
	switch s {
	case Queued, Running, Paused, Succeeded, Failed, Cancelled:
		return true
	}
	return false
}

// Final reports whether the task has stopped for good (a failed or cancelled task can still be resumed).
func (s State) Final() bool { return s == Succeeded || s == Failed || s == Cancelled }

// Live reports whether the task holds a worker or waits for one.
func (s State) Live() bool { return s == Queued || s == Running }

// Progress counts what a task has done. Totals are known only when the task can tell (a file size, a row count).
type Progress struct {
	Rows       int64    `json:"rows"`
	Bytes      int64    `json:"bytes"`
	TotalRows  *int64   `json:"totalRows,omitempty"`
	TotalBytes *int64   `json:"totalBytes,omitempty"`
	Percent    *float64 `json:"percent,omitempty"`
}

// percent fills Percent from the totals: bytes first (files), then rows.
func (p *Progress) percent() {
	p.Percent = nil
	var pc float64
	switch {
	case p.TotalBytes != nil && *p.TotalBytes > 0:
		pc = float64(p.Bytes) / float64(*p.TotalBytes) * 100
	case p.TotalRows != nil && *p.TotalRows > 0:
		pc = float64(p.Rows) / float64(*p.TotalRows) * 100
	default:
		return
	}
	pc = min(pc, 100)
	p.Percent = &pc
}

// Artifact is a file a task produced (an export, a report of rejected rows).
type Artifact struct {
	Kind string `json:"kind"` // "output", "rejects"
	Path string `json:"path"`
}

// ErrorInfo is why a task failed. Code is an errs code.
type ErrorInfo struct {
	Code    errs.Code `json:"code"`
	Message string    `json:"message"`
	Hint    string    `json:"hint,omitempty"`
}

// Task is one unit of background work.
type Task struct {
	ID           domain.TaskID       `json:"id"`
	Kind         string              `json:"kind"`
	Title        string              `json:"title"`
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	State        State               `json:"state"`
	Progress     Progress            `json:"progress"`
	Error        *ErrorInfo          `json:"error,omitempty"`
	Artifacts    []Artifact          `json:"artifacts"`
	// Result is what the runner reports when it ends (counts, a cast report); its shape belongs to the kind.
	Result     json.RawMessage `json:"result,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	StartedAt  *time.Time      `json:"startedAt,omitempty"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	// Resumable is true when Resume would accept the task.
	Resumable bool `json:"resumable"`

	// Not on the wire: the runner's input and its place to continue from.
	Spec       json.RawMessage `json:"-"`
	Checkpoint json.RawMessage `json:"-"`
	// Owner is the engine that runs (or ran) the task; Heartbeat is the last sign of life of that engine.
	Owner           string    `json:"-"`
	Heartbeat       time.Time `json:"-"`
	CancelRequested bool      `json:"-"`
}

// Normalize fills the derived fields (percent, resumable). The store calls it after reading a task.
func (t *Task) Normalize() {
	t.Progress.percent()
	t.Resumable = t.State == Failed || t.State == Cancelled || t.State == Paused
}

// LogLine is one line of a task's log. Seq grows by one per line, from 1.
type LogLine struct {
	Seq   int64     `json:"seq"`
	At    time.Time `json:"at"`
	Level string    `json:"level"` // info, warn, error
	Line  string    `json:"line"`
}

// MaxLogLines is how many log lines a task keeps; older ones are dropped.
const MaxLogLines = 5000

// Filter selects tasks for List. Empty fields match everything. Newest first.
type Filter struct {
	States       []State
	Kind         string
	ConnectionID domain.ConnectionID
	Limit        int // 0 means 100
}

// Repo is where tasks are kept. The app store implements it.
type Repo interface {
	Create(ctx context.Context, t Task) error
	// Save writes every field that changes after creation (state, progress, checkpoint, result, artifacts, error, owner, heartbeat, times).
	Save(ctx context.Context, t Task) error
	Get(ctx context.Context, id domain.TaskID) (Task, error)
	List(ctx context.Context, f Filter) ([]Task, error)
	Delete(ctx context.Context, id domain.TaskID) error
	// AppendLog adds lines (the store assigns Seq) and keeps at most the newest MaxLogLines per task.
	AppendLog(ctx context.Context, id domain.TaskID, lines []LogLine) error
	// Log returns up to limit lines with Seq greater than after.
	Log(ctx context.Context, id domain.TaskID, after int64, limit int) ([]LogLine, error)
	// Touch records a sign of life for tasks of owner.
	Touch(ctx context.Context, owner string, ids []domain.TaskID, at time.Time) error
	// Stale returns queued and running tasks whose heartbeat is older than before and that are not owned by `except`.
	Stale(ctx context.Context, before time.Time, except string) ([]Task, error)
	// RequestCancel asks the engine that owns a running task to stop it.
	RequestCancel(ctx context.Context, id domain.TaskID) error
}

// ParseID checks the text of a task id at a trust boundary (CLI argument, API request).
func ParseID(s string) (domain.TaskID, error) {
	id, err := domain.ParseID("The task id", s)
	return domain.TaskID(id), err
}
