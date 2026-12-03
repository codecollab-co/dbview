package stress_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/driver"
)

func median(d []time.Duration) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

// TestBench measures connect time, first-row latency, 1M-row throughput and peak
// heap, and writes a markdown table to the file named by DBVIEW_BENCH_OUT.
// scripts/bench/run.sh sets it. Without it the test is skipped.
func TestBench(t *testing.T) {
	out := os.Getenv("DBVIEW_BENCH_OUT")
	if out == "" {
		t.Skip("DBVIEW_BENCH_OUT is not set; run scripts/bench/run.sh")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Measured %s on %s/%s, %d CPUs, Go %s. Medians of 15 runs; the stream reads in batches of 1000 and keeps nothing.\n\n",
		time.Now().Format("2006-01-02"), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
	b.WriteString("| Database | Connect (ms) | First row (ms) | Stream rows | Stream time (s) | Rows per second | Peak heap (MB) |\n|---|---|---|---|---|---|---|\n")
	for _, tg := range targets(t) {
		var connect, first []time.Duration
		for i := 0; i < 15; i++ {
			s0 := time.Now()
			s, err := tg.open(t)
			if err != nil {
				t.Fatal(err)
			}
			connect = append(connect, time.Since(s0))
			s1 := time.Now()
			cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := cur.Next(1); err != nil {
				t.Fatal(err)
			}
			first = append(first, time.Since(s1))
			_ = cur.Close()
			_ = s.Close()
		}
		s, err := tg.open(t)
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		var m runtime.MemStats
		var peak uint64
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
			if total%50000 < 1000 {
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
			if done {
				break
			}
		}
		el := time.Since(start)
		_ = cur.Close()
		_ = s.Close()
		fmt.Fprintf(&b, "| %s | %.1f | %.2f | %d | %.2f | %.0f | %d |\n", tg.name,
			float64(median(connect).Microseconds())/1000, float64(median(first).Microseconds())/1000, total, el.Seconds(), float64(total)/el.Seconds(), peak/mb)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o600); err != nil { //nolint:gosec // out is a developer-set path for a report file
		t.Fatal(err)
	}
	t.Log("\n" + b.String())
}
