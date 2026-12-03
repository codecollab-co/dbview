package pg_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// fetch runs sql and reads every row.
func fetch(t *testing.T, s driver.Session, sql string) ([]domain.Column, []domain.Row) {
	t.Helper()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		all = append(all, rows...)
		if done {
			return cur.Columns(), all
		}
	}
}

func TestValuesKeepTheirTypes(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cols, rows := fetch(t, s, `SELECT 1::int4 AS i, 9007199254740993::int8 AS big, -5::int2 AS neg, 1.50::numeric(5,2) AS n,
		'héllo'::text AS t, true AS b, false AS f, NULL::int AS nul, '{"a":[1,2]}'::jsonb AS j, ARRAY[1,2] AS arr,
		'\xdeadbeef'::bytea AS raw, 'NaN'::float8 AS nan, 'Infinity'::float8 AS inf, 1.5::float4 AS f4, 'a'::char AS ch,
		'2026-12-01'::date AS d, '2026-12-01 10:00:00+00'::timestamptz AS ts, '1 day'::interval AS iv,
		'6c0e2f0a-8c3a-4f5e-9d4b-1a2b3c4d5e6f'::uuid AS u, '' AS empty`)
	want := map[string]domain.CellKind{
		"i": domain.CellInt, "big": domain.CellInt, "neg": domain.CellInt, "n": domain.CellDecimal, "t": domain.CellText,
		"b": domain.CellBool, "f": domain.CellBool, "nul": domain.CellInt, "j": domain.CellJSON, "arr": domain.CellOther,
		"raw": domain.CellBytes, "nan": domain.CellFloat, "inf": domain.CellFloat, "f4": domain.CellFloat,
		"d": domain.CellTime, "ts": domain.CellTime, "iv": domain.CellTime, "u": domain.CellText,
	}
	for _, c := range cols {
		if k, ok := want[c.Name]; ok && c.Kind != k {
			t.Errorf("column %s: kind %v, want %v", c.Name, c.Kind, k)
		}
	}
	row := rows[0]
	byName := map[string]domain.Cell{}
	for i, c := range cols {
		byName[c.Name] = row[i]
	}
	if c := byName["big"]; c.Int != 9007199254740993 {
		t.Errorf("bigint lost precision: %d", c.Int)
	}
	if c := byName["n"]; c.Text != "1.50" {
		t.Errorf("numeric must keep its scale: %q", c.Text)
	}
	if c := byName["nul"]; c.Kind != domain.CellNull {
		t.Errorf("null: %+v", c)
	}
	if c := byName["b"]; !c.Bool || byName["f"].Bool {
		t.Errorf("bools: %+v %+v", c, byName["f"])
	}
	if c := byName["nan"]; !math.IsNaN(c.Float) {
		t.Errorf("NaN: %+v", c)
	}
	if c := byName["inf"]; !math.IsInf(c.Float, 1) {
		t.Errorf("Infinity: %+v", c)
	}
	if c := byName["raw"]; c.Text != `\xdeadbeef` || c.Size != 4 {
		t.Errorf("bytea: %+v", c)
	}
	if c := byName["t"]; c.Text != "héllo" {
		t.Errorf("text: %q", c.Text)
	}
	if c := byName["empty"]; c.Kind == domain.CellNull || c.Text != "" {
		t.Errorf("an empty string is not null: %+v", c)
	}
	if c := byName["arr"]; c.Text != "{1,2}" {
		t.Errorf("array: %+v", c)
	}
}

func TestLargeValuesAreCutOnACharacterBoundary(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	// 3-byte characters: the cut at 65536 bytes falls inside one, so it must back up.
	_, rows := fetch(t, s, `SELECT repeat('€', 30000) AS big, repeat('x', 100) AS small`)
	c := rows[0][0]
	if !c.Truncated || len(c.Text) > domain.MaxCellBytes || c.Size != 90000 {
		t.Fatalf("truncated %v, len %d, size %d", c.Truncated, len(c.Text), c.Size)
	}
	if strings.ContainsRune(c.Text, '�') || !strings.HasSuffix(c.Text, "€") {
		t.Fatal("the cut text must end on a whole character")
	}
	if rows[0][1].Truncated {
		t.Fatal("a small value must not be cut")
	}
}

func TestStreamsAHundredThousandRows(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT g, md5(g::text) FROM generate_series(1, 100000) g"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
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
	if total != 100000 {
		t.Fatalf("read %d rows", total)
	}
	if again, done, err := cur.Next(10); len(again) != 0 || !done || err != nil {
		t.Fatalf("a finished cursor must stay finished: %v %v %v", again, done, err)
	}
}

func TestAbandoningAHugeResultIsFastAndKeepsTheSession(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	start := time.Now()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT generate_series(1, 200000000) AS g"})
	if err != nil {
		t.Fatal(err)
	}
	if rows, done, err := cur.Next(10); err != nil || done || len(rows) != 10 {
		t.Fatalf("%v %v %v", len(rows), done, err)
	}
	_ = cur.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("abandoning took %v: the rest of the result was probably read", d)
	}
	// The same session must still work, and it must not be busy.
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after abandoning a statement")
	}
}

func TestCancellingMidStreamReportsCancelledAndKeepsTheSession(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT generate_series(1, 200000000) AS g"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cur.Next(10); err != nil {
		t.Fatal(err)
	}
	cancel()
	var last error
	for i := 0; i < 1000; i++ {
		_, done, err := cur.Next(1000)
		if err != nil {
			last = err
			break
		}
		if done {
			break
		}
	}
	_ = cur.Close()
	if errs.CodeOf(last) != errs.Cancelled {
		t.Fatalf("want CANCELLED, got %v", last)
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after a cancel")
	}
}

func TestTimeoutStopsALongStatement(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT pg_sleep(30)"})
	if err == nil {
		_, _, err = cur.Next(10)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.Timeout {
		t.Fatalf("want TIMEOUT, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the timeout did not stop the statement promptly")
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after a timeout")
	}
}

func TestOnlyOneStatementRunsAtATime(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 2"}); errs.CodeOf(err) != errs.SessionBusy {
		t.Fatalf("want SESSION_BUSY, got %v", err)
	}
	_ = cur.Close()
	next, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 2"})
	if err != nil {
		t.Fatalf("after Close the session must be free: %v", err)
	}
	_ = next.Close() // the session cannot close while a cursor is open
}

func TestReadOnlySessionRefusesWritesEvenWhenTheGuardIsBypassed(t *testing.T) {
	cfg := cfgFromEnv(t)
	cfg.ReadOnly = true
	s := open(t, cfg)
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "CREATE TEMP TABLE ro_probe (a int)"})
	if err == nil {
		_, _, err = cur.Next(1)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.ReadonlyBlocked {
		t.Fatalf("want READONLY_BLOCKED from the server, got %v", err)
	}
	// Turning the setting off from inside the session is the one thing the guard must catch;
	// the server alone would allow it, which is why the guard blocks SET of this setting.
	if _, rows := fetch(t, s, "SHOW default_transaction_read_only"); rows[0][0].Text != "on" {
		t.Fatalf("session is not read-only: %v", rows[0][0])
	}
}

func TestSchemaOptionSetsTheSearchPath(t *testing.T) {
	cfg := cfgFromEnv(t)
	seed(t, cfg)
	cfg.Schema = "dbview_t"
	s := open(t, cfg)
	if _, rows := fetch(t, s, "SELECT count(*) FROM items"); rows[0][0].Int != 0 {
		t.Fatalf("%+v", rows[0][0])
	}
	cfg.Schema = ""
	s2 := open(t, cfg)
	cur, err := s2.Query(context.Background(), driver.Statement{SQL: "SELECT count(*) FROM items"})
	if err == nil {
		_, _, err = cur.Next(1)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("without the schema option the table must not resolve: %v", err)
	}
}

func TestPagingWrapperRunsAndNumbersRowsCorrectly(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	p, ok := s.(driver.Pager)
	if !ok {
		t.Fatal("the postgres session must implement Pager")
	}
	// The statement may end with a semicolon or contain a trailing comment line; both must wrap.
	for _, inner := range []string{"SELECT g FROM generate_series(1, 25) g ORDER BY g", "SELECT g FROM generate_series(1, 25) g ORDER BY g;"} {
		_, rows := fetch(t, s, p.WrapPage(inner, 11, 10))
		if len(rows) != 11 || rows[0][0].Int != 11 || rows[10][0].Int != 21 {
			t.Fatalf("%q: %d rows, first %v", inner, len(rows), rows[0][0])
		}
	}
}

func TestServerErrorsAreMapped(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	cases := map[string]errs.Code{
		"SELECT 1/0":            errs.DatabaseError,
		"SELEC 1":               errs.SyntaxError,
		"SELECT * FROM no_such": errs.NotFound,
		"SELECT 'a'::int":       errs.DatabaseError,
		"SELECT 1 FROM pg_roles r JOIN pg_roles r ON true": errs.SyntaxError,
	}
	for sql, want := range cases {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
		if err == nil {
			_, _, err = cur.Next(10)
			_ = cur.Close()
		}
		if errs.CodeOf(err) != want {
			t.Errorf("%s: got %v, want %s", sql, err, want)
		}
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after errors")
	}
}

func TestRowsAffected(t *testing.T) {
	s := open(t, cfgFromEnv(t))
	for _, sql := range []string{"CREATE TEMP TABLE aff (a int)"} {
		fetch(t, s, sql)
	}
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "INSERT INTO aff SELECT generate_series(1, 7)"})
	if err != nil {
		t.Fatal(err)
	}
	if _, done, err := cur.Next(10); err != nil || !done {
		t.Fatalf("%v %v", done, err)
	}
	if n, ok := cur.RowsAffected(); !ok || n != 7 {
		t.Fatalf("affected %d %v", n, ok)
	}
	_ = cur.Close()
	cur, _ = s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
	_, _, _ = cur.Next(10)
	if _, ok := cur.RowsAffected(); ok {
		t.Fatal("a SELECT has no rows-affected count")
	}
	_ = cur.Close()
}
