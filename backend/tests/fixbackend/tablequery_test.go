package fixbackend_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

func raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (r *rig) build(filters []query.TableFilter, order ...query.TableSort) (query.TableQueryResult, error) {
	return r.a.Query.BuildTableQuery(r.ctx, query.TableQueryRequest{Connection: string(r.conn.ID), Table: hostileTable, Filters: filters, OrderBy: order, Caller: ui})
}

func (r *rig) count(sql string) int { return len(r.sql(sql)) }

// Every value ColumnValues returns, sent back as a filter, selects exactly its rows.
func TestTableFilterRoundTrip(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		for _, col := range []string{hostileText, hostileNum, "price"} {
			vals, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: col})
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range vals.Values {
				out, err := r.build([]query.TableFilter{{Column: col, Values: []json.RawMessage{raw(v.Value)}}})
				if err != nil {
					t.Fatalf("%s=%v: %v", col, v.Value, err)
				}
				if got := r.count(out.SQL); int64(got) != v.Count {
					t.Errorf("%s=%q: %d rows, want %d\n%s", col, v.Value.Text, got, v.Count, out.SQL)
				}
			}
			out, err := r.build([]query.TableFilter{{Column: col, IncludeNull: true}})
			if err != nil || int64(r.count(out.SQL)) != vals.NullCount {
				t.Errorf("%s is null: %v %d vs %d", col, err, r.count(out.SQL), vals.NullCount)
			}
		}
	})
}

func TestTableFilterShapes(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		// Several values, a value and NULL, two filters ANDed, a numeric string on a number column.
		out, err := r.build([]query.TableFilter{{Column: hostileText, Values: []json.RawMessage{raw("a"), raw("b")}}})
		if err != nil || r.count(out.SQL) != 5 {
			t.Fatalf("in: %s %v", out.SQL, err)
		}
		out, err = r.build([]query.TableFilter{{Column: hostileText, Values: []json.RawMessage{raw("a")}, IncludeNull: true}})
		if err != nil || r.count(out.SQL) != 6 || !strings.Contains(out.Where, " OR ") {
			t.Fatalf("in or null: %s %v", out.SQL, err)
		}
		out, err = r.build([]query.TableFilter{{Column: hostileText, Values: []json.RawMessage{raw("a")}}, {Column: hostileNum, Values: []json.RawMessage{raw("1"), raw(2)}}})
		if err != nil || r.count(out.SQL) != 3 {
			t.Fatalf("and: %s %v", out.SQL, err)
		}
		out, err = r.build(nil, query.TableSort{Column: hostileNum, Desc: true}, query.TableSort{Column: "id"})
		if err != nil || out.Where != "" || !strings.Contains(out.SQL, " DESC, ") {
			t.Fatalf("order: %s %v", out.SQL, err)
		}
		if rows := r.sql(out.SQL); len(rows) != 16 {
			t.Fatalf("order rows: %d", len(rows))
		}

		// An injection attempt is only a value: it matches its own row and nothing else, and no table is dropped.
		evil := `x') OR 1=1 --`
		out, err = r.build([]query.TableFilter{{Column: hostileText, Values: []json.RawMessage{raw(evil), raw(`'; DROP TABLE x; --`), raw(`\`), raw(`\'`), raw("a\n")}}})
		if err != nil || r.count(out.SQL) != 1 {
			t.Fatalf("injection: %s %v", out.SQL, err)
		}
		// Hostile column and sort names are quoted, never pasted.
		for _, bad := range []string{`id; DROP TABLE x`, hostileText + `" --`, ""} {
			if _, err := r.build([]query.TableFilter{{Column: bad, Values: []json.RawMessage{raw("a")}}}); codeOf(err) != errs.InvalidArgument {
				t.Errorf("filter column %q: %v", bad, err)
			}
			if _, err := r.build(nil, query.TableSort{Column: bad}); codeOf(err) != errs.InvalidArgument {
				t.Errorf("sort column %q: %v", bad, err)
			}
		}
		for name, f := range map[string]query.TableFilter{
			"empty":     {Column: hostileText},
			"object":    {Column: hostileText, Values: []json.RawMessage{raw(map[string]int{"a": 1})}},
			"array":     {Column: hostileText, Values: []json.RawMessage{raw([]int{1})}},
			"null":      {Column: hostileText, Values: []json.RawMessage{json.RawMessage("null")}},
			"not json":  {Column: hostileText, Values: []json.RawMessage{json.RawMessage("{oops")}},
			"too many":  {Column: hostileText, Values: make([]json.RawMessage, 1001)},
			"unquoted":  {Column: hostileText, Values: []json.RawMessage{json.RawMessage("a")}},
			"nan value": {Column: hostileNum, Values: []json.RawMessage{json.RawMessage("NaN")}},
		} {
			if _, err := r.build([]query.TableFilter{f}); codeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := r.a.Query.BuildTableQuery(r.ctx, query.TableQueryRequest{Connection: string(r.conn.ID), Table: "no_such_table_w4", Caller: ui}); codeOf(err) != errs.NotFound {
			t.Errorf("missing table: %v", err)
		}
		if got := r.sql("SELECT COUNT(*) FROM " + r.q(hostileTable)); got[0][0] != "16" {
			t.Fatalf("rows: %v", got)
		}
	})
}

// A NUL character cannot be stored by PostgreSQL; MySQL and SQLite compare it as bytes.
func TestTableFilterNUL(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		out, err := r.build([]query.TableFilter{{Column: hostileText, Values: []json.RawMessage{raw("a\x00b")}}})
		if r.dialect == domain.DialectPostgres {
			if codeOf(err) != errs.NotSupported {
				t.Fatalf("postgres: %v", err)
			}
			return
		}
		if err != nil || r.count(out.SQL) != 0 {
			t.Fatalf("nul: %s %v", out.SQL, err)
		}
	})
}
