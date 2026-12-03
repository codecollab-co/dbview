package transfer_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/transfer"
)

func TestBulkModePostgresCopyAndMultiRowElsewhere(t *testing.T) {
	eachTarget(t, func(t *testing.T, r *rig) {
		r.drop("bk")
		r.sql(fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY, name text, note text, amount decimal(12,2), at timestamp, blob_ %s)", r.q("bk"), map[bool]string{true: "bytea", false: "blob"}[r.dialect == domain.DialectPostgres]))
		var b strings.Builder
		b.WriteString("id,name,note,amount,at,blob_\n")
		for i := 1; i <= 2500; i++ {
			fmt.Fprintf(&b, "%d,\"n,%d\",\"line\nbreak \\N \"\"q\"\" %d\",%d.5,2024-01-02 03:04:05,\\x00ff%02x\n", i, i, i, i, i%256)
		}
		b.WriteString("2501,,,,,\n") // empty unquoted = NULL
		file := writeFile(t, "bk.csv", b.String())
		d := r.imp(transfer.ImportSpec{Table: "bk", Path: file, Bulk: true})
		res := result[transfer.ImportResult](t, d)
		wantMode := "insert"
		if r.dialect == domain.DialectPostgres {
			wantMode = "copy"
		}
		if res.Written != 2501 || res.Mode != wantMode {
			t.Errorf("%+v", res)
		}
		got := r.sql(fmt.Sprintf("SELECT name, note FROM %s WHERE id = 7", r.q("bk")))
		if got[0][0] != "n,7" || got[0][1] != "line\nbreak \\N \"q\" 7" {
			t.Errorf("%q", got)
		}
		if nulls := r.sql(fmt.Sprintf("SELECT count(*) FROM %s WHERE name IS NULL AND amount IS NULL AND at IS NULL", r.q("bk")))[0][0]; nulls != "1" {
			t.Errorf("null row: %s", nulls)
		}
		// A duplicate in bulk mode is reported (with its row, via the row-by-row retry), and the batch is not half-applied.
		d2, err := r.a.Transfer.StartImport(r.ctx, transfer.ImportSpec{Connection: r.conn.ID, Table: "bk", Path: file, Bulk: true, Caller: guard.CallerCLI, Approved: true})
		fin := r.wait(d2, err)
		if fin.State != task.Failed || !strings.Contains(fin.Error.Message, "Row 1") {
			t.Errorf("duplicate in bulk: %+v", fin.Error)
		}
		if c := r.count("bk"); c != "2501" {
			t.Errorf("rows after the failed bulk import: %s", c)
		}
	})
}

// peakHeap samples the heap while f runs and returns the highest value in MB (the Go heap in use, the memory a flat stream keeps small).
func peakHeap(f func()) float64 {
	runtime.GC()
	done := make(chan struct{})
	peak := make(chan uint64, 1)
	go func() {
		var m runtime.MemStats
		var max uint64
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > max {
				max = m.HeapInuse
			}
			select {
			case <-done:
				peak <- max
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	f()
	close(done)
	return float64(<-peak) / (1 << 20)
}

// The million-row tests: export then import 1M rows under a memory ceiling. On PostgreSQL only (it loads a million rows in
// seconds); set DBVIEW_TEST_BIG=1 to also run SQLite, and the race build uses 100k rows.
func TestMillionRowsExportAndImportKeepMemoryFlat(t *testing.T) {
	n := scale(1_000_000, 100_000)
	targets := []target{allTargetsByName(t, "postgres")}
	var file string
	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeFull)
			r.drop("big_src", "big_dst")
			create := "CREATE TABLE %s (id bigint PRIMARY KEY, name text, amount numeric(12,2), at timestamp, note text)"
			r.sql(fmt.Sprintf(create, r.q("big_src")))
			r.sql(fmt.Sprintf(create, r.q("big_dst")))
			r.sql(fmt.Sprintf(`INSERT INTO %s SELECT g, 'name ' || g, (g %% 100000) / 100.0, timestamp '2024-01-01' + (g %% 86400) * interval '1 second', 'a note, with "quotes" and a long enough tail to matter ' || g FROM generate_series(1, %d) g`, r.q("big_src"), n))
			file = filepath.Join(os.TempDir(), "dbview-r2-big.csv.gz")
			t.Cleanup(func() { _ = os.Remove(file) })
			_ = os.Remove(file)
			var exp, imp task.Task
			mbExport := peakHeap(func() {
				exp = r.export(transfer.ExportSpec{Table: "big_src", Path: file, Options: transfer.ExportOptions{Gzip: true}})
			})
			er := result[transfer.ExportResult](t, exp)
			if er.Rows != int64(n) {
				t.Fatalf("exported %d rows", er.Rows)
			}
			mbImport := peakHeap(func() {
				imp = r.imp(transfer.ImportSpec{Table: "big_dst", Path: file, Bulk: true})
			})
			ir := result[transfer.ImportResult](t, imp)
			if ir.Written != int64(n) || r.count("big_dst") != fmt.Sprint(n) {
				t.Fatalf("imported %+v", ir)
			}
			if same := r.sql(`SELECT count(*) FROM big_src s JOIN big_dst d USING (id) WHERE s.name = d.name AND s.amount = d.amount AND s.at = d.at AND s.note = d.note`)[0][0]; same != fmt.Sprint(n) {
				t.Errorf("rows that match: %s of %d", same, n)
			}
			fi, _ := os.Stat(file)
			t.Logf("%d rows: export %.1f s (%.0f rows/s), peak heap %.0f MB; import %.1f s, peak heap %.0f MB; gzip file %.0f MB",
				n, secs(exp), float64(n)/secs(exp), mbExport, secs(imp), mbImport, float64(fi.Size())/(1<<20))
			if mbExport > 200 || mbImport > 250 {
				t.Errorf("memory is not flat: export %.0f MB, import %.0f MB", mbExport, mbImport)
			}
		})
	}
}

func secs(t task.Task) float64 {
	if t.StartedAt == nil || t.FinishedAt == nil {
		return 0
	}
	return t.FinishedAt.Sub(*t.StartedAt).Seconds()
}

// With DBVIEW_TEST_BIG=1 the same file is also loaded into MySQL, MariaDB and SQLite (slow: minutes).
func TestMillionRowsImportElsewhere(t *testing.T) {
	if os.Getenv("DBVIEW_TEST_BIG") == "" {
		t.Skip("set DBVIEW_TEST_BIG=1 to load a million rows into MySQL, MariaDB and SQLite")
	}
	n := scale(1_000_000, 100_000)
	pg := allTargetsByName(t, "postgres").rig(t, domain.ModeFull)
	pg.drop("big_src")
	pg.sql(fmt.Sprintf("CREATE TABLE %s (id bigint PRIMARY KEY, name text, amount numeric(12,2), at timestamp, note text)", pg.q("big_src")))
	pg.sql(fmt.Sprintf(`INSERT INTO %s SELECT g, 'name ' || g, (g %% 100000) / 100.0, timestamp '2024-01-01' + (g %% 86400) * interval '1 second', 'a note, with "quotes" and a long enough tail to matter ' || g FROM generate_series(1, %d) g`, pg.q("big_src"), n))
	file := out(t, "big.csv.gz")
	pg.export(transfer.ExportSpec{Table: "big_src", Path: file, Options: transfer.ExportOptions{Gzip: true}})
	for _, tg := range allTargets() {
		if tg.name == "postgres" {
			continue
		}
		t.Run(tg.name, func(t *testing.T) {
			r := tg.rig(t, domain.ModeFull)
			r.drop("big_dst")
			r.sql(fmt.Sprintf("CREATE TABLE %s (id bigint PRIMARY KEY, name text, amount decimal(12,2), at datetime, note text)", r.q("big_dst")))
			var imp task.Task
			mb := peakHeap(func() { imp = r.imp(transfer.ImportSpec{Table: "big_dst", Path: file, Bulk: true}) })
			if r.count("big_dst") != fmt.Sprint(n) {
				t.Fatalf("rows: %s", r.count("big_dst"))
			}
			t.Logf("%s: %d rows in %.1f s (%.0f rows/s), peak heap %.0f MB", tg.name, n, secs(imp), float64(n)/secs(imp), mb)
			if mb > 250 {
				t.Errorf("memory is not flat: %.0f MB", mb)
			}
		})
	}
}
