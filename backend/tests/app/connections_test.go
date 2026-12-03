package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	coreschema "github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func TestConnectionsCRUD(t *testing.T) {
	a := start(t, "")
	var empty api.ListConnectionsResponse
	a.must("ConnectionService.ListConnections", api.Empty{}, &empty)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("a new app lists %v, want an empty array", empty.Items)
	}
	var types api.ListDatabaseTypesResponse
	a.must("ConnectionService.ListDatabaseTypes", api.Empty{}, &types)
	if len(types.Items) < 3 {
		t.Fatalf("types: %+v", types.Items)
	}

	pw := "s3cret:value"
	v := saveConn(t, a, api.ConnectionInput{Name: "pg one", TypeID: "postgres", Host: "db.local", Database: "app", User: "u"}, pw)
	if v.ID == "" || !v.HasSecret || v.Port != 5432 || v.Mode != domain.ModeReadOnly || v.Environment != "dev" || v.State != "closed" {
		t.Fatalf("defaults not applied: %+v", v)
	}
	var raw map[string]any
	a.must("ConnectionService.GetConnection", api.IDRequest{ID: v.ID}, &raw)
	for k, val := range raw {
		if s, ok := val.(string); ok && s == pw {
			t.Fatalf("the password came back in field %s", k)
		}
	}
	if _, has := raw["secretRef"]; has {
		t.Fatal("secretRef is exposed")
	}

	// Update keeps the password unless told otherwise; a stale updatedAt is a CONFLICT.
	upd := api.ConnectionInput{ID: v.ID, Name: "pg renamed", TypeID: "postgres", Host: "db.local", Database: "app", User: "u"}
	var v2 api.ConnectionView
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: upd, UpdatedAt: &v.UpdatedAt}, &v2)
	if !v2.HasSecret || v2.Name != "pg renamed" {
		t.Fatalf("update lost the secret or name: %+v", v2)
	}
	stale := v.UpdatedAt.Add(-time.Hour)
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: upd, UpdatedAt: &stale}, errs.Conflict)
	var v3 api.ConnectionView
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: upd, ClearSecret: true}, &v3)
	if v3.HasSecret {
		t.Fatal("ClearSecret kept the secret")
	}

	// Validation and duplicates.
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: api.ConnectionInput{Name: "", TypeID: "postgres", Host: "h"}}, errs.InvalidArgument)
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: api.ConnectionInput{Name: "x", TypeID: "nosuchdb"}}, errs.InvalidArgument)
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: api.ConnectionInput{Name: "PG RENAMED", TypeID: "postgres", Host: "h"}}, errs.Conflict)

	var list api.ListConnectionsResponse
	a.must("ConnectionService.ListConnections", api.Empty{}, &list)
	if len(list.Items) != 1 {
		t.Fatalf("list: %+v", list.Items)
	}
	a.must("ConnectionService.DeleteConnection", api.IDRequest{ID: v.ID}, nil)
	a.wantCode("ConnectionService.GetConnection", api.IDRequest{ID: v.ID}, errs.NotFound)
	a.wantCode("ConnectionService.DeleteConnection", api.IDRequest{ID: v.ID}, errs.NotFound)
}

func TestTestConnection(t *testing.T) {
	cfg, pw := pgConn(t, "pg-test")
	a := start(t, "")
	var ok api.TestConnectionResponse
	a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: cfg, Secret: &pw}, &ok)
	if !ok.OK || ok.Server == nil || ok.Server.Product != "PostgreSQL" || len(ok.Steps) != 3 || ok.Error != nil {
		t.Fatalf("test report: %+v", ok)
	}
	bad := "wrong"
	var failed api.TestConnectionResponse
	a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: cfg, Secret: &bad}, &failed)
	if failed.OK || failed.Error == nil || failed.Error.Code != errs.AuthFailed {
		t.Fatalf("a wrong password must be a normal answer with AUTH_FAILED: %+v", failed)
	}
	// A saved connection tests with its stored password when none is typed.
	v := saveConn(t, a, cfg, pw)
	saved := cfg
	saved.ID = v.ID
	var viaStored api.TestConnectionResponse
	a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: saved}, &viaStored)
	if !viaStored.OK {
		t.Fatalf("stored password not used: %+v", viaStored)
	}
	var conns api.ListConnectionsResponse
	a.must("ConnectionService.ListConnections", api.Empty{}, &conns)
	if len(conns.Items) != 1 {
		t.Fatal("TestConnection must not save anything")
	}
}

func TestOpenConnectionSessionsAndSchema(t *testing.T) {
	cfg, pw := pgConn(t, "pg-schema")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	st := a.subscribe(app.EventConnectionState)

	var info api.ConnectionInfo
	a.must("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, &info)
	if info.Product != "PostgreSQL" || info.SessionID == "" || info.State != "open" {
		t.Fatalf("info: %+v", info)
	}
	var again api.ConnectionInfo
	a.must("ConnectionService.OpenConnection", api.IDRequest{ID: v.ID}, &again)
	if again.SessionID != info.SessionID {
		t.Fatal("OpenConnection must be idempotent")
	}
	var got api.ConnectionView
	a.must("ConnectionService.GetConnection", api.IDRequest{ID: v.ID}, &got)
	if got.State != "open" {
		t.Fatalf("state %s", got.State)
	}
	st.waitFor(5*time.Second, "open", func(e event) bool {
		var p app.ConnectionStateEvent
		e.into(t, &p)
		return p.State == "open"
	})
	states := []string{}
	for _, e := range st.all() {
		var p app.ConnectionStateEvent
		e.into(t, &p)
		states = append(states, p.State)
	}
	if len(states) < 2 || states[0] != "opening" || states[1] != "open" {
		t.Fatalf("connection.state order = %v", states)
	}

	// Metadata walk on the metadata session.
	var cats api.ListCatalogsResponse
	a.must("SchemaService.ListCatalogs", api.SessionRequest{SessionID: info.SessionID}, &cats)
	var schemas api.ListSchemasResponse
	a.must("SchemaService.ListSchemas", api.ListSchemasRequest{SessionID: info.SessionID}, &schemas)
	found := false
	for _, s := range schemas.Items {
		found = found || s.Name == "public"
	}
	if len(cats.Items) == 0 || !found {
		t.Fatalf("catalogs %v schemas %v", cats.Items, schemas.Items)
	}
	a.wantCode("SchemaService.ListSchemas", api.ListSchemasRequest{SessionID: info.SessionID, Catalog: "other_db"}, errs.InvalidArgument)

	var cons app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &cons)
	var r executeResp
	a.must("QueryService.Execute", api.ExecuteRequest{SessionID: cons.SessionID, SQL: "DROP TABLE IF EXISTS app_api_t; CREATE TABLE app_api_t (id int PRIMARY KEY, label text NOT NULL); INSERT INTO app_api_t VALUES (1,'a')"}, &r)
	for _, ex := range r.Executions {
		a.waitDone(ex.ExecutionID)
	}
	t.Cleanup(func() {
		var rr executeResp
		a.call("QueryService.Execute", api.ExecuteRequest{SessionID: cons.SessionID, SQL: "DROP TABLE IF EXISTS app_api_t"}, &rr)
	})
	var objs api.ListObjectsResponse
	a.must("SchemaService.ListObjects", api.ListObjectsRequest{SessionID: info.SessionID, Schema: "public", Kind: domain.KindTable, Search: "APP_API"}, &objs)
	if len(objs.Items) != 1 || objs.Items[0].Name != "app_api_t" {
		t.Fatalf("objects: %+v", objs.Items)
	}
	var tbl domain.TableDetail
	a.must("SchemaService.GetTable", api.GetTableRequest{SessionID: info.SessionID, Ref: objs.Items[0]}, &tbl)
	if len(tbl.Columns) != 2 || len(tbl.PrimaryKey) != 1 || tbl.PrimaryKey[0] != "id" {
		t.Fatalf("table: %+v", tbl)
	}
	if len(tbl.Indexes) != 1 || !tbl.Indexes[0].Primary || tbl.Stats == nil {
		t.Fatalf("the table must carry its key as an index and its stats: %+v", tbl)
	}
	a.wantCode("SchemaService.ListObjects", api.ListObjectsRequest{SessionID: info.SessionID, Kind: "nonsense"}, errs.InvalidArgument)

	// Every database of the server with its schemas, DDL of any kind, and search.
	var other api.ListSchemasResponse
	a.must("SchemaService.ListCatalogSchemas", api.ListCatalogSchemasRequest{SessionID: info.SessionID, Catalog: "postgres"}, &other)
	if len(other.Items) == 0 {
		t.Fatalf("schemas of another database: %+v", other)
	}
	a.wantCode("SchemaService.ListCatalogSchemas", api.ListCatalogSchemasRequest{SessionID: info.SessionID, Catalog: "no_such_db_r2"}, errs.ConnFailed)
	var ddl coreschema.DDL
	a.must("SchemaService.GetDDL", api.GetDDLRequest{SessionID: info.SessionID, Ref: objs.Items[0]}, &ddl)
	if !strings.Contains(ddl.SQL, "app_api_t") || ddl.Source != "catalog" {
		t.Fatalf("ddl: %+v", ddl)
	}
	a.wantCode("SchemaService.GetDDL", api.GetDDLRequest{SessionID: info.SessionID, Ref: domain.ObjectRef{Schema: "public", Name: "ghost_r2", Kind: domain.KindTable}}, errs.NotFound)
	var found2 coreschema.SearchResult
	a.must("SchemaService.SearchObjects", api.SearchObjectsRequest{SessionID: info.SessionID, Text: "app_api", Columns: true}, &found2)
	if len(found2.Matches) == 0 {
		t.Fatalf("search: %+v", found2)
	}
	a.wantCode("SchemaService.SearchObjects", api.SearchObjectsRequest{SessionID: info.SessionID, Text: ""}, errs.InvalidArgument)
	a.wantCode("SchemaService.ListCatalogs", api.SessionRequest{SessionID: "01234567-89ab-7def-8123-456789abcdef"}, errs.SessionClosed)

	// A console session that holds a cursor refuses metadata calls instead of hanging.
	a.must("QueryService.Execute", api.ExecuteRequest{SessionID: cons.SessionID, SQL: "SELECT generate_series(1, 200000000)"}, &r)
	a.waitRows(r.Executions[0].ExecutionID)
	a.wantCode("SchemaService.ListSchemas", api.ListSchemasRequest{SessionID: cons.SessionID}, errs.SessionBusy)

	// Closing the connection closes both sessions and says so.
	a.must("ConnectionService.CloseConnection", api.IDRequest{ID: v.ID}, nil)
	a.wantCode("SchemaService.ListCatalogs", api.SessionRequest{SessionID: info.SessionID}, errs.SessionClosed)
	a.wantCode("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: r.Executions[0].ExecutionID}, errs.NotFound)
	st.waitFor(5*time.Second, "closed", func(e event) bool {
		var p app.ConnectionStateEvent
		e.into(t, &p)
		return p.State == "closed"
	})
	a.must("ConnectionService.CloseSession", api.SessionRequest{SessionID: cons.SessionID}, nil) // closing twice is fine
}

func TestSetSessionScope(t *testing.T) {
	cfg, pw := pgConn(t, "pg-scope")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	var moved app.SessionInfo
	a.must("ConnectionService.SetSessionScope", api.SetSessionScopeRequest{SessionID: s.SessionID, Schema: "pg_catalog"}, &moved)
	if moved.SessionID != s.SessionID || moved.Schema != "pg_catalog" {
		t.Fatalf("scope: %+v", moved)
	}
	rows := a.runOne(t, s.SessionID, "SELECT current_schema()")
	if rows[0][0] != "pg_catalog" {
		t.Fatalf("current_schema = %v", rows[0][0])
	}
}

// F8: testing or saving a saved connection against another host must not use the stored password.
func TestStoredPasswordIsNotSentToAnotherHost(t *testing.T) {
	cfg, pw := pgConn(t, "pg-retarget")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	moved := cfg
	moved.ID = v.ID
	moved.Host = "localhost" // another name for the same machine is still another target
	a.wantCode("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: moved}, errs.InvalidArgument)
	a.wantCode("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: moved}, errs.InvalidArgument)
	var after api.ConnectionView
	a.must("ConnectionService.GetConnection", api.IDRequest{ID: v.ID}, &after)
	if after.Host != cfg.Host {
		t.Fatalf("the host changed to %q", after.Host)
	}
	// typing the password again is the way to move it
	var ok api.TestConnectionResponse
	a.must("ConnectionService.TestConnection", api.TestConnectionRequest{Connection: moved, Secret: &pw}, &ok)
	if !ok.OK {
		t.Fatalf("with the password typed again the test must run: %+v", ok)
	}
}

// F12: a session opened under the old mode, target or password must not survive the change.
func TestSavingAModeChangeClosesOpenSessions(t *testing.T) {
	a := start(t, "")
	in := api.ConnectionInput{Name: "lite", TypeID: "sqlite", Database: sqliteFile(t), Mode: domain.ModeFull}
	v := saveConn(t, a, in, "")
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	a.must("SchemaService.ListCatalogs", api.SessionRequest{SessionID: s.SessionID}, nil)

	in.ID, in.Name, in.Color = v.ID, "lite renamed", "#ff0000" // a label change leaves the session alone
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: in}, nil)
	a.must("SchemaService.ListCatalogs", api.SessionRequest{SessionID: s.SessionID}, nil)

	in.Mode = domain.ModeReadOnly // the session was opened writable: it must go
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: in}, nil)
	a.wantCode("SchemaService.ListCatalogs", api.SessionRequest{SessionID: s.SessionID}, errs.SessionClosed)

	var again app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &again)
	pw := "new"
	a.must("ConnectionService.SaveConnection", api.SaveConnectionRequest{Connection: in, Secret: &pw}, nil) // a new password
	a.wantCode("SchemaService.ListCatalogs", api.SessionRequest{SessionID: again.SessionID}, errs.SessionClosed)
}
