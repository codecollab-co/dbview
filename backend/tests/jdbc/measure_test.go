package jdbc_test

import (
	"context"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/driver"
)

// rssMB returns the resident memory of the sidecar started from jar.
func rssMB(t *testing.T, jar string) int {
	t.Helper()
	pids, _ := exec.Command("pgrep", "-f", jar).Output() // #nosec G204 -- test helper
	pid := strings.Fields(string(pids))
	if len(pid) == 0 {
		t.Fatal("no sidecar")
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", pid[0]).Output() // #nosec G204 -- pid comes from pgrep
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return kb / 1024
}

func percentile(d []time.Duration, p float64) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[int(float64(len(d)-1)*p)]
}

// TestMeasure records the Spike D numbers. It runs only when DBVIEW_BRIDGE_MEASURE=1:
//
//	DBVIEW_BRIDGE_MEASURE=1 go test -count=1 -v -run TestMeasure ./tests/jdbc
func TestMeasure(t *testing.T) {
	if os.Getenv("DBVIEW_BRIDGE_MEASURE") == "" {
		t.Skip("set DBVIEW_BRIDGE_MEASURE=1 to measure")
	}
	jar := copyJar(t)
	b := newBridge(jar, nil)
	t.Cleanup(b.Close)
	ctx := context.Background()

	start := time.Now()
	ver, err := b.Java(ctx) // starts the process and waits for hello
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("java %s: process start to hello %v", ver, time.Since(start))
	t.Logf("sidecar resident memory after hello: %d MB", rssMB(t, jar))

	start = time.Now()
	s := openH2(t, b) // loads the driver jar, opens a connection
	t.Logf("load H2 driver and open a connection: %v", time.Since(start))
	t.Logf("resident memory with H2 open: %d MB", rssMB(t, jar))

	var ping []time.Duration
	for i := 0; i < 2000; i++ {
		t0 := time.Now()
		if err := s.Ping(ctx); err != nil {
			t.Fatal(err)
		}
		ping = append(ping, time.Since(t0))
	}
	t.Logf("ping round trip: p50 %v, p99 %v", percentile(ping, 0.5), percentile(ping, 0.99))

	var sel []time.Duration
	for i := 0; i < 1000; i++ {
		t0 := time.Now()
		cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT 1"})
		if err != nil {
			t.Fatal(err)
		}
		_, _, _ = cur.Next(10)
		_ = cur.Close()
		sel = append(sel, time.Since(t0))
	}
	t.Logf("SELECT 1 (execute, read, close): p50 %v, p99 %v", percentile(sel, 0.5), percentile(sel, 0.99))

	for _, n := range []int{1_000_000} {
		t0 := time.Now()
		cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT \"X\", 'row ' || \"X\", \"X\" * 1.5 FROM SYSTEM_RANGE(1, " + strconv.Itoa(n) + ")"})
		if err != nil {
			t.Fatal(err)
		}
		first := time.Since(t0)
		total := 0
		for done := false; !done; {
			r, d, err := cur.Next(1000)
			if err != nil {
				t.Fatal(err)
			}
			total += len(r)
			done = d
		}
		_ = cur.Close()
		el := time.Since(t0)
		t.Logf("%d rows of 3 columns: first batch after %v, total %v, %.0f rows/s", total, first, el, float64(total)/el.Seconds())
	}
	t.Logf("resident memory after streaming 1M rows: %d MB (heap capped at 512 MB)", rssMB(t, jar))

	_ = s.Close()
}
