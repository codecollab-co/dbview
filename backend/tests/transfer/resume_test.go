package transfer_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/secret"
)

func scale(normal, race int) int {
	if raceBuild {
		return race
	}
	return normal
}

// bigCSV writes n rows: id, name, amount.
func bigCSV(t *testing.T, n int) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("id,name,amount\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%d,name %d,%d.%02d\n", i, i, i%1000, i%100)
	}
	return writeFile(t, "big.csv", b.String())
}

func (r *rig) bigTable(name string) {
	r.drop(name)
	r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY, name varchar(50), amount decimal(12,2))", r.q(name)))
}

func (r *rig) count(table string) string { return r.sql("SELECT count(*) FROM " + r.q(table))[0][0] }

// crashPair is two apps over one data folder: the first "crashes", the second recovers.
type crashPair struct {
	a1, a2 *app.App
	home   string
	conn   domain.Connection
	r1, r2 *rig
}

func newCrashPair(t *testing.T, tg target) *crashPair {
	t.Helper()
	home, sec := t.TempDir(), secret.NewMemory()
	opts := app.Options{Home: home, Secrets: sec, Tasks: task.Options{Heartbeat: 20 * time.Millisecond, StaleAfter: 400 * time.Millisecond, FlushEvery: 20 * time.Millisecond}}
	a1, err := app.OpenWith(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a1.Close() })
	c := tg.open(t, a1, domain.ModeFull)
	a2, err := app.OpenWith(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a2.Close() })
	return &crashPair{a1: a1, a2: a2, home: home, conn: c,
		r1: &rig{t: t, a: a1, ctx: context.Background(), conn: c, dialect: tg.dialect},
		r2: &rig{t: t, a: a2, ctx: context.Background(), conn: c, dialect: tg.dialect}}
}

// waitRows blocks until the task reports at least n rows of progress.
func waitRows(t *testing.T, a *app.App, id domain.TaskID, n int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		tk, err := a.Tasks.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if tk.Progress.Rows >= n {
			return
		}
		if tk.State != task.Running && tk.State != task.Queued {
			t.Fatalf("task ended (%s) before reaching %d rows: %+v", tk.State, n, tk.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no progress to %d rows", n)
}

func TestImportCrashThenResumeLoadsEveryRowOnce(t *testing.T) {
	n := scale(60000, 15000)
	for _, tg := range allTargets() {
		t.Run(tg.name, func(t *testing.T) {
			p := newCrashPair(t, tg)
			p.r1.bigTable("cr")
			file := bigCSV(t, n)
			tk, err := p.a1.Transfer.StartImport(p.r1.ctx, transfer.ImportSpec{Connection: p.conn.ID, Table: "cr", Path: file, BatchSize: 200, Caller: guard.CallerCLI, Approved: true})
			if err != nil {
				t.Fatal(err)
			}
			waitRows(t, p.a1, tk.ID, 1500)
			p.a1.Tasks.Abandon() // the process "dies": no state is written
			part := p.r2.count("cr")
			if part == "0" || part == fmt.Sprint(n) {
				t.Fatalf("the crash should land mid-way, but %s of %d rows are there", part, n)
			}
			// The second app sees the task as running until its heartbeat is stale, then as failed and resumable.
			var got task.Task
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if got, err = p.a2.Tasks.Get(p.r2.ctx, tk.ID); err != nil {
					t.Fatal(err)
				}
				if got.State == task.Failed {
					break
				}
			}
			if got.State != task.Failed || !got.Resumable || got.Error.Message != "The app closed while the task was running." {
				t.Fatalf("after the crash: %+v", got)
			}
			if _, err := p.a2.Tasks.Resume(p.r2.ctx, tk.ID); err != nil {
				t.Fatal(err)
			}
			done := p.r2.wait(got, nil)
			if done.State != task.Succeeded {
				t.Fatalf("resume: %+v", done.Error)
			}
			if c := p.r2.count("cr"); c != fmt.Sprint(n) {
				t.Errorf("rows after resume: %s, want %d", c, n)
			}
			sum := p.r2.sql("SELECT sum(id), min(id), max(id) FROM " + p.r2.q("cr"))[0]
			if want := fmt.Sprint(int64(n) * int64(n+1) / 2); sum[0] != want || sum[1] != "1" || sum[2] != fmt.Sprint(n) {
				t.Errorf("sum %v, want %s", sum, want)
			}
			res := result[transfer.ImportResult](t, done)
			if res.Rows != int64(n) || res.Written+res.Skipped != int64(n) || res.Bad != 0 {
				t.Errorf("%+v", res)
			}
		})
	}
}

func TestResumeRefusesAFileThatChanged(t *testing.T) {
	r := sqliteTarget().rig(t, domain.ModeFull)
	r.bigTable("ch")
	file := bigCSV(t, scale(40000, 10000))
	tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "ch", Path: file, BatchSize: 100, Caller: guard.CallerCLI, Approved: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRows(t, r.a, tk.ID, 500)
	if err := r.a.Tasks.Cancel(r.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, r.a.Tasks, tk.ID, task.Cancelled)
	partial := r.count("ch")
	if partial == "0" {
		t.Fatal("nothing was loaded before the cancel")
	}
	if err := appendToFile(file, "99999999,extra,1.00\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.Tasks.Resume(r.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	d := r.wait(tk, nil)
	if d.State != task.Failed || !strings.Contains(d.Error.Message, "changed") {
		t.Errorf("a changed file: %+v", d.Error)
	}
	if r.count("ch") != partial {
		t.Errorf("rows changed after the refused resume")
	}
}

func TestImportCancelMidwayThenResumeCompletes(t *testing.T) {
	n := scale(50000, 12000)
	eachTarget(t, func(t *testing.T, r *rig) {
		r.bigTable("cm")
		file := bigCSV(t, n)
		tk, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "cm", Path: file, BatchSize: 100, Caller: guard.CallerCLI, Approved: true})
		if err != nil {
			t.Fatal(err)
		}
		waitRows(t, r.a, tk.ID, 1000)
		if err := r.a.Tasks.Cancel(r.ctx, tk.ID); err != nil {
			t.Fatal(err)
		}
		c := waitState(t, r.a.Tasks, tk.ID, task.Cancelled)
		part := r.count("cm")
		if part == "0" || part == fmt.Sprint(n) || !c.Resumable {
			t.Fatalf("cancelled with %s rows, resumable %v", part, c.Resumable)
		}
		if _, err := r.a.Tasks.Resume(r.ctx, tk.ID); err != nil {
			t.Fatal(err)
		}
		if d := r.wait(tk, nil); d.State != task.Succeeded {
			t.Fatalf("%+v", d.Error)
		}
		if got := r.count("cm"); got != fmt.Sprint(n) {
			t.Errorf("rows: %s, want %d", got, n)
		}
	})
}

func TestRunFileCrashResumeContinuesAtTheNextStatement(t *testing.T) {
	n := scale(8000, 4000)
	p := newCrashPair(t, sqliteTarget())
	p.r1.drop("rfr")
	var b strings.Builder
	b.WriteString("CREATE TABLE rfr (id INTEGER PRIMARY KEY, v TEXT);\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "INSERT INTO rfr VALUES (%d, 'row %d');\n", i, i)
	}
	file := writeFile(t, "big.sql", b.String())
	tk, err := p.a1.Transfer.StartRunFile(p.r1.ctx, transfer.RunFileSpec{Connection: p.conn.ID, Path: file, Caller: guard.CallerCLI, Approved: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRows(t, p.a1, tk.ID, 1500)
	p.a1.Tasks.Abandon()
	var got task.Task
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		got, _ = p.a2.Tasks.Get(p.r2.ctx, tk.ID)
		if got.State == task.Failed {
			break
		}
	}
	if got.State != task.Failed {
		t.Fatalf("%+v", got)
	}
	if _, err := p.a2.Tasks.Resume(p.r2.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	// The statements after the last checkpoint run twice; duplicates among them count as already done.
	d := p.r2.wait(got, nil)
	if d.State != task.Succeeded {
		t.Fatalf("resume: %+v", d.Error)
	}
	if c := p.r2.count("rfr"); c != fmt.Sprint(n) {
		t.Errorf("rows: %s, want %d", c, n)
	}
	if res := result[transfer.RunFileResult](t, d); res.Skipped == 0 || res.Failed != 0 {
		t.Logf("replay window: %+v", res) // the crash may fall exactly on a checkpoint, so no repeats is also fine
	}
}
