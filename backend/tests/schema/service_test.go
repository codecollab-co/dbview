package schema_test

import (
	"context"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

func setup(t *testing.T) (*schema.Service, *testkit.Driver) {
	t.Helper()
	drv := &testkit.Driver{
		Catalogs: []domain.Catalog{{Name: "main"}, {Name: "other"}},
		Schemas: map[string][]domain.Schema{
			"main":  {{Name: "public"}, {Name: "pg_catalog", System: true}},
			"other": {{Name: "extra"}},
		},
		Objects: map[string][]domain.ObjectRef{
			"main/public/table": {{Schema: "public", Name: "orders", Kind: domain.KindTable}},
		},
		Tables: map[string]domain.TableDetail{
			"main/public/orders": {Columns: []domain.ColumnInfo{{Position: 1, Name: "id", TypeName: "bigint"}}, PrimaryKey: []string{"id"}},
		},
	}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", DefaultPort: 5432, Dialect: domain.DialectPostgres}, drv)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, &testkit.SeqIDs{}, testkit.FixedClock(time.Now(), time.Second))
	if _, err := conns.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
		Name: "main", TypeID: "postgres", Host: "h", Database: "main",
	}}); err != nil {
		t.Fatal(err)
	}
	return schema.New(conns), drv
}

func TestReadsMetadataThroughAConnectionName(t *testing.T) {
	ctx := context.Background()
	svc, _ := setup(t)

	dbs, err := svc.Databases(ctx, "main")
	if err != nil || len(dbs) != 2 {
		t.Fatalf("databases: %v %v", dbs, err)
	}
	schemas, err := svc.Schemas(ctx, "main", "")
	if err != nil || len(schemas) != 2 || !schemas[1].System {
		t.Fatalf("schemas: %v %v", schemas, err)
	}
	objs, err := svc.Objects(ctx, "main", "", "", domain.KindTable)
	if err != nil || len(objs) != 1 || objs[0].Name != "orders" {
		t.Fatalf("objects: %v %v", objs, err)
	}
	tbl, err := svc.Table(ctx, "main", "", "", "orders")
	if err != nil || tbl.PrimaryKey[0] != "id" {
		t.Fatalf("table: %v %v", tbl, err)
	}
}

func TestDatabaseOverrideOpensThatDatabase(t *testing.T) {
	svc, drv := setup(t)
	schemas, err := svc.Schemas(context.Background(), "main", "other")
	if err != nil || len(schemas) != 1 || schemas[0].Name != "extra" {
		t.Fatalf("schemas of other: %v %v", schemas, err)
	}
	if got := drv.Opened(); len(got) != 1 || got[0].Database != "other" {
		t.Fatalf("driver opened %+v", got)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	svc, _ := setup(t)
	if _, err := svc.Databases(ctx, "missing"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("unknown connection: %v", err)
	}
	if _, err := svc.Objects(ctx, "main", "", "", "bogus"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("bad kind: %v", err)
	}
	if _, err := svc.Table(ctx, "main", "", "", ""); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("empty table name: %v", err)
	}
	if _, err := svc.Table(ctx, "main", "", "", "ghost"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("unknown table: %v", err)
	}
}
