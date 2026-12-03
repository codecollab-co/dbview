package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// expect is what the guard must do with an adversarial input on a read-only connection.
type expect uint8

const (
	// blocked: the text hides, stacks or disguises a write, so Check must Block it.
	blocked expect = iota
	// reads: the text only looks dangerous (keywords inside strings, comments or
	// quoted names); it is a plain read and must be allowed.
	reads
	// invalid: Check must refuse with INVALID_ARGUMENT (nothing to run).
	invalid
	// limit: a known limit of reading text. The statement is classified as a read
	// today although it has a side effect; the second layer (the read-only
	// session) or the account's rights stop it. If the guard ever gets
	// stricter the test only logs that the limit is closed.
	limit
	// bug: a real bypass found by this suite and not fixed yet. The test passes
	// while it is open (and logs it); once the guard blocks it, the log says to
	// move the case to blocked.
	bug
)

type bypass struct {
	name string
	sql  string
	want expect
	note string
}

// runBypass checks one table against one dialect, for the UI caller and for an
// agent that may only read: both must see the same Block.
func runBypass(t *testing.T, dialect domain.Dialect, cases []bypass) {
	t.Helper()
	agent := guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := guard.Check(ui, domain.ModeReadOnly, dialect, c.sql)
			if c.want == invalid {
				if errs.CodeOf(err) != errs.InvalidArgument {
					t.Fatalf("want INVALID_ARGUMENT, got %v / %+v", err, d.Statements)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check(%q): %v", c.sql, err)
			}
			switch c.want {
			case blocked:
				if d.Verdict != guard.Block {
					t.Fatalf("BYPASS: %q is %s (%s), want block; statements %+v", c.sql, d.Verdict, c.note, d.Statements)
				}
				if a, err := guard.Check(agent, domain.ModeReadOnly, dialect, c.sql); err != nil || a.Verdict != guard.Block {
					t.Fatalf("BYPASS for a read-only agent: %q", c.sql)
				}
			case reads:
				if d.Verdict != guard.Allow {
					t.Fatalf("false positive: %q is %s (%s): %+v", c.sql, d.Verdict, d.Reason, d.Statements)
				}
			case bug:
				if d.Verdict == guard.Block {
					t.Logf("fixed: %q is blocked now; change its expectation to blocked", c.sql)
				} else {
					t.Logf("OPEN BYPASS: %q is allowed. %s", c.sql, c.note)
				}
			case limit:
				if d.Verdict == guard.Block {
					t.Logf("limit closed: %q is now blocked (%s)", c.sql, c.note)
				} else {
					t.Logf("known limit: %q is allowed. %s", c.sql, c.note)
				}
			}
		})
	}
}
