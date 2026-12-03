//go:build spike

// Command pgstream is Spike C: can pgx stream 1M rows with flat memory, cancel
// quickly, keep the connection usable after cancel, and carry exact types?
// Run: go run -tags spike ./spikes/pgstream  (needs DBVIEW_SPIKE_PG, a Postgres URL)
package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgtype"
)

const totalRows = 1_000_000

func main() {
	url := os.Getenv("DBVIEW_SPIKE_PG")
	if url == "" {
		fatal(errors.New("set DBVIEW_SPIKE_PG"))
	}
	ctx := context.Background()

	conn := connect(ctx, url, true)
	defer func() { _ = conn.Close(ctx) }()
	setup(ctx, conn)

	fmt.Println("== 1. stream all rows, typed cells, flat memory?")
	streamAll(ctx, conn)

	fmt.Println("== 2. baseline: materialise all rows (what we must NOT do)")
	materialise(ctx, conn)

	fmt.Println("== 3. cancel after 100k rows, cancel-request handler (connection survives?)")
	cancelTest(ctx, url, true)

	fmt.Println("== 4. cancel after 100k rows, pgx default handler")
	cancelTest(ctx, url, false)

	fmt.Println("== 5. slow consumer (pause 3s after 1000 rows): memory flat while paused?")
	slowConsumer(ctx, conn)

	fmt.Println("== 6. type fidelity")
	types(ctx, conn)
}

func connect(ctx context.Context, url string, cancelRequest bool) *pgx.Conn {
	cfg, err := pgx.ParseConfig(url)
	check(err)
	if cancelRequest {
		// Sends a Postgres cancel request instead of closing the socket, so the
		// connection can be reused after a cancelled query.
		cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
			return &pgconn.CancelRequestContextWatcherHandler{
				Conn:               c,
				CancelRequestDelay: 0,
				DeadlineDelay:      5 * time.Second,
			}
		}
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	check(err)
	return conn
}

func setup(ctx context.Context, conn *pgx.Conn) {
	_, err := conn.Exec(ctx, `DROP TABLE IF EXISTS spike_big`)
	check(err)
	_, err = conn.Exec(ctx, fmt.Sprintf(`
		CREATE TABLE spike_big AS
		SELECT g AS id,
		       (9007199254740993 + g)::bigint AS big,
		       (g * 1.2345)::numeric(18,4) AS price,
		       'name-' || g || repeat('x', 20) AS name,
		       now() - (g || ' seconds')::interval AS created,
		       (g %% 2 = 0) AS flag,
		       jsonb_build_object('k', g, 'tags', jsonb_build_array('a','b')) AS payload,
		       decode(md5(g::text), 'hex') AS blob,
		       CASE WHEN g %% 10 = 0 THEN NULL ELSE g::text END AS maybe
		FROM generate_series(1, %d) g`, totalRows))
	check(err)
	_, err = conn.Exec(ctx, `ANALYZE spike_big`)
	check(err)
}

// cell is the shape the core will use: a tagged value, exact for big numbers.
type cell struct {
	kind string // null, int, text, bool, time, bytes, json
	text string
	i    int64
	b    bool
	t    time.Time
	raw  []byte
}

func toCell(v any) cell {
	switch x := v.(type) {
	case nil:
		return cell{kind: "null"}
	case int64:
		return cell{kind: "int", i: x}
	case bool:
		return cell{kind: "bool", b: x}
	case string:
		return cell{kind: "text", text: x}
	case time.Time:
		return cell{kind: "time", t: x}
	case []byte:
		return cell{kind: "bytes", raw: x}
	case pgtype.Numeric:
		b, _ := x.MarshalJSON() // exact decimal text; never a float
		return cell{kind: "text", text: string(b)}
	case map[string]any:
		return cell{kind: "json"}
	default:
		return cell{kind: "text", text: fmt.Sprint(x)}
	}
}

type sampler struct {
	peakInuse atomic.Uint64
	stop      chan struct{}
	done      chan struct{}
}

func startSampler() *sampler {
	s := &sampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		var m runtime.MemStats
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				runtime.ReadMemStats(&m)
				if m.HeapInuse > s.peakInuse.Load() {
					s.peakInuse.Store(m.HeapInuse)
				}
			}
		}
	}()
	return s
}

func (s *sampler) finish() float64 {
	close(s.stop)
	<-s.done
	return float64(s.peakInuse.Load()) / (1 << 20)
}

func streamAll(ctx context.Context, conn *pgx.Conn) {
	runtime.GC()
	s := startSampler()
	start := time.Now()
	rows, err := conn.Query(ctx, `SELECT * FROM spike_big ORDER BY id`)
	check(err)
	var n int
	var first time.Duration
	var sum int64
	for rows.Next() {
		vals, err := rows.Values()
		check(err)
		for _, v := range vals {
			if c := toCell(v); c.kind == "int" {
				sum += c.i & 1
			}
		}
		if n == 0 {
			first = time.Since(start)
		}
		n++
	}
	check(rows.Err())
	el := time.Since(start)
	fmt.Printf("   rows=%d first-row=%v total=%v rate=%.0f rows/s peak-heap=%.1f MiB (checksum %d)\n",
		n, first.Round(time.Millisecond), el.Round(time.Millisecond), float64(n)/el.Seconds(), s.finish(), sum)
}

func materialise(ctx context.Context, conn *pgx.Conn) {
	runtime.GC()
	s := startSampler()
	rows, err := conn.Query(ctx, `SELECT * FROM spike_big`)
	check(err)
	all := make([][]cell, 0, totalRows)
	for rows.Next() {
		vals, err := rows.Values()
		check(err)
		r := make([]cell, len(vals))
		for i, v := range vals {
			r[i] = toCell(v)
		}
		all = append(all, r)
	}
	check(rows.Err())
	fmt.Printf("   rows=%d peak-heap=%.1f MiB\n", len(all), s.finish())
	runtime.KeepAlive(all)
}

func cancelTest(parent context.Context, url string, cancelRequest bool) {
	conn := connect(parent, url, cancelRequest)
	defer func() { _ = conn.Close(parent) }()

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	rows, err := conn.Query(ctx, `SELECT * FROM spike_big ORDER BY id`)
	check(err)
	var n int
	var cancelledAt time.Time
	for rows.Next() {
		n++
		if n == 100_000 {
			cancelledAt = time.Now()
			cancel()
		}
	}
	err = rows.Err()
	fmt.Printf("   stopped after %d rows, %v after cancel, err=%v\n", n, time.Since(cancelledAt).Round(time.Millisecond), shortErr(err))

	var one int
	pingStart := time.Now()
	perr := conn.QueryRow(parent, `SELECT 1`).Scan(&one)
	if perr != nil {
		fmt.Printf("   connection reusable after cancel: NO (%v)\n", shortErr(perr))
		return
	}
	fmt.Printf("   connection reusable after cancel: YES (next query %v)\n", time.Since(pingStart).Round(time.Millisecond))
}

func slowConsumer(ctx context.Context, conn *pgx.Conn) {
	runtime.GC()
	s := startSampler()
	rows, err := conn.Query(ctx, `SELECT * FROM spike_big ORDER BY id`)
	check(err)
	var n int
	var before, during float64
	for rows.Next() {
		_, err := rows.Values()
		check(err)
		n++
		if n == 1000 {
			var m runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m)
			before = float64(m.HeapInuse) / (1 << 20)
			time.Sleep(3 * time.Second) // the consumer stops pulling
			runtime.GC()
			runtime.ReadMemStats(&m)
			during = float64(m.HeapInuse) / (1 << 20)
			rows.Close() // abandon the rest; the driver must drain or cancel
			break
		}
	}
	fmt.Printf("   heap before pause=%.1f MiB, after 3s pause=%.1f MiB, peak=%.1f MiB, close err=%v\n", before, during, s.finish(), shortErr(rows.Err()))
}

func types(ctx context.Context, conn *pgx.Conn) {
	rows, err := conn.Query(ctx, `SELECT id, big, price, created, flag, payload, blob, maybe,
		ARRAY[1,2,3] AS arr, 'x'::name AS nm, 1.5::float8 AS f, '{"a":1}'::json AS j
		FROM spike_big WHERE id IN (1, 10) ORDER BY id`)
	check(err)
	fields := rows.FieldDescriptions()
	for rows.Next() {
		vals, err := rows.Values()
		check(err)
		for i, v := range vals {
			c := toCell(v)
			fmt.Printf("   %-8s go=%-18T cell=%s", fields[i].Name, v, c.kind)
			if c.kind == "int" && math.Abs(float64(c.i)) > 1<<53 {
				fmt.Printf(" (> 2^53: must travel as string, value %d)", c.i)
			}
			if c.kind == "text" {
				fmt.Printf(" %q", trunc(c.text))
			}
			fmt.Println()
		}
		fmt.Println("   --")
	}
	check(rows.Err())
}

func trunc(s string) string {
	if len(s) > 30 {
		return s[:30] + "…"
	}
	return s
}

func shortErr(err error) string {
	if err == nil {
		return "nil"
	}
	return trunc(err.Error())
}

func check(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "spike failed:", err)
	os.Exit(1)
}
