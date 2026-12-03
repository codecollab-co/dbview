package app_test

import (
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// urlConn returns a connection form from a DBVIEW_TEST_* URL (see the Makefile) and its password.
func urlConn(t *testing.T, env, typeID, name string) (api.ConnectionInput, string) {
	t.Helper()
	raw := os.Getenv(env)
	if raw == "" {
		t.Skip(env + " is not set (see `make test-" + typeID + "`)")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("%s has no port: %v", env, err)
	}
	return api.ConnectionInput{Name: name, TypeID: typeID, Host: u.Hostname(), Port: port, Database: u.Path[1:],
		User: u.User.Username(), Mode: domain.ModeFull, TLS: "disable", Environment: "test"}, pw
}

// The MySQL family goes through the same adapter path as PostgreSQL: test, open, schema, a streamed
// result with types and NULL, a write in full mode and cancel.
func TestMySQLFamilyThroughTheAdapter(t *testing.T) {
	for _, db := range []struct{ env, typeID string }{{"DBVIEW_TEST_MYSQL", "mysql"}, {"DBVIEW_TEST_MARIADB", "mariadb"}} {
		t.Run(db.typeID, func(t *testing.T) {
			in, pw := urlConn(t, db.env, db.typeID, "e2e-"+db.typeID)
			a := start(t, "")
			var tr api.TestConnectionResponse
			a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: in, Secret: &pw}, &tr)
			if !tr.OK || tr.Server == nil {
				t.Fatalf("test failed: %+v", tr)
			}
			v := saveConn(t, a, in, pw)
			var info api.ConnectionInfo
			a.must("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, &info)
			if info.State != "open" || info.ServerVersion == "" {
				t.Fatalf("open: %+v", info)
			}
			var s app.SessionInfo
			a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
			var cats api.ListCatalogsResponse
			a.must("SchemaService.ListCatalogs", api.SessionRequest{SessionID: s.SessionID}, &cats)
			if !slices.ContainsFunc(cats.Items, func(c domain.Catalog) bool { return c.Name == in.Database }) {
				t.Fatalf("database %q not listed: %+v", in.Database, cats.Items)
			}
			rows := a.runOne(t, s.SessionID, "SELECT 1 AS n, 'héllo' AS s, NULL AS z, 9007199254740993 AS big")
			if len(rows) != 1 || rows[0][1] != "héllo" || rows[0][2] != nil || rows[0][3] != "9007199254740993" {
				t.Fatalf("cells: %v", rows)
			}

			a.runOne(t, s.SessionID, "CREATE TEMPORARY TABLE e2e_t (id INT PRIMARY KEY, v VARCHAR(20))")
			a.runOne(t, s.SessionID, "INSERT INTO e2e_t VALUES (1,'a'),(2,'b')")
			if rows := a.runOne(t, s.SessionID, "SELECT id, v FROM e2e_t ORDER BY id"); len(rows) != 2 || rows[1][1] != "b" {
				t.Fatalf("rows: %v", rows)
			}

			// A long statement is cancelled and the session stays usable.
			ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT SLEEP(30)"})
			time.Sleep(300 * time.Millisecond)
			a.must("QueryService.Cancel", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
			if got := a.waitDone(ex[0].ExecutionID); got.Status != app.StatusCancelled && got.Status != app.StatusDone {
				t.Fatalf("after cancel: %+v", got)
			}
			if rows := a.runOne(t, s.SessionID, "SELECT 2"); len(rows) != 1 {
				t.Fatalf("session unusable after cancel: %v", rows)
			}
		})
	}
}
