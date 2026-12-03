// Package contract is the test suite every driver must pass. A driver's own test
// package builds a Harness for a real database of its type and calls Run; a
// database type may be ticked as supported only when Run passes against it.
//
// It lives outside _test files so every driver's tests can import it.
package contract

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Table is the fixture table every harness creates in the session's default
// schema: (a integer NOT NULL, b text NOT NULL, PRIMARY KEY (b, a)) holding the
// rows (1, 'one') and (2, 'two').
const Table = "contract_items"

// Harness connects the suite to one database.
type Harness struct {
	// Open returns a session on a database that holds the fixture table. Writes
	// made by the suite are undone by the suite itself.
	Open func(t *testing.T, readOnly bool) driver.Session
	// WrongPassword tries to open with a wrong password and returns the error.
	// Nil for file databases, which have no password.
	WrongPassword func(t *testing.T) error
	// Stream100k returns at least 100,000 rows.
	Stream100k string
	// Huge returns far more rows than any test reads, and streams them.
	Huge string
	// Slow runs for about thirty seconds unless cancelled.
	Slow string
	// Product is the product name ServerInfo must report.
	Product string
	// Unsupported lists what this database type cannot do, each with the reason.
	// The tests that need a feature skip and print the reason.
	Unsupported map[Feature]string
	// Types adds type round-trip cases to the built-in list for the product.
	Types []TypeCase
	// NameCase maps a lower-case name the suite writes (an unquoted identifier) to the
	// form the database stores it in, for databases that fold names to upper case
	// (Oracle, HSQLDB): pass strings.ToUpper. Nil keeps names as written. Names read
	// back from the database are always compared without case.
	NameCase func(string) string
	// OpenMissing opens a read-only session on a file or database that does not
	// exist and returns the error. Nil skips the test. It must not create the target.
	OpenMissing func(t *testing.T) error
	// Meta is the SQL of the metadata fixture for a product the suite has no built-in SQL for (see MetaFixture).
	Meta *MetaFixture
}

// name returns the stored form of an unquoted identifier.
func (h Harness) name(s string) string {
	if h.NameCase == nil {
		return s
	}
	return h.NameCase(s)
}

// skipIf skips the test when the harness declares f unsupported.
func (h Harness) skipIf(t *testing.T, f Feature) {
	t.Helper()
	if f == "" {
		return
	}
	if why, no := h.Unsupported[f]; no {
		t.Skipf("%s is unsupported: %s", f, why)
	}
}

// Run executes the whole suite as subtests of t.
func Run(t *testing.T, h Harness) {
	for _, c := range []struct {
		name string
		fn   func(*testing.T, Harness)
	}{
		{"ping and version", pingAndVersion},
		{"wrong password", wrongPassword},
		{"metadata walk", metadataWalk},
		{"values keep their types", valueTypes},
		{"stream 100k rows", stream100k},
		{"abandoning a huge result", abandonHuge},
		{"cancel in the middle", cancelMidStream},
		{"timeout", timeout},
		{"one statement at a time", oneAtATime},
		{"paging", paging},
		{"rows affected", rowsAffected},
		{"errors are mapped", errorMapping},
		{"transactions", transactions},
		{"read-only session", readOnly},
		{"types round trip", typeRoundTrip},
		{"uncommitted rows stay private", uncommittedIsolation},
		{"read-only open of a missing target", openMissing},
		{"one session used from many goroutines", sharedSession},
		{"concurrent sessions", concurrentSessions},
		{"large cells are cut", largeCells},
		{"cursor misuse", cursorMisuse},
		{"table metadata", tableMetadata},
		{"object lists", objectLists},
		{"column search", columnSearch},
		{"ddl round trip", ddlRoundTrip},
	} {
		t.Run(c.name, func(t *testing.T) { c.fn(t, h) })
	}
}

// run reads a statement to its end.
func run(t *testing.T, s driver.Session, sql string) ([]domain.Column, []domain.Row, error) {
	t.Helper()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		all = append(all, rows...)
		if err != nil || done {
			return cur.Columns(), all, err
		}
	}
}

func mustRun(t *testing.T, s driver.Session, sql string) []domain.Row {
	t.Helper()
	_, rows, err := run(t, s, sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return rows
}

func count(t *testing.T, s driver.Session) int64 {
	t.Helper()
	return mustRun(t, s, "SELECT count(*) FROM "+Table)[0][0].Int
}

func alive(t *testing.T, s driver.Session) {
	t.Helper()
	if rows := mustRun(t, s, "SELECT 'alive'"); rows[0][0].Text != "alive" {
		t.Fatal("the session is unusable")
	}
}

func pingAndVersion(t *testing.T, h Harness) {
	s := h.Open(t, true)
	if err := s.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, err := s.ServerInfo(context.Background())
	if err != nil || info.Product != h.Product || info.Version == "" {
		t.Fatalf("%+v %v", info, err)
	}
}

func wrongPassword(t *testing.T, h Harness) {
	if h.WrongPassword == nil {
		t.Skip("no password for this type")
	}
	if err := h.WrongPassword(t); errs.CodeOf(err) != errs.AuthFailed {
		t.Fatalf("want AUTH_FAILED, got %v", err)
	}
}

func metadataWalk(t *testing.T, h Harness) {
	ctx := context.Background()
	m := h.Open(t, true).Meta()
	if cats, err := m.Catalogs(ctx); err != nil || len(cats) == 0 {
		t.Fatalf("catalogs: %v %v", cats, err)
	}
	if schemas, err := m.Schemas(ctx); err != nil || len(schemas) == 0 {
		t.Fatalf("schemas: %v %v", schemas, err)
	}
	refs, err := m.Objects(ctx, "", domain.KindTable)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range refs {
		found = found || strings.EqualFold(r.Name, Table)
	}
	if !found {
		t.Fatalf("%s is missing from the table list %v", Table, refs)
	}
	d, err := m.Table(ctx, domain.ObjectRef{Name: h.name(Table), Kind: domain.KindTable})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Columns) != 2 || !strings.EqualFold(d.Columns[0].Name, "a") || d.Columns[0].Nullable || !strings.EqualFold(d.Columns[1].Name, "b") {
		t.Fatalf("columns %+v", d.Columns)
	}
	if !strings.EqualFold(strings.Join(d.PrimaryKey, ","), "b,a") {
		t.Fatalf("the key is in key order: %v", d.PrimaryKey)
	}
	if _, err := m.Table(ctx, domain.ObjectRef{Name: h.name("contract_no_such"), Kind: domain.KindTable}); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
}

func valueTypes(t *testing.T, h Harness) {
	s := h.Open(t, true)
	cols, rows, err := run(t, s, "SELECT 42 AS i, 'héllo' AS s, NULL AS n, '' AS e")
	if err != nil {
		t.Fatal(err)
	}
	r := rows[0]
	if len(cols) != 4 || !strings.EqualFold(cols[0].Name, "i") || !strings.EqualFold(cols[3].Name, "e") {
		t.Fatalf("columns %+v", cols)
	}
	if r[0].Kind != domain.CellInt || r[0].Int != 42 {
		t.Errorf("integer: %+v", r[0])
	}
	if r[1].Kind != domain.CellText || r[1].Text != "héllo" {
		t.Errorf("text: %+v", r[1])
	}
	if r[2].Kind != domain.CellNull {
		t.Errorf("NULL: %+v", r[2])
	}
	if _, nullEmpty := h.Unsupported[EmptyString]; !nullEmpty && (r[3].Kind == domain.CellNull || r[3].Text != "") {
		t.Errorf("an empty string must not become NULL: %+v", r[3])
	}
}

func stream100k(t *testing.T, h Harness) {
	s := h.Open(t, true)
	cur, err := s.Query(context.Background(), driver.Statement{SQL: h.Stream100k})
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
	if total < 100000 {
		t.Fatalf("read %d rows", total)
	}
	if again, done, err := cur.Next(10); len(again) != 0 || !done || err != nil {
		t.Fatalf("a finished cursor must stay finished: %v %v %v", again, done, err)
	}
}

func abandonHuge(t *testing.T, h Harness) {
	s := h.Open(t, true)
	start := time.Now()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: h.Huge})
	if err != nil {
		t.Fatal(err)
	}
	if rows, done, err := cur.Next(10); err != nil || done || len(rows) != 10 {
		t.Fatalf("%d rows, done %v, %v", len(rows), done, err)
	}
	_ = cur.Close()
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("abandoning took %v: the rest of the result was probably read", d)
	}
	alive(t, s)
}

func cancelMidStream(t *testing.T, h Harness) {
	s := h.Open(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	cur, err := s.Query(ctx, driver.Statement{SQL: h.Huge})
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
	alive(t, s)
}

func timeout(t *testing.T, h Harness) {
	s := h.Open(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	cur, err := s.Query(ctx, driver.Statement{SQL: h.Slow})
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
	alive(t, s)
}

func oneAtATime(t *testing.T, h Harness) {
	s := h.Open(t, true)
	cur, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 2"}); errs.CodeOf(err) != errs.SessionBusy {
		t.Fatalf("want SESSION_BUSY, got %v", err)
	}
	_ = cur.Close()
	alive(t, s)
}

func paging(t *testing.T, h Harness) {
	s := h.Open(t, true)
	h.skipIf(t, Paging)
	p, ok := s.(driver.Pager)
	if !ok {
		t.Skip("this type has no paging wrapper (declare Unsupported[Paging] with the reason)")
	}
	for _, inner := range []string{"SELECT a FROM " + Table + " ORDER BY a", "SELECT a FROM " + Table + " ORDER BY a;"} {
		rows := mustRun(t, s, p.WrapPage(inner, 1, 1))
		if len(rows) != 1 || rows[0][0].Int != 2 {
			t.Fatalf("%q: %+v", inner, rows)
		}
	}
	// The wrapper must keep the inner ORDER BY (MariaDB drops it inside a derived table); the fixture holds a=1 and a=2.
	rows := mustRun(t, s, p.WrapPage("SELECT a FROM "+Table+" ORDER BY a DESC", 1, 1))
	if len(rows) != 1 || rows[0][0].Int != 1 {
		t.Fatalf("ORDER BY a DESC, second row: %+v", rows)
	}
}

func rowsAffected(t *testing.T, h Harness) {
	s := h.Open(t, false)
	affected := func(sql string) (int64, bool) {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		defer func() { _ = cur.Close() }()
		for {
			_, done, err := cur.Next(100)
			if err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
			if done {
				return cur.RowsAffected()
			}
		}
	}
	t.Cleanup(func() { _, _, _ = run(t, s, "DELETE FROM "+Table+" WHERE a = 3") })
	if n, ok := affected("INSERT INTO " + Table + " VALUES (3, 'three')"); n != 1 || !ok {
		t.Errorf("insert: %d %v", n, ok)
	}
	if n, ok := affected("DELETE FROM " + Table + " WHERE a = 3"); n != 1 || !ok {
		t.Errorf("delete: %d %v", n, ok)
	}
	if n, ok := affected("DELETE FROM " + Table + " WHERE a = 3"); n != 0 || !ok {
		t.Errorf("delete of nothing: %d %v", n, ok)
	}
	if _, ok := affected("SELECT 1"); ok {
		t.Error("a SELECT has no rows-affected count")
	}
}

func errorMapping(t *testing.T, h Harness) {
	s := h.Open(t, false)
	for sql, want := range map[string]errs.Code{
		"SELEC 1":                        errs.SyntaxError,
		"SELECT * FROM contract_no_such": errs.NotFound,
		"INSERT INTO " + Table + " VALUES (1, 'one')": errs.ConstraintViolation,
	} {
		if _, _, err := run(t, s, sql); errs.CodeOf(err) != want {
			t.Errorf("%s: want %s, got %v", sql, want, err)
		}
	}
	alive(t, s)
	if n := count(t, s); n != 2 {
		t.Fatalf("the fixture changed: %d rows", n)
	}
}

func transactions(t *testing.T, h Harness) {
	s := h.Open(t, false)
	t.Cleanup(func() { _, _, _ = run(t, s, "DELETE FROM "+Table+" WHERE a >= 10") })
	mustRun(t, s, "BEGIN")
	mustRun(t, s, "INSERT INTO "+Table+" VALUES (10, 'ten')")
	if n := count(t, s); n != 3 {
		t.Fatalf("inside the transaction: %d rows", n)
	}
	mustRun(t, s, "ROLLBACK")
	if n := count(t, s); n != 2 {
		t.Fatalf("after rollback: %d rows", n)
	}
	mustRun(t, s, "BEGIN")
	mustRun(t, s, "INSERT INTO "+Table+" VALUES (11, 'eleven')")
	mustRun(t, s, "COMMIT")
	other := h.Open(t, true)
	if n := count(t, other); n != 3 {
		t.Fatalf("a second session must see the committed row: %d rows", n)
	}
}

func readOnly(t *testing.T, h Harness) {
	s := h.Open(t, true)
	for _, sql := range []string{
		"INSERT INTO " + Table + " VALUES (9, 'nine')",
		"DELETE FROM " + Table,
		"DROP TABLE " + Table,
	} {
		if _, _, err := run(t, s, sql); errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Errorf("%s: want READONLY_BLOCKED, got %v", sql, err)
		}
	}
	alive(t, s)
	if n := count(t, s); n != 2 {
		t.Fatalf("the data changed: %d rows", n)
	}
}
