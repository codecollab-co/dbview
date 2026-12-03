package mcp_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/store"
)

type fakeClock struct{ ns atomic.Int64 }

func nowFunc() *fakeClock {
	c := &fakeClock{}
	c.ns.Store(time.Now().UnixNano())
	return c
}
func (c *fakeClock) Now() time.Time          { return time.Unix(0, c.ns.Load()).UTC() }
func (c *fakeClock) advance(d time.Duration) { c.ns.Add(int64(d)) }

// newApprovals opens the rig's database file a second time and builds an approval
// service on a controlled clock. SQLite allows both handles in WAL mode.
func newApprovals(t *testing.T, r *rig, c *fakeClock) *approval.Service {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(r.home, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return approval.New(db.Approvals(), domain.UUIDv7{}, c.Now)
}
