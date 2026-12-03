package app

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/store"
)

// initTransfer builds the task engine and the transfer service. Tasks that a dead process left running are recovered
// as failed ("app closed") and can be resumed.
func (a *App) initTransfer(db *store.DB, ids domain.IDGenerator, opts task.Options) {
	a.Tasks = task.New(db.Tasks(), ids, time.Now, opts)
	a.Tasks.Observe(taskEvents{bus: a.Bus})
	a.Transfer = transfer.New(a.Connections, a.Schema, a.Tasks, time.Now)
	a.TestData = testdata.New(a.Connections, a.Tasks)
	_, _ = a.Tasks.Recover(context.Background())
}

// quitTasks pauses running tasks when the app closes, so they resume from their checkpoint next time.
func (a *App) quitTasks() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Tasks.Quit(ctx, task.QuitPause); err != nil {
		a.Log.Warn("tasks did not stop in time", "err", err)
	}
}
