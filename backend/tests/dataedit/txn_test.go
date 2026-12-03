package dataedit_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/driver"
)

func newTx(t *testing.T, b *backend, mode domain.AccessMode, idle time.Duration, onExpire func(txn.Status, error)) (*txn.Tx, driver.Session) {
	t.Helper()
	s, err := b.session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return txn.New(txn.Config{Session: func() driver.Session { return s }, Dialect: b.dialect, Mode: mode, Caller: ui, IdleTimeout: idle, OnExpire: onExpire}), s
}

func count(t *testing.T, b *backend, tbl string) int64 {
	t.Helper()
	return b.q(t, "SELECT COUNT(*) FROM "+b.id(tbl))[0][0].Int
}

func TestCommitAndRollbackAreVisibleOnlyAfterCommit(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_basic")
		ctx := context.Background()
		tx, s := newTx(t, b, domain.ModeFull, 0, nil)
		if err := tx.Rollback(ctx); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("rollback with nothing open: %v", err)
		}
		if err := tx.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Begin(ctx); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("begin inside a transaction: %v", err)
		}
		for _, q := range []string{"INSERT INTO " + b.id(tbl) + " (id, name) VALUES (1, 'a')", "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (2, 'b')"} {
			err := drain(ctx, s, q)
			tx.Observe(q, err)
			if err != nil {
				t.Fatal(err)
			}
		}
		st := tx.Status()
		if !st.Open || st.Statements != 2 || st.Since == nil || time.Since(*st.Since) > time.Minute {
			t.Fatalf("%+v", st)
		}
		if b.dialect != domain.DialectSQLite { // SQLite lets other readers see the old state too, but locks writers
			if n := count(t, b, tbl); n != 0 {
				t.Fatalf("an open transaction must not be visible to others, saw %d rows", n)
			}
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if n := count(t, b, tbl); n != 0 || tx.Status().Open {
			t.Fatalf("rollback left %d rows", n)
		}
		if err := tx.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		if err := drain(ctx, s, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (3, 'c')"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := count(t, b, tbl); n != 1 {
			t.Fatalf("commit kept %d rows", n)
		}
	})
}

func TestSavepointsAndAbortedState(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_save")
		ctx := context.Background()
		tx, s := newTx(t, b, domain.ModeFull, 0, nil)
		run := func(q string) error {
			err := drain(ctx, s, q)
			tx.Observe(q, err)
			return err
		}
		ins := func(id string) string { return "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (" + id + ", 'n')" }
		if err := tx.Savepoint(ctx, "sp"); errs.CodeOf(err) != errs.Conflict {
			t.Fatalf("savepoint outside a transaction: %v", err)
		}
		if err := tx.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		_ = run(ins("1"))
		if err := tx.Savepoint(ctx, "sp1"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Savepoint(ctx, "bad name;"); errs.CodeOf(err) != errs.InvalidArgument {
			t.Fatalf("a savepoint name is checked: %v", err)
		}
		_ = run(ins("2"))
		if got := tx.Status().Savepoints; len(got) != 1 || got[0] != "sp1" {
			t.Fatalf("%v", got)
		}
		if err := tx.RollbackTo(ctx, "sp1"); err != nil {
			t.Fatal(err)
		}
		if err := tx.RollbackTo(ctx, "nope"); errs.CodeOf(err) != errs.NotFound {
			t.Fatalf("%v", err)
		}
		// a failing statement aborts a PostgreSQL transaction; rolling back to the savepoint repairs it
		if run(ins("1")) == nil {
			t.Fatal("duplicate key must fail")
		}
		if b.dialect == domain.DialectPostgres {
			if !tx.Status().Aborted {
				t.Fatal("PostgreSQL aborts the transaction on an error")
			}
			if err := tx.Commit(ctx); errs.CodeOf(err) != errs.Conflict {
				t.Fatalf("an aborted transaction cannot commit: %v", err)
			}
			if err := tx.RollbackTo(ctx, "sp1"); err != nil || tx.Status().Aborted {
				t.Fatalf("%v %+v", err, tx.Status())
			}
		}
		if err := tx.Release(ctx, "sp1"); err != nil || len(tx.Status().Savepoints) != 0 {
			t.Fatalf("%v %+v", err, tx.Status())
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := count(t, b, tbl); n != 1 {
			t.Fatalf("only row 1 survives the rollback to the savepoint, got %d", n)
		}
	})
}

func TestHandTypedControlStatementsAreTracked(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		ctx := context.Background()
		tx, s := newTx(t, b, domain.ModeFull, 0, nil)
		begin := "BEGIN"
		if b.dialect == domain.DialectMySQL || b.dialect == domain.DialectMariaDB {
			begin = "START TRANSACTION"
		}
		for _, q := range []string{begin, "SELECT 1"} {
			tx.Observe(q, drain(ctx, s, q))
		}
		if st := tx.Status(); !st.Open || st.Statements != 1 {
			t.Fatalf("%+v", st)
		}
		tx.Observe("COMMIT", drain(ctx, s, "COMMIT"))
		if tx.Status().Open {
			t.Fatal("a typed COMMIT ends the tracked transaction")
		}
	})
}

func TestIdleTimeoutRollsBackAndCloseWarns(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_idle")
		ctx := context.Background()
		expired := make(chan txn.Status, 1)
		tx, s := newTx(t, b, domain.ModeFull, 300*time.Millisecond, func(st txn.Status, err error) {
			if err != nil {
				t.Errorf("idle rollback: %v", err)
			}
			expired <- st
		})
		if err := tx.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		q := "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (1, 'idle')"
		tx.Observe(q, drain(ctx, s, q))
		select {
		case st := <-expired:
			if st.Statements != 1 {
				t.Fatalf("%+v", st)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the idle timeout never fired")
		}
		if tx.Status().Open || count(t, b, tbl) != 0 {
			t.Fatal("the idle transaction must be rolled back")
		}

		// closing with work pending rolls back and says so
		tx2, s2 := newTx(t, b, domain.ModeFull, 0, nil)
		_ = tx2.Begin(ctx)
		q2 := "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (2, 'pending')"
		tx2.Observe(q2, drain(ctx, s2, q2))
		res, err := tx2.Close(ctx)
		if err != nil || !res.RolledBack || !strings.Contains(res.Warning, "1 statement") {
			t.Fatalf("%+v %v", res, err)
		}
		if count(t, b, tbl) != 0 {
			t.Fatal("close must roll back")
		}
		if res, _ := tx2.Close(ctx); res.RolledBack {
			t.Fatal("closing twice rolls back once")
		}
	})
}

func TestControlWhileACursorIsOpenIsSessionBusy(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_busy")
		b.exec(t, "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (1, 'a'), (2, 'b')")
		ctx := context.Background()
		tx, s := newTx(t, b, domain.ModeFull, 0, nil)
		if err := tx.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		cur, err := s.Query(ctx, driver.Statement{SQL: "SELECT id FROM " + b.id(tbl)})
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); errs.CodeOf(err) != errs.SessionBusy {
			t.Fatalf("commit with an open result: %v", err)
		}
		if !tx.Status().Open {
			t.Fatal("a refused commit leaves the transaction open")
		}
		_ = cur.Close()
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	})
}

func TestManagerKeepsATransactionAcrossCalls(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_mgr")
		ctx := context.Background()
		m := txn.NewManager(conns, hist, ids, time.Now, nil)
		t.Cleanup(func() { m.CloseAll(ctx) })
		name := b.connect(t, domain.ModeFull)
		run := func(sql string, begin bool, approved bool) (query.RunResult, txn.Status, error) {
			return m.Run(ctx, query.RunRequest{Connection: name, SQL: sql, Caller: cli, Approved: approved}, txn.RunOptions{Begin: begin})
		}
		ins := "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (1, 'a')"
		if _, _, err := run(ins, true, false); errs.CodeOf(err) != errs.NeedsApproval {
			t.Fatalf("the CLI needs approval for a write, even in manual mode: %v", err)
		}
		_, st, err := run(ins, true, true)
		if err != nil || !st.Open || st.Statements != 1 {
			t.Fatalf("%+v %v", st, err)
		}
		res, st, err := run("SELECT COUNT(*) FROM "+b.id(tbl), false, false)
		if err != nil || res.Statements[0].Rows[0][0].Int != 1 || st.Statements != 2 {
			t.Fatalf("the same session sees its own uncommitted row: %+v %+v %v", res, st, err)
		}
		if count(t, b, tbl) != 0 && b.dialect != domain.DialectSQLite {
			t.Fatal("another session must not see it")
		}
		if l := m.List(); len(l) != 1 || !l[0].Status.Open {
			t.Fatalf("%+v", l)
		}
		if st, err := m.Control(ctx, name, "", txn.ActionSavepoint, "s1"); err != nil || len(st.Savepoints) != 1 {
			t.Fatalf("%+v %v", st, err)
		}
		if _, err := m.Control(ctx, name, "", txn.ActionRollbackTo, "s1"); err != nil {
			t.Fatal(err)
		}
		if st, err := m.Control(ctx, name, "", txn.ActionCommit, ""); err != nil || st.Open {
			t.Fatalf("%+v %v", st, err)
		}
		if n := count(t, b, tbl); n != 1 {
			t.Fatalf("commit kept %d rows", n)
		}
		if _, err := m.Control(ctx, name, "", txn.ActionCommit, ""); errs.CodeOf(err) != errs.NotFound {
			t.Fatalf("a second commit has nothing to commit: %v", err)
		}
		if len(m.List()) != 0 {
			t.Fatal("a finished transaction closes its session")
		}

		// rollback, and CloseAll with one still open
		if _, _, err := run("DELETE FROM "+b.id(tbl)+" WHERE id = 1", true, true); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Control(ctx, name, "", txn.ActionRollback, ""); err != nil || count(t, b, tbl) != 1 {
			t.Fatalf("rollback: %v", err)
		}
		if _, _, err := run("DELETE FROM "+b.id(tbl)+" WHERE id = 1", true, true); err != nil {
			t.Fatal(err)
		}
		warns := m.CloseAll(ctx)
		if len(warns) != 1 || !strings.Contains(warns[0], "rolled back") || count(t, b, tbl) != 1 {
			t.Fatalf("%v", warns)
		}
	})
}

func TestManagerOnAReadOnlyConnectionNeverWrites(t *testing.T) {
	each(t, func(t *testing.T, b *backend) {
		tbl := b.items(t, "tx_ro")
		ctx := context.Background()
		m := txn.NewManager(conns, hist, ids, time.Now, nil)
		t.Cleanup(func() { m.CloseAll(ctx) })
		name := b.connect(t, domain.ModeReadOnly)
		req := query.RunRequest{Connection: name, SQL: "SELECT 1", Caller: cli}
		if _, st, err := m.Run(ctx, req, txn.RunOptions{Begin: true}); err != nil || !st.Open {
			t.Fatalf("manual mode works on a read-only connection: %+v %v", st, err)
		}
		req.SQL, req.Approved = "INSERT INTO "+b.id(tbl)+" (id, name) VALUES (1, 'x')", true
		if _, _, err := m.Run(ctx, req, txn.RunOptions{}); errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Fatalf("%v", err)
		}
		// hiding the write after a savepoint does not help either
		req.SQL = "SAVEPOINT a; INSERT INTO " + b.id(tbl) + " (id, name) VALUES (1, 'x')"
		if _, _, err := m.Run(ctx, req, txn.RunOptions{}); errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Fatalf("%v", err)
		}
		if count(t, b, tbl) != 0 {
			t.Fatal("a read-only connection wrote")
		}
	})
}

func TestManagerIdleTimeoutLeavesANote(t *testing.T) {
	b := backends[len(backends)-1] // SQLite: no server needed
	tbl := b.items(t, "tx_note")
	ctx := context.Background()
	m := txn.NewManager(conns, hist, ids, time.Now, func(context.Context) time.Duration { return 300 * time.Millisecond })
	t.Cleanup(func() { m.CloseAll(ctx) })
	name := b.connect(t, domain.ModeFull)
	req := query.RunRequest{Connection: name, SQL: "INSERT INTO " + b.id(tbl) + " (id, name) VALUES (1, 'x')", Caller: guard.Caller{Type: guard.CallerUI}}
	if _, _, err := m.Run(ctx, req, txn.RunOptions{Begin: true}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(m.List()) != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	_, err := m.Control(ctx, name, "", txn.ActionCommit, "")
	if errs.CodeOf(err) != errs.NotFound || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("the user must be told why nothing is left to commit: %v", err)
	}
	if count(t, b, tbl) != 0 {
		t.Fatal("the idle transaction must be rolled back")
	}
}

// killSession ends the server connection that answers pidSQL from a second connection, as a restart would.
func killSession(t *testing.T, b *backend, pid int64) {
	t.Helper()
	switch b.dialect {
	case domain.DialectPostgres:
		b.exec(t, fmt.Sprintf("SELECT pg_terminate_backend(%d)", pid))
	default:
		b.exec(t, fmt.Sprintf("KILL %d", pid))
	}
}

// A connection that died (server restart, network loss) takes its transaction with it. Rollback must then
// succeed and forget the session, and status must say the transaction is gone.
func TestManagerDeadConnectionTransaction(t *testing.T) {
	for _, via := range []txn.Action{txn.ActionRollback, txn.ActionStatus} {
		t.Run(string(via), func(t *testing.T) {
			each(t, func(t *testing.T, b *backend) {
				if b.dialect == domain.DialectSQLite {
					t.Skip("a SQLite connection cannot die under the session")
				}
				ctx := context.Background()
				m := txn.NewManager(conns, hist, ids, time.Now, nil)
				t.Cleanup(func() { m.CloseAll(ctx) })
				name := b.connect(t, domain.ModeFull)
				pidSQL := "SELECT pg_backend_pid()"
				if b.dialect != domain.DialectPostgres {
					pidSQL = "SELECT CONNECTION_ID()"
				}
				res, st, err := m.Run(ctx, query.RunRequest{Connection: name, SQL: pidSQL, Caller: ui}, txn.RunOptions{Begin: true})
				if err != nil || !st.Open {
					t.Fatalf("%+v %v", st, err)
				}
				killSession(t, b, res.Statements[0].Rows[0][0].Int)
				if _, _, err := m.Run(ctx, query.RunRequest{Connection: name, SQL: "SELECT 1", Caller: ui}, txn.RunOptions{Begin: true}); err == nil {
					t.Fatal("a statement on a killed connection must fail")
				}
				if l := m.List(); len(l) != 1 || !l[0].Status.Open {
					t.Fatalf("the dead transaction is still listed until it is ended: %+v", l)
				}
				st, err = m.Control(ctx, name, "", via, "")
				if err != nil {
					t.Fatalf("%s of a dead transaction must succeed: %v", via, err)
				}
				if st.Open || !strings.Contains(st.Note, "rolled the transaction back") {
					t.Fatalf("the status must say the transaction is gone: %+v", st)
				}
				if l := m.List(); len(l) != 0 {
					t.Fatalf("the dead session must be forgotten: %+v", l)
				}
				// the next statement opens a fresh session and works
				if _, _, err := m.Run(ctx, query.RunRequest{Connection: name, SQL: "SELECT 1", Caller: ui}, txn.RunOptions{}); err != nil {
					t.Fatalf("a new session after the dead one: %v", err)
				}
			})
		})
	}
}
