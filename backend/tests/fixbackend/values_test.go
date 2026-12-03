package fixbackend_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
)

// A table and column name that need every kind of quoting. MariaDB and MySQL names cannot end in a space.
const (
	hostileTable = "t'a\"b`;--c"
	hostileText  = "s'\"`;--text"
	hostileNum   = "n\"`';x"
)

// lit writes a text literal that means s on every dialect used here (fixtures only).
func (r *rig) lit(s string) string {
	if r.dialect == domain.DialectMySQL || r.dialect == domain.DialectMariaDB {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

var fixtureTexts = []string{"a", "a", "a", "b", "b", "", "", "it's", `back\slash`, "100%_x", "line1\nline2", "Ünï 日本語", `x') OR 1=1 --`}
var fixtureNums = []string{"1", "1", "2", "2", "NULL", "3", "3", "4", "5", "6", "7", "8", "9"}

// fixture creates the hostile-named table. Text NULL rows: ids 6 and 7 hold ” (not NULL) ... nulls are added below.
func (r *rig) fixture() {
	r.t.Helper()
	r.drop(hostileTable)
	r.sql("CREATE TABLE " + r.q(hostileTable) + " (id INTEGER PRIMARY KEY, " + r.q(hostileText) + " VARCHAR(200), " + r.q(hostileNum) + " INTEGER, price DECIMAL(10,2))")
	var values []string
	for i, txt := range fixtureTexts {
		values = append(values, "("+strconv.Itoa(i+1)+", "+r.lit(txt)+", "+fixtureNums[i]+", 1.50)")
	}
	values = append(values, "(100, NULL, 1, NULL)", "(101, NULL, 2, NULL)", "(102, NULL, NULL, 2.00)")
	r.sql("INSERT INTO " + r.q(hostileTable) + " VALUES " + strings.Join(values, ", "))
}

func (r *rig) values(req query.ColumnValuesRequest) (query.ColumnValuesResult, error) {
	req.Connection, req.Caller = string(r.conn.ID), ui
	return r.a.Query.ColumnValues(r.ctx, req)
}

func TestColumnValuesTable(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		res, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileText})
		if err != nil {
			t.Fatal(err)
		}
		if res.NullCount != 3 || res.HasMore || res.Limit != 200 {
			t.Fatalf("nulls %d more %v limit %d", res.NullCount, res.HasMore, res.Limit)
		}
		// The most frequent value comes first, then the two with 2 rows (their order is the server's collation), and nothing is cut or merged.
		if len(res.Values) != 9 || res.Values[0].Value.Text != "a" || res.Values[0].Count != 3 || res.Values[1].Count != 2 || res.Values[2].Count != 2 || res.Values[3].Count != 1 {
			t.Fatalf("values: %+v", res.Values)
		}
		seen := map[string]int64{}
		for _, v := range res.Values {
			seen[v.Value.Text] = v.Count
		}
		for _, want := range []string{"it's", `back\slash`, "100%_x", "line1\nline2", "Ünï 日本語", `x') OR 1=1 --`} {
			if seen[want] != 1 {
				t.Errorf("value %q count %d", want, seen[want])
			}
		}
		if seen[""] != 2 {
			t.Errorf("the empty string is its own value, separate from NULL: %v", seen)
		}

		// Types are kept.
		num, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileNum})
		if err != nil {
			t.Fatal(err)
		}
		if num.NullCount != 2 || num.Values[0].Count != 3 || num.Values[0].Value.Kind != domain.CellInt || num.Values[0].Value.Int != 1 {
			t.Fatalf("numbers: %+v nulls %d", num.Values[:2], num.NullCount)
		}
		if raw, _ := json.Marshal(num.Values[0].Value); string(raw) != "1" {
			t.Fatalf("an int stays a JSON number: %s", raw)
		}
		dec, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: "price"})
		if err != nil || dec.Values[0].Value.Kind == domain.CellText {
			t.Fatalf("decimal column: %+v %v", dec.Values, err)
		}

		// Search: ignores case, % and _ are literal, finds non-ASCII text, leaves the NULL count alone.
		for _, tc := range []struct {
			search string
			want   int
		}{{"A", 1}, {"%", 1}, {"_", 1}, {"100%_", 1}, {"'", 2}, {`\`, 1}, {"\n", 1}, {"日本", 1}, {"zzz", 0}, {"!", 0}, {"1=1 --", 1}} {
			got, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileText, Search: tc.search})
			if err != nil {
				t.Fatalf("search %q: %v", tc.search, err)
			}
			// "A" also matches "back\slash"? no: it holds an a, so it matches both "a" and "back\slash".
			want := tc.want
			if tc.search == "A" {
				want = 2
			}
			if len(got.Values) != want || got.NullCount != 3 {
				t.Errorf("search %q: %d values, want %d (%+v)", tc.search, len(got.Values), want, got.Values)
			}
		}

		// Limit and hasMore.
		few, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileText, Limit: 3})
		if err != nil || len(few.Values) != 3 || !few.HasMore || few.Limit != 3 {
			t.Fatalf("limit 3: %+v %v", few, err)
		}
		exact, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileText, Limit: 9})
		if err != nil || len(exact.Values) != 9 || exact.HasMore {
			t.Fatalf("limit 9: %d more %v %v", len(exact.Values), exact.HasMore, err)
		}

		// Bad requests.
		for name, req := range map[string]query.ColumnValuesRequest{
			"limit over cap":  {Table: hostileTable, Column: hostileText, Limit: 1001},
			"negative limit":  {Table: hostileTable, Column: hostileText, Limit: -1},
			"unknown column":  {Table: hostileTable, Column: "nope"},
			"column in quote": {Table: hostileTable, Column: hostileText + `" FROM x; DROP TABLE y; --`},
			"no column":       {Table: hostileTable},
			"table and sql":   {Table: hostileTable, SQL: "SELECT 1", Column: "a"},
			"neither":         {Column: "a"},
			"bad timeout":     {Table: hostileTable, Column: hostileText, Timeout: -1},
		} {
			if _, err := r.values(req); codeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := r.values(query.ColumnValuesRequest{Table: "no_such_table_w4", Column: "a"}); codeOf(err) != errs.NotFound {
			t.Errorf("missing table: %v", err)
		}
		// The table is still there: nothing was run from a hostile column name.
		if got := r.sql("SELECT COUNT(*) FROM " + r.q(hostileTable)); got[0][0] != "16" {
			t.Fatalf("rows: %v", got)
		}
	})
}

func TestColumnValuesSQLAndLongCells(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		// A saved query: its result, not the table, is the source. A trailing comment must not break it.
		res, err := r.values(query.ColumnValuesRequest{Column: "label", SQL: "SELECT " + r.q(hostileText) + " AS label FROM " + r.q(hostileTable) + " WHERE id < 6 -- note"})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Values) != 2 || res.Values[0].Value.Text != "a" || res.Values[0].Count != 3 || res.NullCount != 0 {
			t.Fatalf("sql mode: %+v", res)
		}
		for _, bad := range []string{"DELETE FROM " + r.q(hostileTable), "SELECT 1; SELECT 2", "SELECT 1; DROP TABLE " + r.q(hostileTable)} {
			if _, err := r.values(query.ColumnValuesRequest{Column: "x", SQL: bad}); err == nil {
				t.Errorf("%q should be refused", bad)
			}
		}
		if got := r.sql("SELECT COUNT(*) FROM " + r.q(hostileTable)); got[0][0] != "16" {
			t.Fatalf("rows after refusals: %v", got)
		}

		// A cell longer than 64 KB is cut like a cell and keeps its size.
		long := map[domain.Dialect]string{
			domain.DialectPostgres: "repeat('x', 70000)", domain.DialectMySQL: "REPEAT('x', 70000)",
			domain.DialectMariaDB: "REPEAT('x', 70000)", domain.DialectSQLite: "replace(hex(zeroblob(35000)), '0', 'x')",
		}[r.dialect]
		r.drop("w4_long")
		longType := "TEXT"
		if r.dialect == domain.DialectMySQL || r.dialect == domain.DialectMariaDB {
			longType = "LONGTEXT"
		}
		r.sql("CREATE TABLE w4_long (id INTEGER PRIMARY KEY, body " + longType + ")")
		r.sql("INSERT INTO w4_long VALUES (1, " + long + ")")
		got, err := r.values(query.ColumnValuesRequest{Table: "w4_long", Column: "body"})
		if err != nil || len(got.Values) != 1 {
			t.Fatalf("long: %+v %v", got, err)
		}
		if v := got.Values[0].Value; !v.Truncated || len(v.Text) > domain.MaxCellBytes || v.Size != 70000 {
			t.Fatalf("long cell: truncated %v len %d size %d", v.Truncated, len(v.Text), v.Size)
		}
	})
}

func TestColumnValuesJSONColumnOnPostgres(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		if r.dialect != domain.DialectPostgres {
			t.Skip("json and boolean columns of PostgreSQL")
		}
		r.drop("w4_json")
		r.sql(`CREATE TABLE w4_json (id int PRIMARY KEY, doc json, flag boolean)`)
		r.sql(`INSERT INTO w4_json VALUES (1, '{"a":1}', true), (2, '{"a":1}', false), (3, NULL, true)`)
		res, err := r.values(query.ColumnValuesRequest{Table: "w4_json", Column: "doc"})
		if err != nil || len(res.Values) != 1 || res.Values[0].Count != 2 || res.NullCount != 1 {
			t.Fatalf("json: %+v %v", res, err)
		}
		// The text form comes back, and the table filter accepts it.
		out, err := r.a.Query.BuildTableQuery(r.ctx, query.TableQueryRequest{Connection: string(r.conn.ID), Table: "w4_json", Caller: ui,
			Filters: []query.TableFilter{{Column: "doc", Values: []json.RawMessage{json.RawMessage(strconv.Quote(res.Values[0].Value.Text))}}}})
		if err != nil {
			t.Fatal(err)
		}
		if rows := r.sql(out.SQL); len(rows) != 2 {
			t.Fatalf("%s -> %v", out.SQL, rows)
		}
		b, err := r.values(query.ColumnValuesRequest{Table: "w4_json", Column: "flag"})
		if err != nil || b.Values[0].Value.Kind != domain.CellBool || b.Values[0].Count != 2 {
			t.Fatalf("bool: %+v %v", b, err)
		}
		out, err = r.a.Query.BuildTableQuery(r.ctx, query.TableQueryRequest{Connection: string(r.conn.ID), Table: "w4_json", Caller: ui,
			Filters: []query.TableFilter{{Column: "flag", Values: []json.RawMessage{json.RawMessage("false")}}}})
		if err != nil || len(r.sql(out.SQL)) != 1 {
			t.Fatalf("bool filter: %s %v", out.SQL, err)
		}
	})
}

// A slow source SQL per dialect: it keeps the server busy for many seconds.
func slowSQL(d domain.Dialect) string {
	switch d {
	case domain.DialectPostgres:
		return "SELECT pg_sleep(20)::text AS c"
	case domain.DialectMySQL, domain.DialectMariaDB:
		return "SELECT SLEEP(20) AS c"
	}
	return "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 2000000000) SELECT x AS c FROM c"
}

func TestColumnValuesTimeoutAndCancel(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		start := time.Now()
		_, err := r.values(query.ColumnValuesRequest{Column: "c", SQL: slowSQL(r.dialect), Timeout: 400 * time.Millisecond})
		if codeOf(err) != errs.Timeout {
			t.Fatalf("timeout: %v", err)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("the timeout took %v", time.Since(start))
		}

		ctx, cancel := context.WithCancel(r.ctx)
		time.AfterFunc(300*time.Millisecond, cancel)
		start = time.Now()
		_, err = r.a.Query.ColumnValues(ctx, query.ColumnValuesRequest{Connection: string(r.conn.ID), Column: "c", SQL: slowSQL(r.dialect), Caller: ui})
		if codeOf(err) != errs.Cancelled {
			t.Fatalf("cancel: %v", err)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("the cancel took %v", time.Since(start))
		}
		// The connection still works afterwards.
		if got := r.sql("SELECT 1"); got[0][0] != "1" {
			t.Fatal(got)
		}
	})
}

func TestColumnValuesReadOnlyConnectionAndNoHistory(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.fixture()
		before, _ := r.a.Query.History(r.ctx, string(r.conn.ID), 1000)
		if _, err := r.values(query.ColumnValuesRequest{Table: hostileTable, Column: hostileText}); err != nil {
			t.Fatal(err)
		}
		after, _ := r.a.Query.History(r.ctx, string(r.conn.ID), 1000)
		if len(after) != len(before) {
			t.Fatalf("the value list wrote %d history entries", len(after)-len(before))
		}
	})
}
