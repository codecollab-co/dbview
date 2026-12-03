// Package sqlite_test runs the SQLite driver against real files. It needs no server.
package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/sqlite"
)

// newDB creates a database file with a few tables and returns its path.
func newDB(t *testing.T) string {
	t.Helper()
	return newDBAt(t, filepath.Join(t.TempDir(), "app.db"))
}

func newDBAt(t *testing.T, path string) string {
	t.Helper()
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`
		CREATE TABLE items (a INTEGER NOT NULL, b TEXT NOT NULL DEFAULT 'x', c NUMERIC, d DATETIME, PRIMARY KEY (b, a));
		CREATE VIEW items_v AS SELECT a, b FROM items;
		CREATE TABLE "Odd Name" (id INTEGER PRIMARY KEY, g INTEGER GENERATED ALWAYS AS (id * 2) VIRTUAL);
		CREATE TABLE parent (id INTEGER PRIMARY KEY);
		CREATE TABLE child (id INTEGER PRIMARY KEY, p INTEGER REFERENCES parent(id));
		CREATE TABLE uniq (u TEXT UNIQUE);
		CREATE TABLE auto (id INTEGER PRIMARY KEY AUTOINCREMENT, v TEXT);
		INSERT INTO items VALUES (1, 'one', 1.5, '2024-01-05'), (2, 'two', NULL, '2024-01-05 10:30:00');`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func cfg(path string, readOnly bool) driver.OpenConfig {
	return driver.OpenConfig{Database: path, ReadOnly: readOnly}
}

func open(t *testing.T, c driver.OpenConfig) driver.Session {
	t.Helper()
	s, err := sqlite.Driver{}.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func fetch(t *testing.T, s driver.Session, q string) ([]domain.Column, []domain.Row) {
	t.Helper()
	cols, rows, err := tryFetch(s, q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return cols, rows
}

func tryFetch(s driver.Session, q string) ([]domain.Column, []domain.Row, error) {
	cur, err := s.Query(context.Background(), driver.Statement{SQL: q})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		all = append(all, rows...)
		if err != nil {
			return cur.Columns(), all, err
		}
		if done {
			return cur.Columns(), all, nil
		}
	}
}

func TestOpenRefusesWhatIsNotADatabaseFile(t *testing.T) {
	dir := t.TempDir()
	notDB := filepath.Join(dir, "text.db")
	if err := os.WriteFile(notDB, []byte(strings.Repeat("this is not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		want       errs.Code
	}{
		{"missing", filepath.Join(dir, "nope.db"), errs.NotFound},
		{"folder", dir, errs.InvalidArgument},
		{"text file", notDB, errs.ConnFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sqlite.Driver{}.Open(context.Background(), cfg(tc.path, false))
			if errs.CodeOf(err) != tc.want {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "nope.db")); err == nil {
		t.Fatal("opening a missing path must not create the file")
	}
}

func TestPathsWithUrlCharactersWork(t *testing.T) {
	for _, name := range []string{"with space.db", "q?mark.db", "hash#tag.db", "per%cent.db", "ünï.db"} {
		t.Run(name, func(t *testing.T) {
			path := newDBAt(t, filepath.Join(t.TempDir(), name))
			s := open(t, cfg(path, true))
			if _, rows := fetch(t, s, "SELECT count(*) FROM items"); rows[0][0].Int != 2 {
				t.Fatalf("%+v", rows)
			}
		})
	}
}

func TestPingAndVersion(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	if err := s.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, err := s.ServerInfo(context.Background())
	if err != nil || info.Product != "SQLite" || !strings.HasPrefix(info.Version, "3.") {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestMetadata(t *testing.T) {
	path := newDB(t)
	m := open(t, cfg(path, true)).Meta()
	ctx := context.Background()

	cats, err := m.Catalogs(ctx)
	if err != nil || len(cats) != 1 || cats[0].Name != path {
		t.Fatalf("catalogs %+v %v", cats, err)
	}
	schemas, err := m.Schemas(ctx)
	if err != nil || len(schemas) < 1 || schemas[0].Name != "main" || schemas[0].System {
		t.Fatalf("schemas %+v %v", schemas, err)
	}
	names := func(kind domain.ObjectKind) []string {
		refs, err := m.Objects(ctx, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(refs))
		for i, r := range refs {
			if r.Schema != "main" || r.Kind != kind {
				t.Fatalf("bad ref %+v", r)
			}
			out[i] = r.Name
		}
		return out
	}
	tables := names(domain.KindTable)
	want := []string{"Odd Name", "auto", "child", "items", "parent", "uniq"}
	if strings.Join(tables, ",") != strings.Join(want, ",") {
		t.Fatalf("tables %v, want %v (sqlite_sequence and sqlite_autoindex must be hidden)", tables, want)
	}
	if views := names(domain.KindView); len(views) != 1 || views[0] != "items_v" {
		t.Fatalf("views %v", views)
	}
	if seq := names(domain.KindSequence); len(seq) != 0 {
		t.Fatalf("sequences %v", seq)
	}
	if _, err := m.Objects(ctx, "", domain.ObjectKind("bogus")); errs.CodeOf(err) != errs.NotSupported {
		t.Fatalf("want NOT_SUPPORTED, got %v", err)
	}
}

func TestTableDetail(t *testing.T) {
	m := open(t, cfg(newDB(t), true)).Meta()
	ctx := context.Background()
	d, err := m.Table(ctx, domain.ObjectRef{Name: "items", Kind: domain.KindTable})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Columns) != 4 || d.Columns[0].Name != "a" || d.Columns[0].Nullable || d.Columns[1].Default != "'x'" || !d.Columns[2].Nullable || d.Columns[0].TypeName != "integer" {
		t.Fatalf("%+v", d.Columns)
	}
	if strings.Join(d.PrimaryKey, ",") != "b,a" {
		t.Fatalf("the key is in key order, not column order: %v", d.PrimaryKey)
	}
	odd, err := m.Table(ctx, domain.ObjectRef{Name: "Odd Name", Kind: domain.KindTable})
	if err != nil || len(odd.Columns) != 2 || odd.Columns[1].Name != "g" {
		t.Fatalf("generated column must be listed: %+v %v", odd, err)
	}
	if v, err := m.Table(ctx, domain.ObjectRef{Name: "items_v", Kind: domain.KindView}); err != nil || len(v.Columns) != 2 {
		t.Fatalf("view: %+v %v", v, err)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Name: "nope"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Schema: "other", Name: "items"}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("want NOT_FOUND for an unknown schema, got %v", err)
	}
}

func TestValuesKeepTheirTypes(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	cols, rows := fetch(t, s, `SELECT 1 AS i, 9223372036854775807 AS big, 1.5 AS f, 'héllo' AS s, x'00ff' AS b, NULL AS n, 1e308*10 AS inf,
		(SELECT d FROM items WHERE a = 1) AS day, (SELECT d FROM items WHERE a = 2) AS stamp, json('{"a":1}') AS j`)
	r := rows[0]
	check := func(i int, kind domain.CellKind, text string) {
		t.Helper()
		if r[i].Kind != kind || (text != "" && r[i].Text != text) {
			t.Errorf("column %s: kind %s text %q, want %s %q", cols[i].Name, r[i].Kind, r[i].Text, kind, text)
		}
	}
	check(0, domain.CellInt, "")
	if r[0].Int != 1 || r[1].Int != 9223372036854775807 || r[2].Float != 1.5 {
		t.Errorf("numbers %+v", r[:3])
	}
	check(3, domain.CellText, "héllo")
	check(4, domain.CellBytes, `\x00ff`)
	check(5, domain.CellNull, "")
	if r[6].Kind != domain.CellFloat {
		t.Errorf("inf: %+v", r[6])
	}
	check(7, domain.CellTime, "2024-01-05")
	check(8, domain.CellTime, "2024-01-05 10:30:00")
	check(9, domain.CellText, `{"a":1}`)

	// Directly from a DATETIME column the library hands over a time, shown in SQLite's own style.
	_, rows = fetch(t, s, "SELECT d FROM items ORDER BY a")
	if rows[0][0].Kind != domain.CellTime || rows[0][0].Text != "2024-01-05" || rows[1][0].Text != "2024-01-05 10:30:00" {
		t.Fatalf("%+v", rows)
	}
	if cols, _ := fetch(t, s, "SELECT a, b, c, d FROM items"); cols[0].Kind != domain.CellInt || cols[1].Kind != domain.CellText || cols[3].Kind != domain.CellTime || cols[2].Kind != domain.CellOther {
		t.Fatalf("column kinds %+v", cols)
	}
}

func TestLargeValuesAreCutOnACharacterBoundary(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	_, rows := fetch(t, s, `SELECT replace(hex(zeroblob(15000)), '00', '€€') AS big, 'x' AS small, zeroblob(70000) AS bin`)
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
	if b := rows[0][2]; !b.Truncated || b.Size != 70000 || len(b.Text) != 2+2*domain.MaxCellBytes {
		t.Fatalf("binary cut: truncated %v size %d len %d", b.Truncated, b.Size, len(b.Text))
	}
}

const (
	hundredK = "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 100000) SELECT n, hex(randomblob(8)) FROM s"
	// A result that is far larger than anyone reads: a hundred million rows.
	huge = "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s) SELECT n, hex(randomblob(50)) FROM s"
)

func TestStreamsAHundredThousandRows(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	cur, err := s.Query(context.Background(), driver.Statement{SQL: hundredK})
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
	s := open(t, cfg(newDB(t), true))
	start := time.Now()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: huge})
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
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after abandoning a statement")
	}
}

func TestCancellingMidStreamReportsCancelledAndKeepsTheSession(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: huge})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cur.Next(10); err != nil {
		t.Fatal(err)
	}
	cancel()
	var last error
	for i := 0; i < 5000; i++ {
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

// slow does a lot of work before its first row: 400 million steps, many seconds.
const slow = "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 400000000) SELECT max(n) FROM s"

func TestTimeoutStopsALongStatement(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	cur, err := s.Query(ctx, driver.Statement{SQL: slow})
	if err == nil {
		_, _, err = cur.Next(10)
		_ = cur.Close()
	}
	if errs.CodeOf(err) != errs.Timeout {
		t.Fatalf("want TIMEOUT, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("the timeout did not stop the statement promptly: %v", time.Since(start))
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after a timeout")
	}
}

func TestOnlyOneStatementRunsAtATime(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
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
	_ = next.Close()
}

func TestReadOnlySessionRefusesWritesEvenWhenTheGuardIsBypassed(t *testing.T) {
	path := newDB(t)
	s := open(t, cfg(path, true))
	for _, q := range []string{
		"INSERT INTO items VALUES (9, 'z', 1, NULL)", "DELETE FROM items", "DROP TABLE items", "CREATE TABLE x (a)",
		"PRAGMA query_only = OFF", // the Guard blocks this, and the file is opened read-only anyway
	} {
		_, _, err := tryFetch(s, q)
		if q == "PRAGMA query_only = OFF" {
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			if _, _, err := tryFetch(s, "DELETE FROM items"); errs.CodeOf(err) != errs.ReadonlyBlocked {
				t.Fatalf("after switching query_only off a write must still fail with READONLY_BLOCKED, got %v", err)
			}
			continue
		}
		if errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Errorf("%s: want READONLY_BLOCKED, got %v", q, err)
		}
	}
	if _, rows := fetch(t, s, "SELECT count(*) FROM items"); rows[0][0].Int != 2 {
		t.Fatalf("the data changed: %+v", rows)
	}
}

func TestReadWriteSessionPersistsChangesAndEnforcesForeignKeys(t *testing.T) {
	path := newDB(t)
	s := open(t, cfg(path, false))
	if _, _, err := tryFetch(s, "INSERT INTO parent VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tryFetch(s, "INSERT INTO child VALUES (1, 2)"); errs.CodeOf(err) != errs.ConstraintViolation {
		t.Fatalf("foreign keys must be enforced: %v", err)
	}
	_ = s.Close()
	again := open(t, cfg(path, true))
	if _, rows := fetch(t, again, "SELECT count(*) FROM parent"); rows[0][0].Int != 1 {
		t.Fatalf("the insert was not saved: %+v", rows)
	}
}

func TestPagingWrapperRunsAndNumbersRowsCorrectly(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	pager, ok := s.(driver.Pager)
	if !ok {
		t.Fatal("the session must be a Pager")
	}
	q := pager.WrapPage("SELECT a FROM items ORDER BY a;", 1, 1)
	if _, rows := fetch(t, s, q); len(rows) != 1 || rows[0][0].Int != 2 {
		t.Fatalf("%q -> %+v", q, rows)
	}
}

func TestDatabaseErrorsAreMapped(t *testing.T) {
	s := open(t, cfg(newDB(t), false))
	for _, tc := range []struct {
		sql  string
		want errs.Code
	}{
		{"SELECT * FROM nope", errs.NotFound},
		{"SELECT nope FROM items", errs.NotFound},
		{"SELEC 1", errs.SyntaxError},
		{"SELECT 1 +", errs.SyntaxError},
		{"INSERT INTO uniq VALUES ('a'), ('a')", errs.ConstraintViolation},
		{"INSERT INTO items (a, b) VALUES (NULL, 'q')", errs.ConstraintViolation},
		{"SELECT abs(1, 2, 3)", errs.DatabaseError},
	} {
		_, _, err := tryFetch(s, tc.sql)
		if errs.CodeOf(err) != tc.want {
			t.Errorf("%s: want %s, got %v", tc.sql, tc.want, err)
		}
	}
	if _, rows := fetch(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable after errors")
	}
}

func TestRowsAffected(t *testing.T) {
	s := open(t, cfg(newDB(t), false))
	run := func(q string) (int64, bool) {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: q})
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer func() { _ = cur.Close() }()
		for {
			_, done, err := cur.Next(100)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			if done {
				break
			}
		}
		return cur.RowsAffected()
	}
	for _, tc := range []struct {
		sql string
		n   int64
		ok  bool
	}{
		{"INSERT INTO uniq VALUES ('a'), ('b'), ('c')", 3, true},
		{"UPDATE uniq SET u = u || 'x' WHERE u <> 'c'", 2, true},
		{"DELETE FROM uniq", 3, true},
		{"DELETE FROM uniq", 0, true},
		{"CREATE TABLE z (a)", 0, false},
		{"SELECT 1", 0, false},
	} {
		if n, ok := run(tc.sql); n != tc.n || ok != tc.ok {
			t.Errorf("%s: got %d %v, want %d %v", tc.sql, n, ok, tc.n, tc.ok)
		}
	}
	// RETURNING gives rows, not a count.
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "INSERT INTO uniq VALUES ('r') RETURNING u"})
	if err != nil {
		t.Fatal(err)
	}
	rows, _, _ := cur.Next(10)
	_ = cur.Close()
	if len(cur.Columns()) != 1 || len(rows) != 1 || rows[0][0].Text != "r" {
		t.Fatalf("%+v %+v", cur.Columns(), rows)
	}
}

// laterStepSlow returns a row at once and the second only after slowSteps of work.
var laterStepSlow = fmt.Sprintf("WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x<%[1]d) SELECT x FROM c WHERE x = 1 OR x = %[1]d", slowSteps)

// The library cannot interrupt a statement after its first row is ready. This one returns a row at once and
// then spends seconds finding the second, so the cancel has to be answered without waiting for it.
func TestCancelIsAnsweredEvenWhenALaterStepIsSlow(t *testing.T) {
	s := open(t, cfg(newDB(t), true))
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: laterStepSlow})
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	start := time.Now()
	_, done, err := cur.Next(10)
	if errs.CodeOf(err) != errs.Cancelled || !done {
		t.Fatalf("want CANCELLED and done, got %v %v", done, err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the cancel took %v to be answered", d)
	}
	_ = cur.Close()

	// The statement is still stopping, so the session is honest about being busy, and then recovers.
	if _, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"}); errs.CodeOf(err) != errs.SessionBusy {
		t.Fatalf("want SESSION_BUSY while the step finishes, got %v", err)
	}
	deadline := time.Now().Add(120 * time.Second)
	for {
		if _, rows, err := tryFetch(s, "SELECT 'alive'"); err == nil {
			if rows[0][0].Text != "alive" {
				t.Fatal("wrong result")
			}
			return
		} else if errs.CodeOf(err) != errs.SessionBusy || time.Now().After(deadline) {
			t.Fatalf("the session did not recover: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestClosingASessionThatIsStillStoppingDoesNotBlock(t *testing.T) {
	path := newDB(t)
	s, err := sqlite.Driver{}.Open(context.Background(), cfg(path, true))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: laterStepSlow})
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	_, _, _ = cur.Next(10)
	_ = cur.Close()
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Close blocked for %v", d)
	}
}
