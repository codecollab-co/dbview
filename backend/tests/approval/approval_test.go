package approval_test

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/store"
)

type clock struct{ now atomic.Int64 }

func (c *clock) Now() time.Time          { return time.Unix(0, c.now.Load()).UTC() }
func (c *clock) Advance(d time.Duration) { c.now.Add(int64(d)) }

func rig(t *testing.T) (*approval.Service, *clock) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := &clock{}
	c.now.Store(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC).UnixNano())
	return approval.New(db.Approvals(), &testkit.SeqIDs{}, c.Now), c
}

var req = approval.NewRequest{
	ConnectionID: "00000000-0000-7000-8000-0000000000aa", ConnectionName: "prod", SQL: "DELETE FROM t", Kind: "write", Caller: "mcp",
}

func code(err error) errs.Code { return errs.CodeOf(err) }

func TestRequestApproveConsumeOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	a, err := s.Request(ctx, req)
	if err != nil || a.Status != approval.Pending {
		t.Fatalf("request: %+v %v", a, err)
	}
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL); code(err) != errs.NeedsApproval {
		t.Fatalf("consume before decision = %v, want NEEDS_APPROVAL", err)
	}
	if _, err := s.Approve(ctx, a.ID, "cli"); err != nil {
		t.Fatal(err)
	}
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL); code(err) != errs.Conflict {
		t.Fatalf("second use = %v, want CONFLICT", err)
	}
	trail, err := s.Trail(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, e := range trail {
		events = append(events, e.Event+":"+e.Actor)
	}
	want := []string{"requested:mcp", "approved:cli", "used:mcp"}
	if len(events) != len(want) {
		t.Fatalf("trail = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("trail = %v, want %v", events, want)
		}
	}
}

func TestAskingAgainReturnsThePendingOne(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	a, _ := s.Request(ctx, req)
	b, err := s.Request(ctx, req)
	if err != nil || b.ID != a.ID {
		t.Fatalf("second request = %+v, %v; want id %s", b, err, a.ID)
	}
	other := req
	other.SQL = "DELETE FROM u"
	if c, _ := s.Request(ctx, other); c.ID == a.ID {
		t.Fatal("a different statement must be a different approval")
	}
}

func TestRejectedCannotBeUsedOrApproved(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	a, _ := s.Request(ctx, req)
	if _, err := s.Reject(ctx, a.ID, "cli"); err != nil {
		t.Fatal(err)
	}
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL); code(err) != errs.PermissionDenied {
		t.Fatalf("consume rejected = %v", err)
	}
	if _, err := s.Approve(ctx, a.ID, "cli"); code(err) != errs.Conflict {
		t.Fatalf("approve after reject = %v, want CONFLICT", err)
	}
}

func TestExpiry(t *testing.T) {
	ctx := context.Background()
	s, clk := rig(t)
	pending, _ := s.Request(ctx, req)
	other := req
	other.SQL = "DROP TABLE t"
	approved, _ := s.Request(ctx, other)
	if _, err := s.Approve(ctx, approved.ID, "cli"); err != nil {
		t.Fatal(err)
	}

	clk.Advance(approval.DefaultTTL + time.Second)
	if _, err := s.Approve(ctx, pending.ID, "cli"); code(err) != errs.Conflict {
		t.Fatalf("approve after expiry = %v, want CONFLICT", err)
	}
	if err := s.Consume(ctx, approved.ID, other.ConnectionID, other.Database, other.Schema, other.SQL); code(err) != errs.Conflict {
		t.Fatalf("use after expiry = %v, want CONFLICT", err)
	}
	for _, id := range []string{pending.ID, approved.ID} {
		if got, _ := s.Get(ctx, id); got.Status != approval.Expired {
			t.Fatalf("%s is %s, want expired", id, got.Status)
		}
	}
	if list, _ := s.List(ctx, approval.Filter{Status: approval.Pending}); len(list) != 0 {
		t.Fatalf("pending list after expiry = %v", list)
	}
}

func TestDifferentSQLOrConnectionIsRefusedAndKeepsTheApproval(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	a, _ := s.Request(ctx, req)
	_, _ = s.Approve(ctx, a.ID, "cli")
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, "DELETE FROM t WHERE 1=1"); code(err) != errs.PermissionDenied {
		t.Fatalf("different sql = %v", err)
	}
	if err := s.Consume(ctx, a.ID, "00000000-0000-7000-8000-0000000000bb", req.Database, req.Schema, req.SQL); code(err) != errs.PermissionDenied {
		t.Fatalf("different connection = %v", err)
	}
	if err := s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL); err != nil {
		t.Fatalf("the exact statement must still work: %v", err)
	}
}

func TestConcurrentUseSucceedsExactlyOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	a, _ := s.Request(ctx, req)
	_, _ = s.Approve(ctx, a.ID, "cli")
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Consume(ctx, a.ID, req.ConnectionID, req.Database, req.Schema, req.SQL) == nil {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d uses succeeded, want exactly 1", wins.Load())
	}
}

func TestUnknownIDAndBadInput(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	if _, err := s.Get(ctx, "nope"); code(err) != errs.NotFound {
		t.Fatalf("get unknown = %v", err)
	}
	if _, err := s.Request(ctx, approval.NewRequest{}); code(err) != errs.InvalidArgument {
		t.Fatalf("empty request = %v", err)
	}
	a, _ := s.Request(ctx, req)
	if _, err := s.Approve(ctx, a.ID, ""); code(err) != errs.InvalidArgument {
		t.Fatalf("approve without actor = %v", err)
	}
}

// F6: the same SQL means something else in another database or schema, so an approval is bound to both.
func TestApprovalIsBoundToDatabaseAndSchema(t *testing.T) {
	ctx := context.Background()
	s, _ := rig(t)
	r := req
	r.Database, r.Schema = "scratch", "tmp"
	a, err := s.Request(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, a.ID, "cli"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ db, schema string }{{"prod", "tmp"}, {"scratch", "public"}, {"", ""}, {"scratch", ""}, {"", "tmp"}} {
		if err := s.Consume(ctx, a.ID, r.ConnectionID, c.db, c.schema, r.SQL); code(err) != errs.PermissionDenied {
			t.Fatalf("database %q schema %q: want PERMISSION_DENIED, got %v", c.db, c.schema, err)
		}
	}
	// refusing did not use it up
	if err := s.Consume(ctx, a.ID, r.ConnectionID, "scratch", "tmp", r.SQL); err != nil {
		t.Fatalf("the approved target must still work once: %v", err)
	}
}

// F7: what a person reads must not be able to redraw itself.
func TestEscapeWritesHiddenCharactersOut(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT 1":               "SELECT 1",
		"a\nb\tc":                "a\nb\tc",
		"héllo 日本 😀":             "héllo 日本 😀",
		"x\x1b[2Ay":              `x\x1b[2Ay`,
		"x\ry":                   `x\x0dy`,
		"x\x00y\x7fz":            `x\x00y\x7fz`,
		"x\u0085y":               `x\x85y`,
		"a\u202eb\u202ac":        `a\u{202e}b\u{202a}c`,
		"a\u2066b\u2069":         `a\u{2066}b\u{2069}`,
		"a\u200bb\u200fc\ufeffd": `a\u{200b}b\u{200f}c\u{feff}d`,
		"a\u2028b\u2029":         `a\u{2028}b\u{2029}`,
		"a\u00adb":               `a\xadb`,
		"a\u2060b":               `a\u{2060}b`,
	} {
		if got := approval.Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
		if approval.HasHidden(in) != (in != want) {
			t.Errorf("HasHidden(%q) disagrees with Escape", in)
		}
	}
}
