package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func verdict(t *testing.T, c guard.Caller, mode domain.AccessMode, sql string) guard.Decision {
	t.Helper()
	d, err := guard.Check(c, mode, domain.DialectPostgres, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	return d
}

func TestDecisionMatrixForUI(t *testing.T) {
	// One example per kind; columns are read-only, ask, full.
	cases := []struct {
		sql           string
		ro, ask, full guard.Verdict
	}{
		{"SELECT 1", guard.Allow, guard.Allow, guard.Allow},
		{"INSERT INTO t VALUES (1)", guard.Block, guard.NeedsApproval, guard.Allow},
		{"DROP TABLE t", guard.Block, guard.NeedsApproval, guard.Allow},
		{"VACUUM", guard.Block, guard.NeedsApproval, guard.Allow},
		{"EXECUTE p", guard.Block, guard.NeedsApproval, guard.Allow},
	}
	for _, tc := range cases {
		for mode, want := range map[domain.AccessMode]guard.Verdict{domain.ModeReadOnly: tc.ro, domain.ModeAsk: tc.ask, domain.ModeFull: tc.full} {
			if got := verdict(t, ui, mode, tc.sql).Verdict; got != want {
				t.Errorf("%q in %s: %s, want %s", tc.sql, mode, got, want)
			}
		}
	}
}

func TestCLINeedsExplicitApprovalEvenInFullMode(t *testing.T) {
	cli := guard.Caller{Type: guard.CallerCLI}
	if got := verdict(t, cli, domain.ModeFull, "DELETE FROM t").Verdict; got != guard.NeedsApproval {
		t.Fatalf("full mode: %s", got)
	}
	if got := verdict(t, cli, domain.ModeReadOnly, "DELETE FROM t").Verdict; got != guard.Block {
		t.Fatalf("read-only mode: %s", got)
	}
	if got := verdict(t, cli, domain.ModeFull, "SELECT 1").Verdict; got != guard.Allow {
		t.Fatalf("reads: %s", got)
	}
}

func TestTasksFollowTheModeLikeTheUI(t *testing.T) {
	task := guard.Caller{Type: guard.CallerTask}
	if got := verdict(t, task, domain.ModeFull, "INSERT INTO t VALUES (1)").Verdict; got != guard.Allow {
		t.Fatalf("got %s", got)
	}
}

func TestAgentPolicies(t *testing.T) {
	for _, typ := range []guard.CallerType{guard.CallerMCP, guard.CallerAgent} {
		none := guard.Caller{Type: typ, Policy: guard.PolicyNone}
		read := guard.Caller{Type: typ, Policy: guard.PolicyRead}
		wwa := guard.Caller{Type: typ, Policy: guard.PolicyWriteWithApproval}
		unset := guard.Caller{Type: typ}

		// none and unset: nothing, not even reads
		for _, c := range []guard.Caller{none, unset} {
			d := verdict(t, c, domain.ModeFull, "SELECT 1")
			if d.Verdict != guard.Block || d.BlockCode != errs.PermissionDenied {
				t.Errorf("%s policy %q: %+v", typ, c.Policy, d)
			}
		}
		// read: reads yes, writes no even on a full connection
		if got := verdict(t, read, domain.ModeFull, "SELECT 1").Verdict; got != guard.Allow {
			t.Errorf("%s read policy, SELECT: %s", typ, got)
		}
		d := verdict(t, read, domain.ModeFull, "DELETE FROM t")
		if d.Verdict != guard.Block || d.BlockCode != errs.PermissionDenied {
			t.Errorf("%s read policy, DELETE: %+v", typ, d)
		}
		// write-with-approval: writes need approval in ask and full, are blocked in read-only
		for mode, want := range map[domain.AccessMode]guard.Verdict{domain.ModeReadOnly: guard.Block, domain.ModeAsk: guard.NeedsApproval, domain.ModeFull: guard.NeedsApproval} {
			if got := verdict(t, wwa, mode, "DELETE FROM t").Verdict; got != want {
				t.Errorf("%s write-with-approval in %s: %s, want %s", typ, mode, got, want)
			}
		}
		// one statement per call
		d = verdict(t, wwa, domain.ModeFull, "SELECT 1; SELECT 2")
		if d.Verdict != guard.Block || d.BlockCode != errs.PermissionDenied {
			t.Errorf("%s multiple statements: %+v", typ, d)
		}
	}
}

func TestReadOnlyBlocksEverythingButReadsEvenWhenHidden(t *testing.T) {
	hidden := []string{
		"SELECT 1; DELETE FROM t", "SELECT 1 /* x */; /* y */ DELETE FROM t", "-- c\nDELETE FROM t",
		"SELECT 1;\nDROP TABLE t;", "WITH d AS (DELETE FROM t RETURNING 1) SELECT 1", "EXPLAIN ANALYZE DELETE FROM t",
		"SELECT * INTO x FROM t", "SELECT * FROM t FOR UPDATE", "SELECT pg_terminate_backend(pid) FROM pg_stat_activity",
		"SELECT set_config('default_transaction_read_only', 'off', false); DELETE FROM t",
		"SET default_transaction_read_only = off; DELETE FROM t", "BEGIN READ WRITE; DELETE FROM t",
		"DO $$ BEGIN DELETE FROM t; END $$", "CALL p()", "COPY t FROM '/x'", "SELECT nextval('s')",
		"S\u200bELECT 1", "SELECT 1; \u2028 DROP TABLE t",
	}
	for _, sql := range hidden {
		d := verdict(t, ui, domain.ModeReadOnly, sql)
		if d.Verdict != guard.Block || d.BlockCode != errs.ReadonlyBlocked {
			t.Errorf("%q: %s %s", sql, d.Verdict, d.BlockCode)
		}
	}
}

func TestDecisionNamesTheFirstProblemStatement(t *testing.T) {
	d := verdict(t, ui, domain.ModeAsk, "SELECT 1; INSERT INTO t VALUES (1); SELECT 2")
	if d.Verdict != guard.NeedsApproval || len(d.Statements) != 3 {
		t.Fatalf("%+v", d)
	}
	if d.Statements[0].Verdict != guard.Allow || d.Statements[1].Verdict != guard.NeedsApproval || d.Statements[2].Verdict != guard.Allow {
		t.Fatalf("per-statement verdicts: %+v", d.Statements)
	}
	if d.Reason == "" || d.Statements[1].Reason == "" {
		t.Fatalf("missing reasons: %+v", d)
	}
}

func TestBlockBeatsApproval(t *testing.T) {
	// In ask mode nothing is blocked, but an agent with a read policy blocks the write while another statement merely needs approval.
	d := verdict(t, guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}, domain.ModeAsk, "DELETE FROM t")
	if d.Verdict != guard.Block {
		t.Fatalf("%+v", d)
	}
}

func TestReasonGrammar(t *testing.T) {
	d := verdict(t, ui, domain.ModeReadOnly, "VACUUM")
	if want := "This connection is read-only and the statement is an admin statement."; d.Reason != want {
		t.Fatalf("got %q", d.Reason)
	}
	d = verdict(t, ui, domain.ModeReadOnly, "DROP TABLE t")
	if want := "This connection is read-only and the statement is a ddl statement."; d.Reason != want {
		t.Fatalf("got %q", d.Reason)
	}
}
