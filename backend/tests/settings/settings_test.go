package settings_test

import (
	"context"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/store"
)

func newService(t *testing.T) *settings.Service {
	t.Helper()
	db, err := store.Open(context.Background(), t.TempDir()+"/app.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return settings.New(db.Settings(), func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) })
}

func TestDefaultsSetAndUnset(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if e, err := s.Get(ctx, "query.limit"); err != nil || e.Value != "1000" || e.Source != "default" {
		t.Fatalf("%+v %v", e, err)
	}
	if e, err := s.Set(ctx, "query.limit", " 250 "); err != nil || e.Value != "250" || e.Source != "stored" {
		t.Fatalf("%+v %v", e, err)
	}
	if n, err := s.Int(ctx, "query.limit"); err != nil || n != 250 {
		t.Fatalf("%d %v", n, err)
	}
	if e, err := s.Set(ctx, "query.timeout", "90s"); err != nil || e.Value != "1m30s" {
		t.Fatalf("durations are stored in canonical form: %+v %v", e, err)
	}
	if d, err := s.Duration(ctx, "query.timeout"); err != nil || d != 90*time.Second {
		t.Fatalf("%v %v", d, err)
	}
	if e, err := s.Unset(ctx, "query.limit"); err != nil || e.Value != "1000" || e.Source != "default" {
		t.Fatalf("%+v %v", e, err)
	}
	if list, err := s.List(ctx); err != nil || len(list) != len(settings.Keys) {
		t.Fatalf("%v %v", list, err)
	}
}

func TestBadKeysAndValues(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	for _, tc := range [][2]string{
		{"query.limit", "0"}, {"query.limit", "abc"}, {"query.limit", "100001"}, {"query.pageSize", "-1"},
		{"query.timeout", "soon"}, {"query.timeout", "-5s"}, {"query.typo", "1"},
	} {
		if _, err := s.Set(ctx, tc[0], tc[1]); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%v: %v", tc, err)
		}
	}
	if _, err := s.Get(ctx, "nope"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("get unknown: %v", err)
	}
	if _, err := s.Unset(ctx, "nope"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("unset unknown: %v", err)
	}
}
