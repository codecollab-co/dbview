package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

type world struct {
	svc     *cli.Services
	secrets *secret.Memory
	drv     *testkit.Driver
}

func newWorld() *world {
	drv := &testkit.Driver{
		Password: "right",
		Info:     driver.ServerInfo{Product: "FakeDB", Version: "9.9"},
		Catalogs: []domain.Catalog{{Name: "main"}, {Name: "other"}},
		Schemas:  map[string][]domain.Schema{"main": {{Name: "public"}, {Name: "pg_catalog", System: true}}},
		Objects: map[string][]domain.ObjectRef{
			"main/public/table": {{Schema: "public", Name: "orders", Kind: domain.KindTable}},
		},
		Tables: map[string]domain.TableDetail{
			"main/public/orders": {
				Ref: domain.ObjectRef{Schema: "public", Name: "orders", Kind: domain.KindTable},
				Columns: []domain.ColumnInfo{
					{Position: 1, Name: "id", TypeName: "bigint", Default: "nextval('orders_id_seq')", AutoIncrement: true},
					{Position: 2, Name: "customer", TypeName: "text", Nullable: true, Comment: "who ordered"},
					{Position: 3, Name: "total", TypeName: "integer", Generated: &domain.Generated{Expression: "(qty * 2)", Stored: true}},
				},
				PrimaryKey: []string{"id"},
				Indexes: []domain.IndexInfo{
					{Name: "orders_pkey", Columns: []string{"id"}, Unique: true, Primary: true, Method: "btree"},
					{Name: "orders_customer_idx", Columns: []string{"lower(customer)"}, Method: "btree", Where: "customer IS NOT NULL", Include: []string{"total"}},
				},
				ForeignKeys: []domain.ForeignKey{{Name: "orders_customer_fk", Columns: []string{"customer"}, RefSchema: "public", RefTable: "customers", RefColumns: []string{"name"},
					OnUpdate: "NO ACTION", OnDelete: "SET NULL", Deferrable: true}},
				Uniques: []domain.UniqueConstraint{{Name: "orders_total_key", Columns: []string{"total"}}},
				Checks:  []domain.CheckConstraint{{Name: "total_positive", Expression: "(total > 0)"}},
				Comment: "customer orders", Owner: "app", Engine: "heap",
				Stats: &domain.TableStats{RowEstimate: new(int64(1200)), DataBytes: new(int64(8192)), IndexBytes: new(int64(16384))},
			},
		},
		DDLs: map[string]string{
			"main/public/table/orders":   "CREATE TABLE public.orders (\n    id bigint NOT NULL\n);\n\nCREATE INDEX orders_customer_idx ON public.orders (lower(customer));",
			"main/public/function/total": "CREATE FUNCTION public.total() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;",
		},
	}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, drv)
	secrets := secret.NewMemory()
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Second)
	conns := conn.New(testkit.NewRepo(), secrets, reg, &testkit.SeqIDs{}, clock)
	return &world{svc: &cli.Services{Connections: conns, Schema: schema.New(conns)}, secrets: secrets, drv: drv}
}

// step runs one command in the shared world and returns its stdout.
func (w *world) step(t *testing.T, wantCode int, stdin string, args ...string) string {
	t.Helper()
	stdout, stderr, code := runWith(t, w.svc, stdin, args...)
	if code != wantCode {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, stdout, stderr)
	}
	return stdout
}

const createArgs = "connections create --name main --host db.local --user app --database main --tls disable --password-stdin --json"

func TestConnectionLifecycleJSON(t *testing.T) {
	w := newWorld()
	golden(t, "conn_create_json", w.step(t, 0, "right\n", strings.Fields(createArgs)...))
	golden(t, "conn_list_json", w.step(t, 0, "", "connections", "list", "--json"))
	golden(t, "conn_get_json", w.step(t, 0, "", "connections", "get", "main", "--json"))
	golden(t, "conn_test_ok_json", w.step(t, 0, "", "connections", "test", "main", "--json"))
	golden(t, "conn_delete_needs_yes_json", w.step(t, 4, "", "connections", "delete", "main", "--json"))
	golden(t, "conn_delete_json", w.step(t, 0, "", "connections", "delete", "main", "--yes", "--json"))
	golden(t, "conn_list_empty_human", w.step(t, 0, "", "connections", "list"))
	if w.secrets.Len() != 0 {
		t.Fatal("deleting the connection must remove its password")
	}
}

func TestHumanOutputOfConnections(t *testing.T) {
	w := newWorld()
	w.step(t, 0, "right", "connections", "create", "--name", "main", "--host", "db.local", "--password-stdin")
	golden(t, "conn_list_human", w.step(t, 0, "", "connections", "list"))
	golden(t, "conn_get_human", w.step(t, 0, "", "connections", "get", "main"))
	golden(t, "conn_test_ok_human", w.step(t, 0, "", "connections", "test", "main"))
}

func TestPasswordNeverAppearsInOutput(t *testing.T) {
	w := newWorld()
	all := w.step(t, 0, "right\n", strings.Fields(createArgs)...)
	all += w.step(t, 0, "", "connections", "list", "--json")
	all += w.step(t, 0, "", "connections", "get", "main", "--json")
	all += w.step(t, 0, "", "connections", "test", "main", "--json")
	if strings.Contains(all, "right") {
		t.Fatalf("the password appears in output:\n%s", all)
	}
	stdout, stderr, _ := runWith(t, w.svc, "", "connections", "create", "--name", "second", "--host", "h", "--password-stdin", "--json")
	if strings.Contains(stdout+stderr, "right") {
		t.Fatal("password leaked")
	}
}

func TestFailedTestReturnsReportAndExitCode(t *testing.T) {
	w := newWorld()
	w.step(t, 0, "wrong\n", strings.Fields(createArgs)...)
	out := w.step(t, 3, "", "connections", "test", "main", "--json")
	golden(t, "conn_test_auth_failed_json", out)

	var env struct {
		OK    bool `json:"ok"`
		Data  struct{ Steps []struct{ OK bool } }
		Error struct{ Code string }
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if env.OK || env.Error.Code != "AUTH_FAILED" || len(env.Data.Steps) != 1 || env.Data.Steps[0].OK {
		t.Fatalf("envelope: %+v", env)
	}
}

func TestConnectionErrors(t *testing.T) {
	w := newWorld()
	w.step(t, 0, "right", strings.Fields(createArgs)...)
	cases := []struct {
		name  string
		stdin string
		code  int
		args  []string
	}{
		{"duplicate_name", "", 1, []string{"connections", "create", "--name", "MAIN", "--host", "h", "--json"}},
		{"bad_mode", "", 2, []string{"connections", "create", "--name", "x", "--host", "h", "--mode", "yolo", "--json"}},
		{"unknown_type", "", 2, []string{"connections", "create", "--name", "x", "--host", "h", "--type", "nosuchdb", "--json"}},
		{"missing_required_flag", "", 2, []string{"connections", "create", "--host", "h", "--json"}},
		{"empty_password_stdin", "\n", 2, []string{"connections", "create", "--name", "x", "--host", "h", "--password-stdin", "--json"}},
		{"get_unknown", "", 5, []string{"connections", "get", "nope", "--json"}},
		{"test_unknown", "", 5, []string{"connections", "test", "nope", "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			golden(t, "conn_err_"+tc.name, w.step(t, tc.code, tc.stdin, tc.args...))
		})
	}
}

func TestMetaCommands(t *testing.T) {
	w := newWorld()
	w.step(t, 0, "right", strings.Fields(createArgs)...)
	golden(t, "meta_databases_json", w.step(t, 0, "", "meta", "databases", "main", "--json"))
	golden(t, "meta_schemas_human", w.step(t, 0, "", "meta", "schemas", "main"))
	golden(t, "meta_tables_human", w.step(t, 0, "", "meta", "tables", "main"))
	golden(t, "meta_table_human", w.step(t, 0, "", "meta", "table", "main", "orders"))
	golden(t, "meta_table_json", w.step(t, 0, "", "meta", "table", "main", "orders", "--json"))
	golden(t, "meta_table_unknown_json", w.step(t, 5, "", "meta", "table", "main", "ghost", "--json"))
	golden(t, "meta_bad_kind_json", w.step(t, 2, "", "meta", "tables", "main", "--kind", "bogus", "--json"))
	golden(t, "types_human", w.step(t, 0, "", "types"))

	w.step(t, 0, "", "meta", "schemas", "main", "--database", "other", "--json")
	opened := w.drv.Opened()
	if got := opened[len(opened)-1].Database; got != "other" {
		t.Fatalf("--database must reach the driver, got %q", got)
	}
}

func TestCommandsWithoutServicesFailCleanly(t *testing.T) {
	stdout, _, code := run(t, "connections", "list", "--json")
	if code != 1 || !strings.Contains(stdout, `"INTERNAL"`) {
		t.Fatalf("code %d, stdout %s", code, stdout)
	}
}

func TestConnectionsUpdate(t *testing.T) {
	w := newWorld()
	w.step(t, 0, "right", "connections", "create", "--name", "main", "--host", "db.local", "--port", "5555", "--user", "u", "--password-stdin")
	get := func() map[string]any {
		var env struct{ Data map[string]any }
		if err := json.Unmarshal([]byte(w.step(t, 0, "", "connections", "get", "main", "--json")), &env); err != nil {
			t.Fatal(err)
		}
		return env.Data
	}

	// Only the flags given change. A new host needs the password again: the saved one is never sent to another server (F8).
	w.step(t, 0, "", "connections", "update", "main", "--env", "prod")
	w.step(t, 2, "", "connections", "update", "main", "--host", "new.local")
	if get()["host"] != "db.local" {
		t.Fatal("the host changed without the password")
	}
	w.step(t, 0, "right", "connections", "update", "main", "--host", "new.local", "--password-stdin")
	d := get()
	if d["host"] != "new.local" || d["environment"] != "prod" || d["port"] != float64(5555) || d["user"] != "u" || d["hasPassword"] != true {
		t.Fatalf("%v", d)
	}
	// A mode that can write needs --yes; lowering it does not.
	w.step(t, 4, "", "connections", "update", "main", "--mode", "full")
	if get()["mode"] != "read-only" {
		t.Fatal("mode changed without --yes")
	}
	w.step(t, 0, "", "connections", "update", "main", "--mode", "full", "--yes")
	w.step(t, 0, "", "connections", "update", "main", "--mode", "read-only")
	if get()["mode"] != "read-only" {
		t.Fatal("mode not lowered")
	}
	// Password: replace, then clear.
	w.step(t, 0, "newpw", "connections", "update", "main", "--password-stdin")
	if v, ok := w.secrets.Get("connection/00000000-0000-7000-8000-000000000001"); ok != nil || v.Reveal() != "newpw" {
		t.Fatalf("password not replaced: %v %v", v, ok)
	}
	w.step(t, 0, "", "connections", "update", "main", "--clear-password")
	if get()["hasPassword"] != false || w.secrets.Len() != 0 {
		t.Fatal("password not cleared")
	}
	// Bad input and unknown names.
	w.step(t, 2, "x", "connections", "update", "main", "--password-stdin", "--clear-password")
	w.step(t, 2, "", "connections", "update", "main", "--tls", "sometimes")
	w.step(t, 5, "", "connections", "update", "ghost", "--host", "h")
	w.step(t, 2, "", "connections", "update", "main", "--name", "")
}
