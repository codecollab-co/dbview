package query_test

import (
	"context"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

type savedRepo struct{ m map[string]query.SavedQuery }

func (r *savedRepo) List(_ context.Context, f query.SavedFilter) ([]query.SavedQuery, error) {
	out := []query.SavedQuery{}
	for _, q := range r.m {
		if f.ConnectionID == "" || q.ConnectionID == f.ConnectionID {
			out = append(out, q)
		}
	}
	return out, nil
}
func (r *savedRepo) Get(_ context.Context, id string) (query.SavedQuery, error) {
	if q, ok := r.m[id]; ok {
		return q, nil
	}
	return query.SavedQuery{}, errs.New(errs.NotFound, "no")
}
func (r *savedRepo) Save(_ context.Context, q query.SavedQuery) error { r.m[q.ID] = q; return nil }
func (r *savedRepo) Delete(_ context.Context, id string) error {
	if _, ok := r.m[id]; !ok {
		return errs.New(errs.NotFound, "no")
	}
	delete(r.m, id)
	return nil
}

func TestSavedQueries(t *testing.T) {
	ctx := context.Background()
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", DefaultPort: 5432, Dialect: domain.DialectPostgres}, &testkit.Driver{})
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Second)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, ids, clock)
	if _, err := conns.Save(ctx, conn.SaveInput{Connection: domain.Connection{Name: "db", TypeID: "postgres", Host: "h"}}); err != nil {
		t.Fatal(err)
	}
	s := query.NewSaved(conns, &savedRepo{m: map[string]query.SavedQuery{}}, ids, clock)

	a, err := s.Save(ctx, query.SaveInput{Name: " daily ", SQL: "SELECT 1", Connection: "db", Folder: "/reports/"})
	if err != nil || a.Name != "daily" || a.Folder != "reports" || a.ConnectionName != "db" {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := s.Save(ctx, query.SaveInput{Name: "any", SQL: "SELECT 2"})
	if err != nil || b.ConnectionID != "" {
		t.Fatalf("%+v %v", b, err)
	}
	if list, _ := s.List(ctx, "db"); len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("list for db: %+v", list)
	}
	if list, _ := s.List(ctx, ""); len(list) != 2 {
		t.Fatalf("list all: %+v", list)
	}
	if got, err := s.Resolve(ctx, "DAILY"); err != nil || got.ID != a.ID {
		t.Fatalf("by name: %+v %v", got, err)
	}
	if got, err := s.Resolve(ctx, b.ID); err != nil || got.Name != "any" {
		t.Fatalf("by id: %+v %v", got, err)
	}
	// Replacing keeps the creation time and moves the update time.
	up, err := s.Save(ctx, query.SaveInput{ID: a.ID, Name: "daily", SQL: "SELECT 3", Connection: "db"})
	if err != nil || !up.CreatedAt.Equal(a.CreatedAt) || !up.UpdatedAt.After(a.UpdatedAt) || up.SQL != "SELECT 3" {
		t.Fatalf("%+v %v", up, err)
	}
	// A second query with the same name makes a name ambiguous.
	if _, err := s.Save(ctx, query.SaveInput{Name: "daily", SQL: "SELECT 4"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, "daily"); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("ambiguous name: %v", err)
	}
	for name, in := range map[string]query.SaveInput{
		"no name": {SQL: "SELECT 1"}, "no sql": {Name: "x", SQL: " "}, "control char": {Name: "a\nb", SQL: "SELECT 1"},
	} {
		if _, err := s.Save(ctx, in); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.Save(ctx, query.SaveInput{Name: "x", SQL: "SELECT 1", Connection: "ghost"}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown connection: %v", err)
	}
	if _, err := s.Resolve(ctx, "ghost"); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown query: %v", err)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, a.ID); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("second delete: %v", err)
	}
}
