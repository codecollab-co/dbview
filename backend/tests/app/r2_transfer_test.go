package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func tmpFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// finish waits for the task.state event that ends a task and returns the task.
func finish(t *testing.T, s *stream, id domain.TaskID) task.Task {
	t.Helper()
	ev := s.waitFor(60*time.Second, "the end of task "+string(id), func(e event) bool {
		if e.Name != app.EventTaskState {
			return false
		}
		var p app.TaskStateEvent
		e.into(t, &p)
		return p.Task.ID == id && p.Task.State != task.Queued && p.Task.State != task.Running
	})
	var p app.TaskStateEvent
	ev.into(t, &p)
	return p.Task
}

// settle polls a task until it is in the wanted state.
func settle(t *testing.T, a *adapter, id domain.TaskID, want task.State) task.Task {
	t.Helper()
	var tk task.Task
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		a.must("TaskService.Get", api.TaskIDRequest{ID: string(id)}, &tk)
		if tk.State == want {
			return tk
		}
	}
	t.Fatalf("task stays %s, want %s", tk.State, want)
	return tk
}

// Export, import, run-file and the task methods through the real adapter on SQLite files.
func TestR2TransferAndTasksThroughTheAdapter(t *testing.T) {
	a := start(t, "")
	ev := a.subscribe(app.EventTaskState, app.EventTaskProgress, app.EventTaskLog)
	full, _ := sqliteConn(t, a, "full")
	ask, _ := sqliteConn(t, a, "ask")
	ro, _ := sqliteConn(t, a, "read-only")

	// Export the person table, as CSV with the injection guard and again to JSON Lines.
	csv := filepath.Join(t.TempDir(), "p.csv")
	var tk task.Task
	a.must("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, Table: "person", Format: transfer.FormatCSV, Path: csv}, &tk)
	if tk.State != task.Queued && tk.State != task.Running || tk.Kind != transfer.KindExport || tk.ConnectionID != full.ID {
		t.Fatalf("started: %+v", tk)
	}
	done := finish(t, ev, tk.ID)
	if done.State != task.Succeeded || len(done.Artifacts) != 1 {
		t.Fatalf("export: %+v", done)
	}
	if got, _ := os.ReadFile(csv); string(got) != "id,name,big\n1,ada,9007199254740993\n2,bob,\n3,cy,3\n" { //nolint:gosec // test path
		t.Errorf("csv: %q", got)
	}
	var got task.Task
	a.must("TaskService.Get", api.TaskIDRequest{ID: string(tk.ID)}, &got)
	if got.State != task.Succeeded || got.Progress.Rows != 3 {
		t.Errorf("get: %+v", got)
	}
	a.wantCode("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, Table: "person", Format: transfer.FormatCSV, Path: csv}, errs.Conflict)
	a.wantCode("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, Table: "person", SQL: "select 1", Path: csv + "2"}, errs.InvalidArgument)
	a.wantCode("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, SQL: "DELETE FROM person", Path: csv + "3"}, errs.InvalidArgument)

	// Preview, then import into a new table and into the existing one with a duplicate policy.
	var pv transfer.Preview
	a.must("TransferService.PreviewImport", api.PreviewImportRequest{Path: csv, ConnectionID: full.ID, Table: "person"}, &pv)
	if len(pv.Columns) != 3 || pv.Columns[0].Name != "id" || pv.Target == nil || !pv.Target.Exists || len(pv.Target.Mapping) != 3 {
		t.Errorf("preview: %+v", pv)
	}
	a.wantCode("TransferService.PreviewImport", api.PreviewImportRequest{Path: filepath.Join(t.TempDir(), "none.csv")}, errs.NotFound)

	a.must("TransferService.StartImport", api.ImportRequest{ConnectionID: full.ID, Table: "copy", Create: true, Path: csv}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Succeeded || !strings.Contains(string(done.Result), `"created":true`) {
		t.Fatalf("import: %+v / %s", done, done.Result)
	}
	a.must("TransferService.StartImport", api.ImportRequest{ConnectionID: full.ID, Table: "person", Path: csv}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Failed || done.Error == nil || done.Error.Code != errs.ConstraintViolation || !done.Resumable {
		t.Fatalf("duplicate import: %+v", done.Error)
	}
	a.must("TransferService.StartImport", api.ImportRequest{ConnectionID: full.ID, Table: "person", Path: csv, Policy: "skip"}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Succeeded || !strings.Contains(string(done.Result), `"skipped":3`) {
		t.Fatalf("skip import: %+v / %s", done.Error, done.Result)
	}

	// Run a SQL file; a failing statement stops it and the task can be resumed after fixing nothing (it fails again), then deleted.
	script := tmpFile(t, "s.sql", "CREATE TABLE s (a INTEGER PRIMARY KEY);\nINSERT INTO s VALUES (1);\nINSERT INTO s VALUES (1);\n")
	a.must("TransferService.StartRunFile", api.RunFileRequest{ConnectionID: full.ID, Path: script}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Failed || done.Error.Code != errs.ConstraintViolation {
		t.Fatalf("run-file: %+v", done.Error)
	}
	var lines api.TaskLogResponse
	a.must("TaskService.Log", api.TaskLogRequest{ID: string(tk.ID)}, &lines)
	if len(lines.Items) < 2 || !strings.Contains(lines.Items[len(lines.Items)-1].Line, "Statement 3") {
		t.Errorf("log: %+v", lines.Items)
	}
	a.must("TaskService.Log", api.TaskLogRequest{ID: string(tk.ID), After: lines.Items[0].Seq, Limit: 1}, &lines)
	if len(lines.Items) != 1 {
		t.Errorf("log after a seq: %+v", lines.Items)
	}
	a.must("TaskService.Resume", api.TaskIDRequest{ID: string(tk.ID)}, &got)
	settle(t, a, tk.ID, task.Failed)

	// List filters.
	var list api.ListTasksResponse
	a.must("TaskService.List", api.ListTasksRequest{States: []task.State{task.Failed}, Kind: transfer.KindRunFile}, &list)
	if len(list.Items) != 1 || list.Items[0].ID != tk.ID {
		t.Errorf("list: %+v", list.Items)
	}
	a.must("TaskService.List", api.ListTasksRequest{}, &list)
	if len(list.Items) != 5 || list.Items[0].ID != tk.ID {
		t.Errorf("list all: %d tasks", len(list.Items))
	}
	a.must("TaskService.List", api.ListTasksRequest{ConnectionID: ask.ID}, &list)
	if len(list.Items) != 0 {
		t.Errorf("list of an unused connection: %+v", list.Items)
	}
	a.wantCode("TaskService.List", api.ListTasksRequest{States: []task.State{"bogus"}}, errs.InvalidArgument)

	// Access modes: read-only refuses, ask wants approval.
	a.wantCode("TransferService.StartImport", api.ImportRequest{ConnectionID: ro.ID, Table: "x", Create: true, Path: csv}, errs.ReadonlyBlocked)
	a.wantCode("TransferService.StartImport", api.ImportRequest{ConnectionID: ask.ID, Table: "x", Create: true, Path: csv}, errs.NeedsApproval)
	a.must("TransferService.StartImport", api.ImportRequest{ConnectionID: ask.ID, Table: "x", Create: true, Path: csv, Approved: true}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Succeeded {
		t.Errorf("approved import: %+v", done.Error)
	}
	a.must("TransferService.StartRunFile", api.RunFileRequest{ConnectionID: ro.ID, Path: tmpFile(t, "r.sql", "DROP TABLE person;")}, &tk)
	if done = finish(t, ev, tk.ID); done.State != task.Failed || done.Error.Code != errs.ReadonlyBlocked {
		t.Errorf("read-only run-file: %+v", done.Error)
	}

	// Ids are validated, and unknown ones are NOT_FOUND.
	for _, m := range []string{"Get", "Cancel", "Pause", "Resume"} {
		a.wantCode("TaskService."+m, api.TaskIDRequest{ID: "nope"}, errs.InvalidArgument)
		a.wantCode("TaskService."+m, api.TaskIDRequest{ID: domain.UUIDv7{}.New()}, errs.NotFound)
	}
	a.wantCode("TaskService.Delete", api.TaskIDRequest{ID: "nope"}, errs.InvalidArgument)
	a.wantCode("TaskService.Log", api.TaskLogRequest{ID: "nope"}, errs.InvalidArgument)
	a.must("TaskService.Cancel", api.TaskIDRequest{ID: string(tk.ID)}, &got) // already ended: returned as it is
	if got.State != task.Failed {
		t.Errorf("cancel of an ended task: %+v", got)
	}
	a.must("TaskService.Delete", api.TaskIDRequest{ID: string(tk.ID)}, nil)
	a.wantCode("TaskService.Get", api.TaskIDRequest{ID: string(tk.ID)}, errs.NotFound)

	// progress and log events were sent.
	names := map[string]bool{}
	for _, e := range ev.all() {
		names[e.Name] = true
	}
	if !names[app.EventTaskState] || !names[app.EventTaskLog] {
		t.Errorf("events seen: %v", names)
	}
}

// Cancel, pause and the quit hook on a long export.
func TestR2TaskCancelPauseResumeAndQuit(t *testing.T) {
	a := start(t, "")
	ev := a.subscribe(app.EventTaskState, app.EventTaskProgress)
	full, _ := sqliteConn(t, a, "full")
	big := `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 4000000) SELECT i, 'row ' || i AS label FROM n`
	start := func(name string) task.Task {
		var tk task.Task
		a.must("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, SQL: big, Path: filepath.Join(t.TempDir(), name)}, &tk)
		ev.waitFor(60*time.Second, "progress", func(e event) bool {
			var p app.TaskProgressEvent
			if e.Name != app.EventTaskProgress {
				return false
			}
			e.into(t, &p)
			return p.TaskID == tk.ID && p.Progress.Rows > 0
		})
		return tk
	}
	tk := start("c.csv")
	var cur task.Task
	a.must("TaskService.Cancel", api.TaskIDRequest{ID: string(tk.ID)}, &cur)
	if done := settle(t, a, tk.ID, task.Cancelled); !done.Resumable {
		t.Errorf("cancelled: %+v", done)
	}
	a.must("TaskService.Resume", api.TaskIDRequest{ID: string(tk.ID)}, &cur)
	a.must("TaskService.Pause", api.TaskIDRequest{ID: string(tk.ID)}, &cur)
	settle(t, a, tk.ID, task.Paused)
	a.must("TaskService.Resume", api.TaskIDRequest{ID: string(tk.ID)}, &cur)
	var active api.ListTasksResponse
	a.must("TaskService.Active", api.Empty{}, &active)
	if len(active.Items) != 1 || active.Items[0].ID != tk.ID {
		t.Errorf("active: %+v", active.Items)
	}
	a.wantCode("TaskService.Quit", api.QuitTasksRequest{Action: "explode"}, errs.InvalidArgument)
	a.must("TaskService.Quit", api.QuitTasksRequest{Action: task.QuitPause}, nil)
	a.must("TaskService.Get", api.TaskIDRequest{ID: string(tk.ID)}, &cur)
	if cur.State != task.Paused {
		t.Errorf("after quit: %+v", cur)
	}
	a.wantCode("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, SQL: "select 1", Path: filepath.Join(t.TempDir(), "late.csv")}, errs.Conflict)
}

// A task paused by closing the app is still there after a restart and can be resumed.
func TestR2PausedTaskSurvivesARestart(t *testing.T) {
	home := t.TempDir()
	a := start(t, home)
	ev := a.subscribe(app.EventTaskProgress)
	full, _ := sqliteConn(t, a, "full")
	out := filepath.Join(t.TempDir(), "r.csv")
	var tk task.Task
	a.must("TransferService.StartExport", api.ExportRequest{ConnectionID: full.ID, Path: out,
		SQL: `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3000000) SELECT i FROM n`}, &tk)
	ev.waitFor(60*time.Second, "progress", func(e event) bool { return e.Name == app.EventTaskProgress })
	a.stop() // SIGTERM: the app closes and pauses the running task

	b := start(t, home)
	var got task.Task
	b.must("TaskService.Get", api.TaskIDRequest{ID: string(tk.ID)}, &got)
	if got.State != task.Paused || !got.Resumable {
		t.Fatalf("after the restart: %+v", got)
	}
	b.must("TaskService.Cancel", api.TaskIDRequest{ID: string(tk.ID)}, &got) // a paused task can be cancelled for good
	if got.State != task.Cancelled {
		t.Errorf("%+v", got)
	}
}
