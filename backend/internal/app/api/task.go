package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/internal/app"
)

// TaskService lists and controls background tasks (imports, exports, SQL files). Progress arrives as task.state,
// task.progress and task.log events; every method here can also be used to poll.
type TaskService struct{ a *app.App }

// ListTasksRequest filters tasks; every field is optional.
type ListTasksRequest struct {
	States       []task.State        `json:"states,omitempty"` // queued, running, paused, succeeded, failed, cancelled
	Kind         string              `json:"kind,omitempty"`   // export, import or run-file
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Limit        int                 `json:"limit,omitempty"` // default 100, most 1000
}

// ListTasksResponse lists tasks, newest first.
type ListTasksResponse struct {
	Items []task.Task `json:"items"`
}

// List returns tasks, newest first.
func (s *TaskService) List(ctx context.Context, req ListTasksRequest) (ListTasksResponse, error) {
	return do(ctx, s.a, "TaskService.List", func(ctx context.Context) (ListTasksResponse, error) {
		list, err := s.a.Tasks.List(ctx, task.Filter{States: req.States, Kind: req.Kind, ConnectionID: req.ConnectionID, Limit: req.Limit})
		return ListTasksResponse{Items: nonNil(list)}, err
	})
}

// TaskIDRequest names one task.
type TaskIDRequest struct {
	ID string `json:"id"`
}

// Get returns one task (NOT_FOUND for an unknown id).
func (s *TaskService) Get(ctx context.Context, req TaskIDRequest) (task.Task, error) {
	return do(ctx, s.a, "TaskService.Get", func(ctx context.Context) (task.Task, error) {
		id, err := task.ParseID(req.ID)
		if err != nil {
			return task.Task{}, err
		}
		return s.a.Tasks.Get(ctx, id)
	})
}

// Cancel stops a queued or running task and returns it. A cancelled task can be resumed. A task that already ended is returned as it is.
func (s *TaskService) Cancel(ctx context.Context, req TaskIDRequest) (task.Task, error) {
	return s.stop(ctx, "TaskService.Cancel", req, s.a.Tasks.Cancel)
}

// Pause stops a queued or running task the same way, leaving it paused.
func (s *TaskService) Pause(ctx context.Context, req TaskIDRequest) (task.Task, error) {
	return s.stop(ctx, "TaskService.Pause", req, s.a.Tasks.Pause)
}

func (s *TaskService) stop(ctx context.Context, method string, req TaskIDRequest, fn func(context.Context, domain.TaskID) error) (task.Task, error) {
	return do(ctx, s.a, method, func(ctx context.Context) (task.Task, error) {
		id, err := task.ParseID(req.ID)
		if err != nil {
			return task.Task{}, err
		}
		if err := fn(ctx, id); err != nil {
			return task.Task{}, err
		}
		return s.a.Tasks.Get(ctx, id)
	})
}

// Resume starts a failed, cancelled or paused task again from its checkpoint and returns it (queued or running).
// CONFLICT when the task cannot be resumed.
func (s *TaskService) Resume(ctx context.Context, req TaskIDRequest) (task.Task, error) {
	return do(ctx, s.a, "TaskService.Resume", func(ctx context.Context) (task.Task, error) {
		id, err := task.ParseID(req.ID)
		if err != nil {
			return task.Task{}, err
		}
		return s.a.Tasks.Resume(ctx, id)
	})
}

// Delete removes a finished task and its log. CONFLICT while it is queued or running.
func (s *TaskService) Delete(ctx context.Context, req TaskIDRequest) (Empty, error) {
	return do(ctx, s.a, "TaskService.Delete", func(ctx context.Context) (Empty, error) {
		id, err := task.ParseID(req.ID)
		if err != nil {
			return Empty{}, err
		}
		return Empty{}, s.a.Tasks.Delete(ctx, id)
	})
}

// TaskLogRequest reads the log of a task after a line number.
type TaskLogRequest struct {
	ID    string `json:"id"`
	After int64  `json:"after,omitempty"` // the seq of the last line already seen
	Limit int    `json:"limit,omitempty"` // default 200, most 1000
}

// TaskLogResponse holds log lines in order.
type TaskLogResponse struct {
	Items []task.LogLine `json:"items"`
}

// Log returns the log of a task.
func (s *TaskService) Log(ctx context.Context, req TaskLogRequest) (TaskLogResponse, error) {
	return do(ctx, s.a, "TaskService.Log", func(ctx context.Context) (TaskLogResponse, error) {
		id, err := task.ParseID(req.ID)
		if err != nil {
			return TaskLogResponse{}, err
		}
		lines, err := s.a.Tasks.Log(ctx, id, req.After, req.Limit)
		return TaskLogResponse{Items: nonNil(lines)}, err
	})
}

// Active lists the tasks this app is running or has queued: what to show when the user quits.
func (s *TaskService) Active(ctx context.Context, _ Empty) (ListTasksResponse, error) {
	return do(ctx, s.a, "TaskService.Active", func(ctx context.Context) (ListTasksResponse, error) {
		list, err := s.a.Tasks.Active(ctx)
		return ListTasksResponse{Items: nonNil(list)}, err
	})
}

// QuitTasksRequest says what to do with running tasks when the app closes.
type QuitTasksRequest struct {
	Action task.QuitAction `json:"action"` // wait (let them finish), pause (resume next time) or cancel
}

// Quit applies the action to every live task, waits until none runs, and then refuses new tasks. Call it before closing.
func (s *TaskService) Quit(ctx context.Context, req QuitTasksRequest) (Empty, error) {
	return do(ctx, s.a, "TaskService.Quit", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Tasks.Quit(ctx, req.Action)
	})
}
