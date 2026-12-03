package app

import (
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/events"
	"github.com/codecollab-co/dbview/core/task"
)

// Event names of tasks (_design_docs/09-e2e-adapter-contract.md, section 5).
const (
	EventTaskState    = "task.state"
	EventTaskProgress = "task.progress"
	EventTaskLog      = "task.log"
)

// TaskStateEvent is sent when a task is created or changes state; it carries the whole task.
type TaskStateEvent struct {
	Task task.Task `json:"task"`
}

// EventName implements events.Event.
func (TaskStateEvent) EventName() string { return EventTaskState }

// TaskProgressEvent is sent while a task runs, at most a few times a second.
type TaskProgressEvent struct {
	TaskID   domain.TaskID `json:"taskId"`
	Progress task.Progress `json:"progress"`
}

// EventName implements events.Event.
func (TaskProgressEvent) EventName() string { return EventTaskProgress }

// TaskLogEvent carries one log line of a task.
type TaskLogEvent struct {
	TaskID domain.TaskID `json:"taskId"`
	At     time.Time     `json:"at"`
	Level  string        `json:"level"`
	Line   string        `json:"line"`
}

// EventName implements events.Event.
func (TaskLogEvent) EventName() string { return EventTaskLog }

// taskEvents turns what the task engine reports into bus events.
type taskEvents struct{ bus *events.Bus }

func (t taskEvents) TaskState(x task.Task) { t.bus.Publish(TaskStateEvent{Task: x}) }
func (t taskEvents) TaskProgress(x task.Task) {
	t.bus.Publish(TaskProgressEvent{TaskID: x.ID, Progress: x.Progress})
}
func (t taskEvents) TaskLog(id domain.TaskID, l task.LogLine) {
	t.bus.Publish(TaskLogEvent{TaskID: id, At: l.At, Level: l.Level, Line: l.Line})
}
