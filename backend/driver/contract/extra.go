package contract

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

func productOf(t *testing.T, s driver.Session) string {
	t.Helper()
	info, err := s.ServerInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return info.Product
}

const typeTable = "contract_ty"

// typeRoundTrip stores each value in a temporary table and reads it back.
func typeRoundTrip(t *testing.T, h Harness) {
	s := h.Open(t, false)
	cases := append(append([]TypeCase{}, typeCases(flavorOf(productOf(t, s)))...), h.Types...)
	if len(cases) == 0 {
		t.Skip("no type cases for this product")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			h.skipIf(t, c.Needs)
			for _, q := range c.Setup {
				mustRun(t, s, q)
			}
			t.Cleanup(func() {
				_, _, _ = run(t, s, "DROP TABLE IF EXISTS "+typeTable)
				for _, q := range c.Teardown {
					_, _, _ = run(t, s, q)
				}
			})
			mustRun(t, s, "DROP TABLE IF EXISTS "+typeTable)
			mustRun(t, s, "CREATE TEMPORARY TABLE "+typeTable+" (c "+c.Column+")")
			mustRun(t, s, "INSERT INTO "+typeTable+" VALUES ("+c.Literal+")")
			cols, rows, err := run(t, s, "SELECT c FROM "+typeTable)
			if err != nil || len(rows) != 1 || len(rows[0]) != 1 || len(cols) != 1 {
				t.Fatalf("read back: %v %v %v", cols, rows, err)
			}
			got := rows[0][0]
			if c.Check != nil {
				if msg := c.Check(got); msg != "" {
					t.Fatal(msg)
				}
				return
			}
			if msg := same(c.Want, got); msg != "" {
				t.Fatal(msg)
			}
		})
	}
}

// uncommittedIsolation: a row inserted in an open transaction is invisible to
// every other session until commit, and gone for good after a rollback.
func uncommittedIsolation(t *testing.T, h Harness) {
	h.skipIf(t, Isolation)
	w, r := h.Open(t, false), h.Open(t, true)
	t.Cleanup(func() { _, _, _ = run(t, w, "ROLLBACK"); _, _, _ = run(t, w, "DELETE FROM "+Table+" WHERE a >= 20") })
	mustRun(t, w, "BEGIN")
	mustRun(t, w, "INSERT INTO "+Table+" VALUES (20, 'twenty')")
	if n := count(t, w); n != 3 {
		t.Fatalf("the writer must see its own row: %d rows", n)
	}
	if n := count(t, r); n != 2 {
		t.Fatalf("a dirty read: the other session sees %d rows", n)
	}
	mustRun(t, w, "ROLLBACK")
	if n := count(t, r); n != 2 {
		t.Fatalf("after rollback the other session sees %d rows", n)
	}
	if n := count(t, w); n != 2 {
		t.Fatalf("after rollback the writer sees %d rows", n)
	}
}

// openMissing: a read-only open of something that is not there fails with a
// clear code and creates nothing.
func openMissing(t *testing.T, h Harness) {
	if h.OpenMissing == nil {
		t.Skip("the harness has no missing target")
	}
	err := h.OpenMissing(t)
	if code := errs.CodeOf(err); code != errs.NotFound && code != errs.ConnFailed {
		t.Fatalf("want NOT_FOUND or CONN_FAILED, got %v", err)
	}
}

// sharedSession: many goroutines start statements on one session. Exactly one
// at a time may hold it; the rest get SESSION_BUSY. Run with -race.
func sharedSession(t *testing.T, h Harness) {
	s := h.Open(t, true)
	const workers, rounds = 8, 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	var problems []string
	won := 0
	note := func(f string, a ...any) { mu.Lock(); problems = append(problems, fmt.Sprintf(f, a...)); mu.Unlock() }
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 'x'"})
				if err != nil {
					if errs.CodeOf(err) != errs.SessionBusy {
						note("unexpected error %v", err)
					}
					continue
				}
				rows, _, err := cur.Next(10)
				if err != nil || len(rows) != 1 || rows[0][0].Text != "x" {
					note("wrong rows %v %v", rows, err)
				}
				_ = cur.Close()
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, p := range problems {
		t.Error(p)
	}
	if won == 0 {
		t.Error("no goroutine ever got the session")
	}
	alive(t, s)
}

// concurrentSessions: separate sessions work at the same time without
// disturbing each other, including one that is cancelled mid-stream.
func concurrentSessions(t *testing.T, h Harness) {
	const workers = 6
	sessions := make([]driver.Session, workers)
	for i := range sessions {
		sessions[i] = h.Open(t, true)
	}
	var wg sync.WaitGroup
	errc := make(chan error, workers)
	for i, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errc <- func() error {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				for round := 0; round < 5; round++ {
					cur, err := s.Query(ctx, driver.Statement{SQL: h.Huge})
					if err != nil {
						return err
					}
					rows, _, err := cur.Next(100)
					if err != nil || len(rows) != 100 {
						_ = cur.Close()
						return fmt.Errorf("worker %d: %d rows, %v", i, len(rows), err)
					}
					if i == 0 {
						cancel() // one worker cancels while the others carry on
						_ = cur.Close()
						return nil
					}
					_ = cur.Close()
					n := 0
					c2, err := s.Query(ctx, driver.Statement{SQL: "SELECT count(*) FROM " + Table})
					if err != nil {
						return err
					}
					r2, _, err := c2.Next(1)
					_ = c2.Close()
					if err != nil || len(r2) != 1 {
						return fmt.Errorf("worker %d count: %v %v", i, r2, err)
					}
					n = int(r2[0][0].Int)
					if n < 2 {
						return fmt.Errorf("worker %d saw %d fixture rows", i, n)
					}
				}
				return nil
			}()
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Error(err)
		}
	}
	for i, s := range sessions {
		if i > 0 {
			alive(t, s)
		}
	}
}

// largeSQL returns, per product, one statement with these cells: 200,000 bytes
// of two-byte characters, a 100,000-byte binary value, a text of exactly
// MaxCellBytes, and a short text.
func largeSQL(product string) string {
	switch flavorOf(product) {
	case flavorPG:
		return "SELECT repeat('é', 100000), decode(repeat('00', 100000), 'hex'), repeat('a', 65536), 'short'"
	case flavorMySQL:
		return "SELECT REPEAT('é', 100000), CAST(REPEAT('a', 100000) AS BINARY), REPEAT('a', 65536), 'short'"
	case flavorSQLite:
		return "SELECT replace(hex(zeroblob(50000)), '0', 'é'), zeroblob(100000), replace(hex(zeroblob(32768)), '0', 'a'), 'short'"
	}
	return ""
}

func largeCells(t *testing.T, h Harness) {
	s := h.Open(t, true)
	q := largeSQL(productOf(t, s))
	if q == "" {
		t.Skip("no large-value statement for this product")
	}
	_, rows, err := run(t, s, q)
	if err != nil || len(rows) != 1 || len(rows[0]) != 4 {
		t.Fatalf("%v %v", rows, err)
	}
	big, blob, exact, short := rows[0][0], rows[0][1], rows[0][2], rows[0][3]
	if !big.Truncated || big.Size != 200000 || len(big.Text) > domain.MaxCellBytes || len(big.Text) < domain.MaxCellBytes-3 {
		t.Errorf("long text: truncated %v, size %d, kept %d bytes", big.Truncated, big.Size, len(big.Text))
	}
	if !utf8.ValidString(big.Text) || strings.Trim(big.Text, "é") != "" {
		t.Error("the cut must fall on a character boundary and keep the content")
	}
	if !blob.Truncated || blob.Size != 100000 || !strings.HasPrefix(blob.Text, `\x`) || len(blob.Text) > 2*domain.MaxCellBytes+2 {
		t.Errorf("long bytes: truncated %v, size %d, shown %d chars", blob.Truncated, blob.Size, len(blob.Text))
	}
	if exact.Truncated || len(exact.Text) != domain.MaxCellBytes {
		t.Errorf("a value exactly at the limit must stay whole: truncated %v, %d bytes", exact.Truncated, len(exact.Text))
	}
	if short.Truncated || short.Text != "short" {
		t.Errorf("short text: %+v", short)
	}
}

// cursorMisuse: closing twice, reading after close and reading after the end
// never panic, never return rows, and never break the session.
func cursorMisuse(t *testing.T, h Harness) {
	s := h.Open(t, true)
	ctx := context.Background()

	cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT 1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = cur.Columns()
	if err := cur.Close(); err != nil {
		t.Errorf("first Close: %v", err)
	}
	if err := cur.Close(); err != nil {
		t.Errorf("second Close must be harmless: %v", err)
	}
	if rows, _, _ := cur.Next(10); len(rows) != 0 {
		t.Errorf("Next after Close returned %d rows", len(rows))
	}
	_ = cur.Columns()
	_, _ = cur.RowsAffected()
	alive(t, s)

	// A cursor read to its end stays at its end.
	cur, err = s.Query(ctx, driver.Statement{SQL: "SELECT 1"})
	if err != nil {
		t.Fatal(err)
	}
	for done := false; !done; {
		if _, done, err = cur.Next(10); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if rows, done, err := cur.Next(10); len(rows) != 0 || !done || err != nil {
			t.Errorf("Next after the end: %d rows, done %v, %v", len(rows), done, err)
		}
	}
	_ = cur.Close()
	_ = cur.Close()
	alive(t, s)

	// Closing a cursor before reading anything from a huge result frees the session at once.
	cur, err = s.Query(ctx, driver.Statement{SQL: h.Huge})
	if err != nil {
		t.Fatal(err)
	}
	_ = cur.Close()
	alive(t, s)

	// A failed statement leaves nothing behind.
	if _, _, err := run(t, s, "SELEC 1"); err == nil {
		t.Error("a syntax error must be reported")
	}
	alive(t, s)

	// Using a closed session is an error, not a panic or a hang.
	extra := h.Open(t, true)
	if err := extra.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if cur, err := extra.Query(ctx, driver.Statement{SQL: "SELECT 1"}); err == nil {
		// Some drivers report it on the first read instead of at Query.
		if rows, _, err := cur.Next(10); err == nil || len(rows) != 0 {
			t.Errorf("a closed session must fail: %v rows, %v", len(rows), err)
		}
		_ = cur.Close()
	}
	_ = extra.Close()
}
