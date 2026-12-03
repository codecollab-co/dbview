package jdbc_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

var nameSeq atomic.Int64

// openH2 opens a session on a fresh in-memory H2 database through b.
func openH2(t *testing.T, b *jdbc.Bridge) driver.Session {
	t.Helper()
	name := "t" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "") + string(rune('a'+nameSeq.Add(1)%26))
	s, err := b.Driver(h2Spec()).Open(context.Background(), driver.OpenConfig{Database: name, User: "sa"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func readAll(t *testing.T, s driver.Session, sql string) ([]domain.Column, []domain.Row) {
	t.Helper()
	cur, err := s.Query(context.Background(), driver.Statement{SQL: sql})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for done := false; !done; {
		var rows []domain.Row
		if rows, done, err = cur.Next(500); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		all = append(all, rows...)
	}
	return cur.Columns(), all
}

// copyJar gives a test its own jar path, so a process of this test can be told apart from every other.
func copyJar(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(testJar)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "bridge-under-test.jar")
	if err := os.WriteFile(p, data, 0o600); err != nil { // #nosec G703 -- a temp dir of this test
		t.Fatal(err)
	}
	return p
}

func newBridge(jar string, mod func(*jdbc.Config)) *jdbc.Bridge {
	cfg := jdbc.Config{JavaHome: testJavaHome, BridgeJar: jar, DriversDir: testDrivers}
	if mod != nil {
		mod(&cfg)
	}
	return jdbc.NewBridge(cfg)
}

// sidecars counts running sidecar processes started from jar.
func sidecars(jar string) int {
	out, _ := exec.Command("pgrep", "-f", jar).Output() // #nosec G204 -- test helper, jar is a temp path
	return len(strings.Fields(string(out)))
}

func signal(t *testing.T, sig, jar string) {
	t.Helper()
	if err := exec.Command("pkill", "-"+sig, "-f", jar).Run(); err != nil { // #nosec G204 -- test helper
		t.Fatalf("pkill -%s: %v", sig, err)
	}
}

func eventually(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("%s did not happen within %v", what, within)
}

func TestJavaMissing(t *testing.T) {
	b := jdbc.NewBridge(jdbc.Config{JavaHome: "/nonexistent/jdk", JavaHomeOnly: true, BridgeJar: testJar, DriversDir: testDrivers})
	_, err := b.Driver(h2Spec()).Open(context.Background(), driver.OpenConfig{Database: "x", User: "sa"})
	e, ok := errs.As(err)
	if !ok || e.Code != errs.JavaMissing || !strings.Contains(e.Hint, "17") || e.NextAction != "install_java" {
		t.Fatalf("want JAVA_MISSING with a hint, got %#v", err)
	}
}

func TestDriverMissing(t *testing.T) {
	b := newBridge(testJar, func(c *jdbc.Config) { c.DriversDir = t.TempDir() })
	t.Cleanup(b.Close)
	_, err := b.Driver(h2Spec()).Open(context.Background(), driver.OpenConfig{Database: "x", User: "sa"})
	e, ok := errs.As(err)
	if !ok || e.Code != errs.DriverMissing || !strings.Contains(e.Hint, "repo1.maven.org") {
		t.Fatalf("want DRIVER_MISSING with the download address, got %#v", err)
	}
}

func TestBridgeJarMissing(t *testing.T) {
	t.Setenv("DBVIEW_BRIDGE_JAR", "")
	b := newBridge("/nonexistent/dbview-bridge.jar", nil)
	_, err := b.Driver(h2Spec()).Open(context.Background(), driver.OpenConfig{Database: "x", User: "sa"})
	if e, ok := errs.As(err); !ok || e.Code != errs.Internal || !strings.Contains(e.Hint, "build.sh") {
		t.Fatalf("want an INTERNAL error that says how to build the jar, got %#v", err)
	}
}

// A field must never be able to add JDBC URL parameters.
func TestURLFieldsAreChecked(t *testing.T) {
	for _, tc := range []struct {
		spec jdbc.Spec
		cfgs []driver.OpenConfig
	}{
		{jdbc.SQLServer, []driver.OpenConfig{{Host: "db;encrypt=false", Port: 1433}, {Host: "", Port: 1433}}},
		{jdbc.Oracle, []driver.OpenConfig{{Host: "db/x", Port: 1521, Database: "s"}, {Host: "db", Port: 1521, Database: "svc?x=1"}, {Host: "db", Port: 1521, Database: "a/b"}}},
	} {
		for _, c := range tc.cfgs {
			if _, err := jdbc.Default.Driver(tc.spec).Open(context.Background(), c); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("%s %+v: want INVALID_ARGUMENT, got %v", tc.spec.Type.ID, c, err)
			}
		}
	}
}

func TestWrongPasswordNeverAppearsInTheError(t *testing.T) {
	db := engines["H2"].newDB(t)
	const secret = "s3cret-needle-9"
	_, err := bridge.Driver(h2Spec()).Open(context.Background(), driver.OpenConfig{Database: db, User: "sa", Secret: secret})
	e, ok := errs.As(err)
	if !ok || e.Code != errs.AuthFailed {
		t.Fatalf("want AUTH_FAILED, got %v", err)
	}
	if all := e.Error() + e.Message + e.Detail + e.Hint; strings.Contains(all, secret) {
		t.Fatalf("the password is in the error: %s", all)
	}
}

func TestUnreachableServerIsConnFailed(t *testing.T) {
	s := jdbc.H2 // the server variant: tcp to a port nobody listens on
	_, err := bridge.Driver(s).Open(context.Background(), driver.OpenConfig{Host: "127.0.0.1", Port: 1, Database: "x", User: "sa"})
	if errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("want CONN_FAILED, got %v", err)
	}
}

func TestCellTypes(t *testing.T) {
	s := openH2(t, bridge)
	cols, rows := readAll(t, s, `SELECT
		9007199254740993 AS big, CAST(1.50 AS DECIMAL(10,2)) AS dec2, CAST(2 AS DECIMAL(10,0)) AS dec0, CAST(0.1 AS DOUBLE) AS dbl,
		CAST(0.1 AS REAL) AS rl, TRUE AS flag, DATE '2026-12-02' AS d, TIMESTAMP '2026-12-02 10:11:12.5' AS ts,
		X'00ff10' AS bin, JSON '{"a":1}' AS js, 'héllo' AS txt, CAST(NULL AS INT) AS nul, ARRAY[1,2] AS arr`)
	want := []struct {
		kind domain.CellKind
		show string
	}{
		{domain.CellInt, "9007199254740993"}, {domain.CellDecimal, "1.50"}, {domain.CellInt, "2"}, {domain.CellFloat, "0.1"},
		{domain.CellFloat, "0.1"}, {domain.CellBool, "true"}, {domain.CellTime, "2026-12-02"}, {domain.CellTime, "2026-12-02 10:11:12.5"},
		{domain.CellBytes, `\x00ff10`}, {domain.CellJSON, ""}, {domain.CellText, "héllo"}, {domain.CellNull, "NULL"}, {domain.CellOther, "[1, 2]"},
	}
	if len(rows) != 1 || len(rows[0]) != len(want) || len(cols) != len(want) {
		t.Fatalf("%d rows, %d cells", len(rows), len(rows[0]))
	}
	for i, w := range want {
		c := rows[0][i]
		if c.Kind != w.kind || (w.show != "" && c.String() != w.show) {
			t.Errorf("%s: got %s %q, want %s %q", cols[i].Name, c.Kind, c, w.kind, w.show)
		}
		if cols[i].Kind == domain.CellNull {
			t.Errorf("column %s has no kind", cols[i].Name)
		}
	}
	if rows[0][0].Int != 9007199254740993 {
		t.Errorf("a bigint above 2^53 lost precision: %d", rows[0][0].Int)
	}
	if !strings.Contains(rows[0][9].Text, `"a"`) {
		t.Errorf("json: %q", rows[0][9].Text)
	}
}

func TestLargeCellsAreCut(t *testing.T) {
	s := openH2(t, bridge)
	_, rows := readAll(t, s, "SELECT REPEAT('é', 100000), CAST(REPEAT('a', 100000) AS VARBINARY), REPEAT('a', 65536), 'short'")
	big, blob, exact, short := rows[0][0], rows[0][1], rows[0][2], rows[0][3]
	if !big.Truncated || big.Size != 100000 || len(big.Text) > domain.MaxCellBytes {
		t.Errorf("text: truncated %v size %d kept %d", big.Truncated, big.Size, len(big.Text))
	}
	if !blob.Truncated || blob.Size != 100000 || !strings.HasPrefix(blob.Text, `\x`) {
		t.Errorf("bytes: truncated %v size %d", blob.Truncated, blob.Size)
	}
	if exact.Truncated || len(exact.Text) != domain.MaxCellBytes || short.Truncated {
		t.Errorf("exact %v/%d, short %v", exact.Truncated, len(exact.Text), short.Truncated)
	}
}

func TestMetadata(t *testing.T) {
	s := openH2(t, bridge)
	ctx := context.Background()
	readAll(t, s, "CREATE TABLE tb (a INT PRIMARY KEY, name VARCHAR(40) DEFAULT 'x' NOT NULL, amount DECIMAL(10,2))")
	readAll(t, s, "CREATE VIEW vw AS SELECT a FROM tb")
	m := s.Meta()
	schemas, err := m.Schemas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	system := map[string]bool{}
	for _, sc := range schemas {
		system[strings.ToLower(sc.Name)] = sc.System
	}
	if !system["information_schema"] || system["public"] {
		t.Errorf("schemas %+v", schemas)
	}
	views, err := m.Objects(ctx, "", domain.KindView)
	if err != nil || len(views) != 1 || views[0].Name != "vw" {
		t.Errorf("views %+v %v", views, err)
	}
	if _, err := m.Objects(ctx, "", domain.KindSequence); errs.CodeOf(err) != errs.NotSupported {
		t.Errorf("sequences: want NOT_SUPPORTED, got %v", err)
	}
	d, err := m.Table(ctx, domain.ObjectRef{Name: "tb", Kind: domain.KindTable})
	if err != nil || len(d.Columns) != 3 || strings.Join(d.PrimaryKey, ",") != "a" {
		t.Fatalf("%+v %v", d, err)
	}
	if d.Columns[1].TypeName != "CHARACTER VARYING(40)" || d.Columns[1].Nullable || !strings.Contains(d.Columns[1].Default, "x") || !d.Columns[2].Nullable ||
		!strings.HasPrefix(d.Columns[2].TypeName, "DECIMAL(10,2)") {
		t.Errorf("columns %+v", d.Columns)
	}
	// A name with LIKE wildcards must match only itself.
	readAll(t, s, "CREATE TABLE t_x (c INT)")
	readAll(t, s, "CREATE TABLE tax (c INT, extra INT)")
	if d, err := m.Table(ctx, domain.ObjectRef{Name: "t_x", Kind: domain.KindTable}); err != nil || len(d.Columns) != 1 {
		t.Errorf("t_x matched the wrong table: %+v %v", d, err)
	}
}

func TestTransactionKeywords(t *testing.T) {
	s := openH2(t, bridge)
	readAll(t, s, "CREATE TABLE tx (a INT)")
	count := func() int64 { _, r := readAll(t, s, "SELECT COUNT(*) FROM tx"); return r[0][0].Int }
	for _, c := range [][3]string{{"START TRANSACTION", "ROLLBACK WORK", "0"}, {"begin transaction;", "rollback tran", "0"}, {"BEGIN WORK", "END", "1"}} {
		readAll(t, s, c[0])
		readAll(t, s, "INSERT INTO tx VALUES (1)")
		readAll(t, s, c[1])
		if n := count(); n != map[string]int64{"0": 0, "1": 1}[c[2]] {
			t.Fatalf("%s ... %s: %d rows", c[0], c[1], n)
		}
		readAll(t, s, "DELETE FROM tx")
	}
}

// The process must exit by itself when its parent goes away, which the parent's end of stdin closing shows.
func TestSidecarExitsWhenStdinCloses(t *testing.T) {
	cmd := exec.Command(filepath.Join(testJavaHome, "bin", "java"), "-jar", testJar) // #nosec G204 -- test helper
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the sidecar kept running after stdin closed")
	}
}

func TestBridgeCrashFailsCallsAndRestarts(t *testing.T) {
	jar := copyJar(t)
	b := newBridge(jar, nil)
	t.Cleanup(b.Close)
	s := openH2(t, b)
	started := make(chan error, 1)
	go func() {
		cur, err := s.Query(context.Background(), driver.Statement{SQL: engines["H2"].slow})
		if err == nil {
			_, _, err = cur.Next(1)
			_ = cur.Close()
		}
		started <- err
	}()
	time.Sleep(500 * time.Millisecond)
	signal(t, "KILL", jar)
	select {
	case err := <-started:
		if errs.CodeOf(err) != errs.ConnFailed {
			t.Fatalf("a call in flight when the bridge dies must fail with CONN_FAILED, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call hung after the bridge died")
	}
	if err := s.Ping(context.Background()); errs.CodeOf(err) != errs.SessionClosed {
		t.Fatalf("the session must be closed, got %v", err)
	}
	if _, err := s.Query(context.Background(), driver.Statement{SQL: "SELECT 1"}); errs.CodeOf(err) != errs.SessionClosed {
		t.Fatalf("Query on a dead session: want SESSION_CLOSED, got %v", err)
	}
	s2 := openH2(t, b) // the next connect starts a new bridge
	if _, rows := readAll(t, s2, "SELECT 1"); len(rows) != 1 {
		t.Fatal("no rows after the restart")
	}
}

// A statement that ignores its cancel must not hold the session for ever: after the grace period the bridge is killed.
func TestHungCancelKillsTheBridge(t *testing.T) {
	jar := copyJar(t)
	b := newBridge(jar, func(c *jdbc.Config) { c.KillGrace = 400 * time.Millisecond })
	t.Cleanup(b.Close)
	s := openH2(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := s.Query(ctx, driver.Statement{SQL: engines["H2"].slow})
		res <- err
	}()
	time.Sleep(500 * time.Millisecond)
	signal(t, "STOP", jar) // the process stops answering, so it cannot honour the cancel
	cancel()
	select {
	case err := <-res:
		if errs.CodeOf(err) != errs.Cancelled {
			t.Fatalf("want CANCELLED, got %v", err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("took %v", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return")
	}
	eventually(t, "the stopped process to be killed", 5*time.Second, func() bool { return sidecars(jar) == 0 })
	s2 := openH2(t, b)
	if _, rows := readAll(t, s2, "SELECT 1"); len(rows) != 1 {
		t.Fatal("no rows after the restart")
	}
}

func TestIdleBridgeStops(t *testing.T) {
	jar := copyJar(t)
	b := newBridge(jar, func(c *jdbc.Config) { c.IdleTimeout = 300 * time.Millisecond })
	t.Cleanup(b.Close)
	s := openH2(t, b)
	if sidecars(jar) != 1 {
		t.Fatalf("want one sidecar while a session is open, have %d", sidecars(jar))
	}
	time.Sleep(900 * time.Millisecond)
	if sidecars(jar) != 1 {
		t.Fatal("the sidecar stopped while a session was open")
	}
	_ = s.Close()
	eventually(t, "the idle sidecar to stop", 5*time.Second, func() bool { return sidecars(jar) == 0 })
	s2 := openH2(t, b) // and it comes back on the next connect
	if _, rows := readAll(t, s2, "SELECT 1"); len(rows) != 1 {
		t.Fatal("no rows after the restart")
	}
}

func TestBridgeCloseStopsTheProcess(t *testing.T) {
	jar := copyJar(t)
	b := newBridge(jar, nil)
	_ = openH2(t, b)
	b.Close()
	eventually(t, "the sidecar to stop", 5*time.Second, func() bool { return sidecars(jar) == 0 })
	_, _ = io.Discard.Write(nil)
}
