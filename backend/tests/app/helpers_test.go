package app_test

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"

	_ "modernc.org/sqlite"
)

// pgConn returns a connection form for the Docker PostgreSQL, and the password. Skips without DBVIEW_TEST_PG.
func pgConn(t *testing.T, name string) (api.ConnectionInput, string) {
	t.Helper()
	raw := os.Getenv("DBVIEW_TEST_PG")
	if raw == "" {
		t.Skip("DBVIEW_TEST_PG is not set (see `make test-pg`)")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("DBVIEW_TEST_PG has no port: %v", err)
	}
	return api.ConnectionInput{Name: name, TypeID: "postgres", Host: u.Hostname(), Port: port, Database: u.Path[1:],
		User: u.User.Username(), Mode: "full", TLS: "disable", Environment: "test"}, pw
}

// sqliteFile creates a SQLite database with a small table and returns its path.
func sqliteFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE person (id INTEGER PRIMARY KEY, name TEXT NOT NULL, big INTEGER);
		INSERT INTO person VALUES (1,'ada',9007199254740993),(2,'bob',NULL),(3,'cy',3);`); err != nil {
		t.Fatal(err)
	}
	return path
}

// saveConn saves a connection and returns its view.
func saveConn(t *testing.T, a *adapter, in api.ConnectionInput, secret string) api.ConnectionView {
	t.Helper()
	req := api.SaveConnectionRequest{Connection: in}
	if secret != "" {
		req.Secret = &secret
	}
	var v api.ConnectionView
	a.must("ConnectionService.SaveConnection", req, &v)
	return v
}

// sqliteConn saves a SQLite connection in the given mode and opens a console session on it.
func sqliteConn(t *testing.T, a *adapter, mode string) (api.ConnectionView, app.SessionInfo) {
	t.Helper()
	v := saveConn(t, a, api.ConnectionInput{Name: "lite-" + mode, TypeID: "sqlite", Database: sqliteFile(t), Mode: domain.AccessMode(mode)}, "")
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	return v, s
}
