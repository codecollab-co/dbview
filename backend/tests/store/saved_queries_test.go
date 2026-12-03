package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

func TestSavedQueriesRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	if err := db.Connections().Save(ctx, sample("c1", "Main")); err != nil {
		t.Fatal(err)
	}
	repo := db.SavedQueries()
	at := time.Date(2026, 12, 2, 10, 0, 0, 5, time.UTC)
	a := query.SavedQuery{ID: "q1", ConnectionID: "c1", Folder: "reports", Name: "Daily", SQL: "SELECT 1", CreatedAt: at, UpdatedAt: at}
	b := query.SavedQuery{ID: "q2", Name: "Anywhere", SQL: "SELECT 2", CreatedAt: at, UpdatedAt: at}
	for _, q := range []query.SavedQuery{a, b} {
		if err := repo.Save(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.Get(ctx, "q1")
	if err != nil || got.ConnectionName != "Main" || got.Folder != "reports" || !got.CreatedAt.Equal(at) {
		t.Fatalf("%+v %v", got, err)
	}
	if all, _ := repo.List(ctx, query.SavedFilter{}); len(all) != 2 || all[0].Name != "Anywhere" {
		t.Fatalf("list all, folder-less first: %+v", all)
	}
	if one, _ := repo.List(ctx, query.SavedFilter{ConnectionID: "c1"}); len(one) != 1 || one[0].ID != "q1" {
		t.Fatalf("list one: %+v", one)
	}

	// Update by id keeps one row; the same name in the same place is a conflict, even for "any connection" and with other case.
	a.SQL = "SELECT 9"
	if err := repo.Save(ctx, a); err != nil {
		t.Fatal(err)
	}
	dup := query.SavedQuery{ID: "q3", Name: "ANYWHERE", SQL: "x", CreatedAt: at, UpdatedAt: at}
	if err := repo.Save(ctx, dup); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("duplicate name: %v", err)
	}
	dup.ConnectionID = "c1" // another scope: allowed
	if err := repo.Save(ctx, dup); err != nil {
		t.Fatal(err)
	}

	// Deleting a connection removes the queries tied to it.
	if err := db.Connections().Delete(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if all, _ := repo.List(ctx, query.SavedFilter{}); len(all) != 1 || all[0].ID != "q2" {
		t.Fatalf("after deleting the connection: %+v", all)
	}
	if err := repo.Delete(ctx, "q2"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, "q2"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := repo.Get(ctx, "q2"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("get after delete: %v", err)
	}
}
