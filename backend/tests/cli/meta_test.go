package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// TestMetaTableShowsEverything checks the human and JSON output of a table with indexes, a foreign key, constraints,
// a generated column, comments and stats.
func TestMetaTableShowsEverything(t *testing.T) {
	w := newFakeWorld(t)
	human := w.step(t, 0, "", "meta", "table", "main", "orders")
	golden(t, "meta_table_deep_human", human)
	for _, want := range []string{"public.orders (table)", "owner app, engine heap, rows ~1200, data 8.0 KiB, indexes 16.0 KiB", "comment: customer orders",
		"auto-increment", "generated stored: (qty * 2)", "who ordered", "indexes:", "orders_customer_idx", "foreign keys:", "public.customers (name)", "SET NULL", "unique constraints:",
		"check constraints:", "total_positive (total > 0)"} {
		if !strings.Contains(human, want) {
			t.Errorf("the table text lacks %q:\n%s", want, human)
		}
	}
	out := w.step(t, 0, "", "meta", "table", "main", "orders", "--json")
	golden(t, "meta_table_deep_json", out)
	var env struct {
		Data domain.TableDetail
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Data.Indexes) != 2 || len(env.Data.ForeignKeys) != 1 || env.Data.Stats == nil || *env.Data.Stats.RowEstimate != 1200 {
		t.Fatalf("%v %+v", err, env.Data)
	}
}

func TestMetaDDLOfOtherKindsAndSearchOptions(t *testing.T) {
	w := newFakeWorld(t)
	golden(t, "meta_ddl_function_human", w.step(t, 0, "", "meta", "ddl", "main", "total", "--kind", "function"))
	golden(t, "meta_ddl_table_json", w.step(t, 0, "", "meta", "ddl", "main", "orders", "--json"))
	w.step(t, 5, "", "meta", "ddl", "main", "total", "--kind", "trigger", "--on", "orders", "--json")

	w.drv.Columns = []domain.ColumnMatch{{Object: domain.ObjectRef{Schema: "public", Name: "orders", Kind: domain.KindTable}, Column: "customer"}}
	golden(t, "meta_search_columns_human", w.step(t, 0, "", "meta", "search", "main", "cust", "--columns"))
	out := w.step(t, 0, "", "meta", "search", "main", "ord", "--limit", "1", "--json")
	golden(t, "meta_search_limit_json", out)
	if !strings.Contains(out, `"truncated": true`) && !strings.Contains(out, `"truncated":true`) {
		t.Errorf("a limit of 1 must report truncation: %s", out)
	}
	w.step(t, 2, "", "meta", "search", "main", "x", "--kind", "bogus", "--json")
	// trigger and index lists name their table
	w.drv.Objects["main/public/trigger"] = []domain.ObjectRef{{Schema: "public", Name: "orders_audit", Kind: domain.KindTrigger, Table: "orders"}}
	w.drv.Objects["main/public/function"] = []domain.ObjectRef{{Schema: "public", Name: "total", Kind: domain.KindFunction, Args: "integer"}}
	golden(t, "meta_tables_trigger_human", w.step(t, 0, "", "meta", "tables", "main", "--kind", "trigger", "--schema", "public"))
	golden(t, "meta_tables_function_human", w.step(t, 0, "", "meta", "tables", "main", "--kind", "function", "--schema", "public"))
}
