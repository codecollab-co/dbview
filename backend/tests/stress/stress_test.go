// Package stress_test runs the drivers under load and checks that goroutines and
// heap return to where they started: a 1M-row stream, and 100 cancel or abandon
// cycles in parallel. PostgreSQL needs DBVIEW_TEST_PG; SQLite needs nothing.
package stress_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/pg"
	"github.com/codecollab-co/dbview/driver/sqlite"
)

// target is one database under test.
type target struct {
	name string
	open func(t *testing.T) (driver.Session, error)
	// million returns a statement of rows rows (about 1M at full scale).
	million func(rows int) string
	// huge never ends within a test.
	huge string
	rows int
}

func targets(t *testing.T) []target {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stress.db")
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("CREATE TABLE x (a INTEGER)")
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	out := []target{{
		name: "sqlite",
		open: func(t *testing.T) (driver.Session, error) {
			return sqlite.Driver{}.Open(context.Background(), driver.OpenConfig{Database: path, ReadOnly: true})
		},
		million: func(n int) string {
			return "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < " + strconv.Itoa(n) + ") SELECT n, hex(randomblob(8)) FROM s"
		},
		huge: "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s) SELECT n, hex(randomblob(50)) FROM s",
		rows: 1_000_000 / sqliteScale,
	}}
	if raw := os.Getenv("DBVIEW_TEST_PG"); raw != "" {
		pu, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(pu.Port())
		pass, _ := pu.User.Password()
		cfg := driver.OpenConfig{Host: pu.Hostname(), Port: port, User: pu.User.Username(), Secret: domain.Secret(pass), Database: pu.Path[1:], TLS: domain.TLSDisable, ReadOnly: true}
		out = append(out, target{
			name: "pg",
			open: func(t *testing.T) (driver.Session, error) { return pg.Driver{}.Open(context.Background(), cfg) },
			million: func(n int) string {
				return "SELECT generate_series(1, " + strconv.Itoa(n) + ") AS n, md5('x')"
			},
			huge: "SELECT generate_series(1, 2000000000) AS n, md5('x')",
			rows: 1_000_000,
		})
	} else {
		t.Log("DBVIEW_TEST_PG is not set: PostgreSQL stress skipped")
	}
	return out
}

// settle waits for goroutines to finish and returns the count once it stops falling.
func settle() int {
	last := -1
	for i := 0; i < 50; i++ {
		runtime.GC()
		n := runtime.NumGoroutine()
		if n == last {
			return n
		}
		last = n
		time.Sleep(100 * time.Millisecond)
	}
	return last
}

func heapNow() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

const mb = 1 << 20

// over returns how many bytes a is above b (negative when below).
func over(a, b uint64) int64 {
	if a >= b {
		return int64(min(a-b, 1<<62)) //nolint:gosec // clamped to the int64 range
	}
	return -int64(min(b-a, 1<<62)) //nolint:gosec // clamped to the int64 range
}

// TestStreamMillionRows reads a million rows in batches and drops them. The heap
// at its peak must stay close to where it started: rows are streamed, never collected.
func TestStreamMillionRows(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			s, err := tg.open(t)
			if err != nil {
				t.Fatal(err)
			}
			baseG, baseHeap := settle(), heapNow()
			var peak atomic.Uint64
			stop := make(chan struct{})
			var sampler sync.WaitGroup
			sampler.Add(1)
			go func() {
				defer sampler.Done()
				var m runtime.MemStats
				for {
					select {
					case <-stop:
						return
					case <-time.After(20 * time.Millisecond):
						runtime.ReadMemStats(&m)
						if m.HeapAlloc > peak.Load() {
							peak.Store(m.HeapAlloc)
						}
					}
				}
			}()
			start := time.Now()
			cur, err := s.Query(context.Background(), driver.Statement{SQL: tg.million(tg.rows)})
			if err != nil {
				t.Fatal(err)
			}
			total := 0
			for {
				rows, done, err := cur.Next(1000)
				if err != nil {
					t.Fatal(err)
				}
				total += len(rows)
				if done {
					break
				}
			}
			_ = cur.Close()
			close(stop)
			sampler.Wait()
			if total != tg.rows {
				t.Fatalf("read %d rows, want %d", total, tg.rows)
			}
			t.Logf("%s: %d rows in %v, peak heap %d MB over a base of %d MB", tg.name, total, time.Since(start).Round(time.Millisecond), peak.Load()/mb, baseHeap/mb)
			if growth := over(peak.Load(), baseHeap); growth > 96*mb {
				t.Errorf("heap grew by %d MB while streaming", growth/mb)
			}
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			if g := settle(); g > baseG+2 {
				t.Errorf("goroutines: %d before, %d after", baseG, g)
			}
			if after := heapNow(); over(after, baseHeap) > 16*mb {
				t.Errorf("heap after the stream is %d MB over the start", over(after, baseHeap)/mb)
			}
		})
	}
}

// TestCancelAndAbandonCycles runs 100 cycles on parallel sessions. A cycle starts
// a result that never ends, reads a little, then either cancels the context or
// closes the cursor; the session must stay usable. After all cycles and session
// closes, goroutines and heap return to the start.
func TestCancelAndAbandonCycles(t *testing.T) {
	const workers, cycles = 10, 10 // 100 cycles
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			baseG, baseHeap := settle(), heapNow()
			sessions := make([]driver.Session, workers)
			for i := range sessions {
				s, err := tg.open(t)
				if err != nil {
					t.Fatal(err)
				}
				sessions[i] = s
			}
			var wg sync.WaitGroup
			var cancelled, abandoned atomic.Int64
			errc := make(chan error, workers)
			start := time.Now()
			for w, s := range sessions {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for c := 0; c < cycles; c++ {
						ctx, cancel := context.WithCancel(context.Background())
						cur, err := s.Query(ctx, driver.Statement{SQL: tg.huge})
						if err != nil {
							cancel()
							errc <- err
							return
						}
						if rows, _, err := cur.Next(50); err != nil || len(rows) == 0 {
							cancel()
							_ = cur.Close()
							errc <- errOr(err, "no rows from the endless statement")
							return
						}
						if (w+c)%2 == 0 {
							cancel() // the user pressed Stop
							for i := 0; i < 10000; i++ {
								_, done, err := cur.Next(1000)
								if err != nil {
									if errs.CodeOf(err) != errs.Cancelled {
										errc <- err
									}
									break
								}
								if done {
									break
								}
							}
							cancelled.Add(1)
						} else {
							abandoned.Add(1) // the user closed the tab
						}
						_ = cur.Close()
						cancel()
						// The session must be ready again; SQLite may need a moment to finish a read it gave up on.
						deadline := time.Now().Add(10 * time.Second)
						for {
							cc, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
							if err == nil {
								_, _, _ = cc.Next(10)
								_ = cc.Close()
								break
							}
							if errs.CodeOf(err) != errs.SessionBusy || time.Now().After(deadline) {
								errc <- err
								return
							}
							time.Sleep(20 * time.Millisecond)
						}
					}
				}()
			}
			wg.Wait()
			close(errc)
			for err := range errc {
				t.Error(err)
			}
			t.Logf("%s: %d cancelled, %d abandoned in %v", tg.name, cancelled.Load(), abandoned.Load(), time.Since(start).Round(time.Millisecond))
			if cancelled.Load()+abandoned.Load() != workers*cycles {
				t.Errorf("only %d of %d cycles finished", cancelled.Load()+abandoned.Load(), workers*cycles)
			}
			for _, s := range sessions {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}
			if g := settle(); g > baseG+2 {
				t.Errorf("goroutines: %d before, %d after the cycles", baseG, g)
			}
			if after := heapNow(); over(after, baseHeap) > 32*mb {
				t.Errorf("heap after the cycles is %d MB over the start", over(after, baseHeap)/mb)
			}
		})
	}
}

func errOr(err error, msg string) error {
	if err != nil {
		return err
	}
	return errs.New(errs.Internal, msg)
}
