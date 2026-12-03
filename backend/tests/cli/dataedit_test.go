package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/runtime"
)

// dataRig is an attached rig with data editing, a SQLite connection "main" and a table "item" with a primary key.
func dataRig(t *testing.T) *attachedRig {
	t.Helper()
	r := newAttachedRig(t)
	r.svc.DataEdit = r.app.DataEdit
	file := r.home + "/data.db"
	if _, code := r.run(t, "", "connections", "create", "--name", "main", "--type", "sqlite", "--database", file, "--mode", "full", "--json"); code != 0 {
		t.Fatal("create")
	}
	setup := "CREATE TABLE item (id INTEGER PRIMARY KEY, name TEXT NOT NULL, note TEXT, n INTEGER); " +
		"INSERT INTO item VALUES (1, 'ann', NULL, 9007199254740993), (2, 'bob', '', 2), (3, 'it''s', 'x', NULL)"
	if out, code := r.run(t, "", "sql", "query", "main", "--sql", setup, "--allow-write", "--yes", "--json"); code != 0 {
		t.Fatalf("setup: %s", out)
	}
	return r
}

// startTxnRuntime serves the control socket with manual transactions, as `dbview runtime start` does.
func (r *attachedRig) startTxnRuntime(t *testing.T) {
	t.Helper()
	core := countingCore{Local: runtime.Local{Conns: r.app.Connections, Meta: r.app.Schema, Queries: r.app.Query}, n: &r.calls}
	srv := runtime.NewServer(runtime.Options{Socket: runtime.SocketPath(r.home), Core: core, Tokens: r.tokens, Version: "test"})
	runtime.RegisterTxn(srv, r.app.Txn)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the runtime stopped with %v", err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := runtime.Dial(ctx, runtime.DialOptions{Socket: runtime.SocketPath(r.home), Tokens: r.tokens}); err == nil {
			c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the runtime did not start")
		}
	}
}

var unstable = regexp.MustCompile(`"(editId|since)":"[^"]+"|"idleMs":\d+`)

// stable replaces the ids and times that differ on every run.
func stable(out string) string {
	return unstable.ReplaceAllStringFunc(out, func(m string) string {
		if strings.HasPrefix(m, `"idleMs"`) {
			return `"idleMs":0`
		}
		return m[:strings.Index(m, ":")+1] + `"<x>"`
	})
}

func writeChanges(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "changes.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const changesOK = `{"table":"item","changes":[
 {"op":"update","key":{"id":1},"old":{"name":"ann"},"set":{"name":"Ann \"A\"","note":""}},
 {"op":"insert","set":{"id":4,"name":"dee","n":9007199254740993}},
 {"op":"delete","key":{"id":3}}]}`

func TestDataApplyDryRunApplyAndApproval(t *testing.T) {
	r := dataRig(t)
	file := writeChanges(t, r.home, changesOK)

	out, code := r.run(t, "", "data", "apply", "main", "--file", file, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("dry run: exit %d\n%s", code, out)
	}
	golden(t, "data_apply_dry_run_json", stable(out))
	if rows, _ := r.run(t, "", "sql", "query", "main", "--sql", "SELECT name FROM item WHERE id = 1", "--format", "csv"); !strings.Contains(rows, "ann") {
		t.Fatalf("a dry run must not write: %s", rows)
	}

	out, code = r.run(t, "", "data", "apply", "main", "--file", file, "--json")
	if code != 4 {
		t.Fatalf("a write without --yes must exit 4, got %d\n%s", code, out)
	}
	golden(t, "data_apply_needs_approval_json", stable(out))

	out, code = r.run(t, "", "data", "apply", "main", "--file", file, "--yes")
	if code != 0 {
		t.Fatalf("apply: exit %d\n%s", code, out)
	}
	golden(t, "data_apply_human", stable(out))
	rows, _ := r.run(t, "", "sql", "query", "main", "--sql", "SELECT id, name, note, n FROM item ORDER BY id", "--format", "csv", "--no-row-number")
	if !strings.Contains(rows, `1,"Ann ""A""",,9007199254740993`) || strings.Contains(rows, "it's") || !strings.Contains(rows, "4,dee,,9007199254740993") {
		t.Fatalf("after apply:\n%s", rows)
	}

	// the same file again: row 1's old name is gone, so everything is refused and nothing changes
	out, code = r.run(t, "", "data", "apply", "main", "--file", file, "--yes", "--json")
	if code == 0 {
		t.Fatalf("a stale file must fail\n%s", out)
	}
	golden(t, "data_apply_conflict_json", stable(out))
}

func TestDataApplyRefusals(t *testing.T) {
	r := dataRig(t)
	for name, c := range map[string]struct{ body, want string }{
		"unknown_field": {`{"table":"item","chnages":[]}`, "INVALID_ARGUMENT"},
		"no_table":      {`{"changes":[{"op":"delete","key":{"id":1}}]}`, "INVALID_ARGUMENT"},
		"bad_column":    {`{"table":"item","changes":[{"op":"update","key":{"id":1},"set":{"nope":1}}]}`, "INVALID_ARGUMENT"},
		"no_such_table": {`{"table":"ghost","changes":[{"op":"delete","key":{"id":1}}]}`, "NOT_FOUND"},
	} {
		out, code := r.run(t, "", "data", "apply", "main", "--file", writeChanges(t, r.home, c.body), "--yes", "--json")
		if code == 0 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %s\n%s", name, code, c.want, out)
		}
		golden(t, "data_apply_err_"+name+"_json", stable(out))
	}
	if out, code := r.run(t, "", "data", "apply", "main", "--json"); code == 0 || !strings.Contains(out, "--file") {
		t.Errorf("a missing file: exit %d\n%s", code, out)
	}
	// a read-only connection never writes, with or without --yes
	if _, code := r.run(t, "", "connections", "create", "--name", "ro", "--type", "sqlite", "--database", r.home+"/data.db", "--mode", "read-only", "--json"); code != 0 {
		t.Fatal("create ro")
	}
	out, code := r.run(t, "", "data", "apply", "ro", "--file", writeChanges(t, r.home, changesOK), "--yes", "--json")
	if code == 0 || !strings.Contains(out, "READONLY_BLOCKED") {
		t.Errorf("read-only: exit %d\n%s", code, out)
	}
	// standard input works as the file
	out, code = r.run(t, `{"table":"item","changes":[{"op":"delete","key":{"id":2}}]}`, "data", "apply", "main", "--file", "-", "--dry-run")
	if code != 0 || !strings.Contains(out, "DELETE") {
		t.Errorf("stdin: exit %d\n%s", code, out)
	}
}

func TestDataCopyAs(t *testing.T) {
	r := dataRig(t)
	for _, c := range []struct {
		name, format, sql string
		extra             []string
	}{
		{"insert", "insert", "SELECT * FROM item ORDER BY id", nil},
		{"update", "update", "SELECT id, name AS who FROM item ORDER BY id", []string{"--key", "id"}},
		{"delete", "delete", "SELECT * FROM item WHERE id = 2", []string{"--key", "id"}},
		{"in", "in", "SELECT id FROM item ORDER BY id", nil},
		{"csv", "csv", "SELECT * FROM item ORDER BY id", nil},
		{"markdown", "markdown", "SELECT id, name FROM item ORDER BY id", nil},
	} {
		args := append([]string{"data", "copy-as", "main", "--sql", c.sql, "--format", c.format}, c.extra...)
		out, code := r.run(t, "", args...)
		if code != 0 {
			t.Fatalf("%s: exit %d\n%s", c.name, code, out)
		}
		golden(t, "data_copy_as_"+c.name+"_human", stable(out))
	}
	if out, code := r.run(t, "", "data", "copy-as", "main", "--sql", "SELECT * FROM item", "--format", "update", "--json"); code == 0 || !strings.Contains(out, "NO_PRIMARY_KEY") {
		t.Errorf("update without --key: exit %d\n%s", code, out)
	}
	out, code := r.run(t, "", "data", "copy-as", "main", "--sql", "SELECT id FROM item ORDER BY id", "--format", "json", "--json")
	if code != 0 {
		t.Fatalf("json: %d %s", code, out)
	}
	golden(t, "data_copy_as_json_json", stable(out))
}

func TestManualTransactionAcrossCommands(t *testing.T) {
	r := dataRig(t)
	count := func() string {
		out, _ := r.run(t, "", "sql", "query", "main", "--sql", "SELECT COUNT(*) AS n FROM item", "--format", "csv", "--no-row-number", "--headless")
		return out
	}

	// without a runtime there is nothing to keep the transaction open
	out, code := r.run(t, "", "sql", "query", "main", "--manual", "--sql", "SELECT 1", "--json")
	if code == 0 || !strings.Contains(out, "runtime start") {
		t.Fatalf("no runtime: exit %d\n%s", code, out)
	}
	r.startTxnRuntime(t)

	out, code = r.run(t, "", "sql", "query", "main", "--manual", "--sql", "DELETE FROM item WHERE id = 1", "--allow-write", "--yes", "--json")
	if code != 0 || !strings.Contains(out, `"open":true`) {
		t.Fatalf("manual run: exit %d\n%s", code, out)
	}
	// the statement was approved, so it says so, and the open transaction is a manual one (audit B5)
	for _, want := range []string{`"verdict":"allow"`, `"approved":true`, `"manual":true`, `"open":true`} {
		if !strings.Contains(out, want) {
			t.Errorf("manual run lacks %s\n%s", want, out)
		}
	}
	golden(t, "sql_manual_delete_json", stable(out))
	if out, code = r.run(t, "", "sql", "query", "main", "--manual", "--sql", "SELECT COUNT(*) FROM item", "--format", "csv", "--no-row-number"); code != 0 || !strings.Contains(out, "2") || !strings.Contains(out, "txn commit") {
		t.Fatalf("the transaction sees its own change: %d\n%s", code, out)
	}
	out, code = r.run(t, "", "sql", "query", "main", "--manual", "--sql", "DELETE FROM item WHERE id = 2")
	if code != 4 {
		t.Fatalf("a write without approval inside a manual transaction exits 4, got %d\n%s", code, out)
	}
	if out, code = r.run(t, "", "txn", "savepoint", "main", "sp1"); code != 0 {
		t.Fatalf("savepoint: %d\n%s", code, out)
	}
	if out, code = r.run(t, "", "txn", "status", "main", "--json"); code != 0 || !strings.Contains(out, `"statements":2`) || !strings.Contains(out, "sp1") {
		t.Fatalf("status: %d\n%s", code, out)
	}
	golden(t, "txn_status_json", stable(out))
	if out, code = r.run(t, "", "txn", "list"); code != 0 || !strings.Contains(out, "main") {
		t.Fatalf("list: %d\n%s", code, out)
	}

	out, code = r.run(t, "", "txn", "rollback", "main", "--json")
	if code != 0 {
		t.Fatalf("rollback: %d\n%s", code, out)
	}
	golden(t, "txn_rollback_json", stable(out))
	if c := count(); !strings.Contains(c, "3") {
		t.Fatalf("rollback restores the rows: %s", c)
	}
	if out, code = r.run(t, "", "txn", "commit", "main", "--json"); code == 0 || !strings.Contains(out, "NOT_FOUND") {
		t.Fatalf("nothing left to commit: %d\n%s", code, out)
	}

	// commit keeps the change
	if _, code = r.run(t, "", "sql", "query", "main", "--manual", "--sql", "DELETE FROM item WHERE id = 1", "--allow-write", "--yes"); code != 0 {
		t.Fatal("manual delete")
	}
	if out, code = r.run(t, "", "txn", "commit", "main"); code != 0 || !strings.HasPrefix(out, "Committed.") {
		t.Fatalf("commit: %d\n%s", code, out)
	}
	if c := count(); !strings.Contains(c, "2") {
		t.Fatalf("commit keeps the change: %s", c)
	}
	// --headless never reaches the runtime
	if out, code = r.run(t, "", "txn", "status", "main", "--headless", "--json"); code == 0 || !strings.Contains(out, "NOT_SUPPORTED") {
		t.Fatalf("headless: %d\n%s", code, out)
	}
}
