package guard_test

import (
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// A mistyped keyword says so; the verdict is the one it always was.
func TestMistypedKeywordIsNotReportedAsReadOnlyBlocked(t *testing.T) {
	for _, d := range []domain.Dialect{domain.DialectPostgres, domain.DialectMySQL, domain.DialectMariaDB, domain.DialectSQLite} {
		for _, sql := range []string{"selct 1", "SELEC * FROM t", "insrt into t values (1)", "  slect\n1"} {
			ro, err := guard.Check(ui, domain.ModeReadOnly, d, sql)
			if err != nil || ro.Verdict != guard.Block || ro.BlockCode != errs.SyntaxError {
				t.Fatalf("%s %q read-only: %+v %v", d, sql, ro, err)
			}
			if !strings.Contains(ro.Reason, "not recognised") || !strings.Contains(ro.Reason, "read-only connection") {
				t.Errorf("%s %q: reason %q", d, sql, ro.Reason)
			}
			ask, err := guard.Check(ui, domain.ModeAsk, d, sql)
			if err != nil || ask.Verdict != guard.NeedsApproval || !strings.Contains(ask.Reason, "not recognised") {
				t.Fatalf("%s %q ask: %+v %v", d, sql, ask, err)
			}
			full, _ := guard.Check(ui, domain.ModeFull, d, sql)
			if full.Verdict != guard.Allow {
				t.Fatalf("%s %q full: %+v", d, sql, full)
			}
		}
	}
}

// The new wording must not loosen anything: real writes and look-alike text keep READONLY_BLOCKED.
func TestRefusalWordingKeepsClassification(t *testing.T) {
	for _, sql := range []string{"DELETE FROM t", "INSERT INTO t VALUES (1)", "S\u200bELECT 1", "ＳELECT 1", "CALL p()", "SELECT 1; DELETE FROM t"} {
		d, err := guard.Check(ui, domain.ModeReadOnly, domain.DialectPostgres, sql)
		if err != nil || d.Verdict != guard.Block || d.BlockCode != errs.ReadonlyBlocked {
			t.Errorf("%q: %+v %v", sql, d, err)
		}
		if strings.Contains(d.Reason, "not recognised") {
			t.Errorf("%q wrongly called a typo: %q", sql, d.Reason)
		}
	}
	if d, _ := guard.Check(ui, domain.ModeReadOnly, domain.DialectPostgres, "SELECT 1"); d.Verdict != guard.Allow {
		t.Fatalf("select: %+v", d)
	}
}
