package schema_test

import (
	"context"
	"strings"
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

// dialectSetup is a service whose one connection uses the given dialect.
func dialectSetup(t *testing.T, d domain.Dialect, drv *testkit.Driver) *schema.Service {
	t.Helper()
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "db", DefaultPort: 1, Dialect: d}, drv)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, &testkit.SeqIDs{}, testkit.FixedClock(time.Now(), time.Second))
	if _, err := conns.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{Name: "c", TypeID: "db", Host: "h", Database: "main"}}); err != nil {
		t.Fatal(err)
	}
	return schema.New(conns)
}

func TestDDLCarriesTheDriversTextAndSaysWhoWroteIt(t *testing.T) {
	ctx := context.Background()
	drv := &testkit.Driver{DDLs: map[string]string{
		"main/public/table/orders":     "CREATE TABLE orders (id int);",
		"main/public/function/total":   "CREATE FUNCTION total() ...;",
		"main/public/trigger/orders_t": "CREATE TRIGGER orders_t ...;",
	}}
	pg := dialectSetup(t, domain.DialectPostgres, drv)
	got, err := pg.DDL(ctx, "c", "main", "public", "orders", domain.KindTable)
	if err != nil || got.SQL != "CREATE TABLE orders (id int);" || got.Source != "catalog" || got.Ref.Catalog != "main" {
		t.Fatalf("%+v %v", got, err)
	}
	my := dialectSetup(t, domain.DialectMySQL, drv)
	if got, err = my.DDL(ctx, "c", "main", "public", "orders", domain.KindTable); err != nil || got.Source != "server" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = my.DDLOf(ctx, "c", "main", domain.ObjectRef{Schema: "public", Name: "orders_t", Kind: domain.KindTrigger, Table: "orders"}); err != nil || got.Ref.Table != "orders" {
		t.Fatalf("trigger: %+v %v", got, err)
	}
	if got, err = my.DDLOf(ctx, "c", "main", domain.ObjectRef{Schema: "public", Name: "total", Kind: domain.KindFunction}); err != nil || got.SQL != "CREATE FUNCTION total() ...;" {
		t.Fatalf("function: %+v %v", got, err)
	}
}

func TestDDLRules(t *testing.T) {
	s := dialectSetup(t, domain.DialectPostgres, &testkit.Driver{})
	ctx := context.Background()
	if _, err := s.DDL(ctx, "c", "main", "public", "", domain.KindTable); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("no name: %v", err)
	}
	if _, err := s.DDL(ctx, "c", "main", "public", "orders", "bogus"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("bad kind: %v", err)
	}
	if _, err := s.DDL(ctx, "c", "main", "public", "ghost", domain.KindTable); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown table: %v", err)
	}
	if _, err := s.DDL(ctx, "missing", "main", "public", "orders", domain.KindTable); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown connection: %v", err)
	}
}

func TestSearch(t *testing.T) {
	drv := &testkit.Driver{
		Schemas: map[string][]domain.Schema{"main": {{Name: "public"}, {Name: "sales"}, {Name: "pg_catalog", System: true}}},
		Objects: map[string][]domain.ObjectRef{
			"main/public/table": {{Schema: "public", Name: "Orders", Kind: domain.KindTable}, {Schema: "public", Name: "users", Kind: domain.KindTable}},
			"main/public/view":  {{Schema: "public", Name: "order_totals", Kind: domain.KindView}},
			"main/sales/table":  {{Schema: "sales", Name: "orders_2026", Kind: domain.KindTable}},
		},
	}
	s := dialectSetup(t, domain.DialectPostgres, drv)
	ctx := context.Background()
	names := func(r schema.SearchResult) string {
		var n []string
		for _, m := range r.Matches {
			n = append(n, m.Schema+"."+m.Name)
		}
		return strings.Join(n, ",")
	}
	r, err := s.Search(ctx, "c", "main", "", "ORDER", nil)
	if err != nil || names(r) != "public.Orders,public.order_totals,sales.orders_2026" || r.Truncated {
		t.Fatalf("%s %+v %v", names(r), r, err)
	}
	if r, _ = s.Search(ctx, "c", "main", "sales", "order", []domain.ObjectKind{domain.KindTable}); names(r) != "sales.orders_2026" {
		t.Fatalf("one schema: %s", names(r))
	}
	if r, _ = s.Search(ctx, "c", "main", "", "zzz", nil); r.Matches == nil || len(r.Matches) != 0 {
		t.Fatalf("no match must be an empty list, got %#v", r.Matches)
	}
	if _, err = s.Search(ctx, "c", "main", "", "  ", nil); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("empty text: %v", err)
	}
	if _, err = s.Search(ctx, "c", "main", "", "x", []domain.ObjectKind{"bogus"}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("bad kind: %v", err)
	}
}

func TestSearchColumnsLimitAndKinds(t *testing.T) {
	drv := &testkit.Driver{
		Schemas: map[string][]domain.Schema{"main": {{Name: "public"}}},
		Objects: map[string][]domain.ObjectRef{
			"main/public/table":    {{Schema: "public", Name: "orders", Kind: domain.KindTable}, {Schema: "public", Name: "order_lines", Kind: domain.KindTable}, {Schema: "public", Name: "orders2", Kind: domain.KindTable}},
			"main/public/function": {{Schema: "public", Name: "order_total", Kind: domain.KindFunction, Args: "integer"}},
			"main/public/trigger":  {{Schema: "public", Name: "order_audit", Kind: domain.KindTrigger, Table: "orders"}},
		},
		Columns: []domain.ColumnMatch{
			{Object: domain.ObjectRef{Schema: "public", Name: "customers", Kind: domain.KindTable}, Column: "order_count"},
			{Object: domain.ObjectRef{Schema: "public", Name: "invoices", Kind: domain.KindView}, Column: "order_ref"},
		},
	}
	s := dialectSetup(t, domain.DialectPostgres, drv)
	ctx := context.Background()

	// the default kinds include functions, and a column match carries its column
	r, err := s.SearchObjects(ctx, "c", schema.SearchQuery{Database: "main", Text: "order", Columns: true})
	if err != nil || r.Truncated || len(r.Matches) != 6 {
		t.Fatalf("%+v %v", r, err)
	}
	last := r.Matches[5]
	if r.Matches[3].Kind != domain.KindFunction || r.Matches[3].Args != "integer" || last.Column != "order_ref" || last.Name != "invoices" || last.Kind != domain.KindView {
		t.Fatalf("matches: %+v", r.Matches)
	}
	// an explicit kind finds a trigger with its table
	if r, err = s.SearchObjects(ctx, "c", schema.SearchQuery{Database: "main", Text: "audit", Kinds: []domain.ObjectKind{domain.KindTrigger}}); err != nil || len(r.Matches) != 1 || r.Matches[0].Table != "orders" {
		t.Fatalf("trigger: %+v %v", r, err)
	}
	// the limit cuts the list and says so, in the object part and in the column part
	if r, err = s.SearchObjects(ctx, "c", schema.SearchQuery{Database: "main", Text: "order", Limit: 2}); err != nil || len(r.Matches) != 2 || !r.Truncated {
		t.Fatalf("limit: %+v %v", r, err)
	}
	if r, err = s.SearchObjects(ctx, "c", schema.SearchQuery{Database: "main", Text: "order", Kinds: []domain.ObjectKind{domain.KindIndex}, Columns: true, Limit: 1}); err != nil || len(r.Matches) != 1 || !r.Truncated || r.Matches[0].Column != "order_count" {
		t.Fatalf("column limit: %+v %v", r, err)
	}
}
