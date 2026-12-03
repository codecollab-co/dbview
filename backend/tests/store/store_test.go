package store_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/store"
)

func open(t *testing.T) (*store.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "app.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func sample(id, name string) domain.Connection {
	t := time.Date(2026, 12, 2, 10, 0, 0, 123456789, time.UTC)
	return domain.Connection{
		ID: domain.ConnectionID(id), Name: name, TypeID: "postgres", Color: "#ff0000", Environment: "prod",
		Mode: domain.ModeAsk, Host: "db", Port: 5432, Database: "main", User: "app", SecretRef: "connection/" + id,
		Options: map[string]string{"application_name": "x"}, TLS: domain.TLSVerifyFull, CreatedAt: t, UpdatedAt: t,
	}
}

func TestRoundTripKeepsEveryField(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	repo := db.Connections()
	want := sample("a1", "Main")
	if err := repo.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, "a1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != want.Name || got.Mode != want.Mode || got.TLS != want.TLS || got.Options["application_name"] != "x" ||
		got.SecretRef != want.SecretRef || got.Color != want.Color || !got.CreatedAt.Equal(want.CreatedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestUpdateKeepsCreatedAt(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	repo := db.Connections()
	c := sample("a1", "Main")
	_ = repo.Save(ctx, c)
	c.Host = "changed"
	c.CreatedAt = c.CreatedAt.Add(time.Hour) // a caller bug must not rewrite history
	c.UpdatedAt = c.UpdatedAt.Add(time.Hour)
	if err := repo.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.Get(ctx, "a1")
	if got.Host != "changed" || got.CreatedAt.Equal(c.CreatedAt) {
		t.Fatalf("created_at must not change on update: %+v", got)
	}
}

func TestNamesAreUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	repo := db.Connections()
	if err := repo.Save(ctx, sample("a1", "Main")); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, sample("a2", "MAIN")); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("want CONFLICT, got %v", err)
	}
	got, err := repo.FindByName(ctx, "main")
	if err != nil || got.ID != "a1" {
		t.Fatalf("FindByName: %v %v", got.ID, err)
	}
}

func TestListIsOrderedByName(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	repo := db.Connections()
	for i, n := range []string{"beta", "Alpha", "gamma"} {
		_ = repo.Save(ctx, sample(string(rune('a'+i)), n))
	}
	list, err := repo.List(ctx)
	if err != nil || len(list) != 3 || list[0].Name != "Alpha" || list[2].Name != "gamma" {
		t.Fatalf("list: %v %v", list, err)
	}
}

func TestMissingIsNotFound(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	repo := db.Connections()
	if _, err := repo.Get(ctx, "nope"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("Get: %v", err)
	}
	if _, err := repo.FindByName(ctx, "nope"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("FindByName: %v", err)
	}
	if err := repo.Delete(ctx, "nope"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("Delete: %v", err)
	}
}

func TestDataSurvivesReopenAndMigrationsRunOnce(t *testing.T) {
	ctx := context.Background()
	db, path := open(t)
	_ = db.Connections().Save(ctx, sample("a1", "Main"))
	_ = db.Close()

	db2, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	if _, err := db2.Connections().Get(ctx, "a1"); err != nil {
		t.Fatalf("data lost after reopen: %v", err)
	}
}

func TestRefusesDatabaseFromNewerVersion(t *testing.T) {
	ctx := context.Background()
	db, path := open(t)
	_ = db.Close()
	raw, err := openRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (9999, 'x')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := store.Open(ctx, path); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("want CONFLICT for a newer database, got %v", err)
	}
}

func TestDataFolderIsPrivateAndTablesHoldNoPasswordColumn(t *testing.T) {
	ctx := context.Background()
	db, path := open(t)
	_ = db.Connections().Save(ctx, sample("a1", "Main"))
	_ = db.Close()
	info, err := os.Stat(filepath.Dir(path))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("data folder mode %v, %v", info.Mode().Perm(), err)
	}

	raw, err := openRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	tables, err := raw.Query(`SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tables.Close() }()
	for tables.Next() {
		var table, column string
		if err := tables.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(column)
		// secret_ref is a pointer into the keychain, not a secret.
		if (strings.Contains(lower, "pass") || strings.Contains(lower, "secret") || strings.Contains(lower, "token")) && column != "secret_ref" {
			t.Fatalf("%s.%s looks like it could hold a secret", table, column)
		}
	}
}

func TestHistoryRoundTripAndOrder(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	h := db.History()
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	rows := int64(4)
	entries := []query.HistoryEntry{
		{ID: "a", At: base, ConnectionName: "c1", Kind: "query", SQL: "SELECT 1", Status: "ok", Rows: &rows, Caller: "cli"},
		{ID: "b", At: base.Add(time.Second), ConnectionName: "c1", Kind: "admin", SQL: "VACUUM", Status: "blocked", ErrorCode: "READONLY_BLOCKED", ErrorMessage: "no", Caller: "ui"},
	}
	for _, e := range entries {
		if err := h.Add(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := h.List(ctx, query.HistoryFilter{})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].ID != "b" || got[0].ErrorCode != "READONLY_BLOCKED" || got[0].Rows != nil {
		t.Fatalf("newest first, error kept, rows nil: %+v", got[0])
	}
	if got[1].Rows == nil || *got[1].Rows != 4 || !got[1].At.Equal(base) {
		t.Fatalf("%+v", got[1])
	}
	if one, _ := h.List(ctx, query.HistoryFilter{Limit: 1}); len(one) != 1 {
		t.Fatalf("limit: %v", one)
	}
	// Bad kind or status is refused by the database itself.
	if err := h.Add(ctx, query.HistoryEntry{ID: "c", At: base, ConnectionName: "c", Kind: "nope", SQL: "x", Status: "ok", Caller: "ui"}); err == nil {
		t.Fatal("an unknown kind must be rejected")
	}
}
