package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// ColumnValues, BuildTableQuery, Preview and Generate through the real adapter, on a SQLite file.
func TestW4ColumnValuesTableQueryAndTestData(t *testing.T) {
	a := start(t, "")
	ev := a.subscribe(app.EventTaskState)
	full, sess := sqliteConn(t, a, "full")
	ro, _ := sqliteConn(t, a, "read-only")
	ask, _ := sqliteConn(t, a, "ask")

	var vals struct {
		Values []struct {
			Value any   `json:"value"`
			Count int64 `json:"count"`
		} `json:"values"`
		NullCount int64 `json:"nullCount"`
		HasMore   bool  `json:"hasMore"`
	}
	a.must("QueryService.ColumnValues", api.ColumnValuesRequest{ConnectionID: full.ID, Table: "person", Column: "big"}, &vals)
	if len(vals.Values) != 2 || vals.NullCount != 1 || vals.HasMore {
		t.Fatalf("values: %+v", vals)
	}
	a.must("QueryService.ColumnValues", api.ColumnValuesRequest{ConnectionID: full.ID, Table: "person", Column: "name", Search: "A", Limit: 5}, &vals)
	if len(vals.Values) != 1 || vals.Values[0].Value != "ada" {
		t.Fatalf("search: %+v", vals)
	}
	a.wantCode("QueryService.ColumnValues", api.ColumnValuesRequest{ConnectionID: full.ID, Table: "person", Column: "nope"}, errs.InvalidArgument)
	a.wantCode("QueryService.ColumnValues", api.ColumnValuesRequest{ConnectionID: full.ID, Column: "name"}, errs.InvalidArgument)

	var q struct {
		SQL   string `json:"sql"`
		Where string `json:"where"`
	}
	a.must("QueryService.BuildTableQuery", api.BuildTableQueryRequest{ConnectionID: full.ID, Table: "person",
		Filters: []api.TableFilter{{Column: "name", Values: []json.RawMessage{[]byte(`"ada"`), []byte(`"it's"`)}, IncludeNull: true}}, OrderBy: []api.TableSort{{Column: "id", Desc: true}}}, &q)
	if !strings.Contains(q.Where, "'it''s'") {
		t.Fatalf("query: %+v", q)
	}
	if rows := a.runOne(t, sess.SessionID, q.SQL); len(rows) != 1 {
		t.Fatalf("the built query returned %v", rows)
	}
	a.wantCode("QueryService.BuildTableQuery", api.BuildTableQueryRequest{ConnectionID: full.ID, Table: "person", Filters: []api.TableFilter{{Column: "x; drop table person"}}}, errs.InvalidArgument)

	// A table to fill: a preview writes nothing and is allowed on a read-only connection.
	a.runOne(t, sess.SessionID, "CREATE TABLE shop (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE, qty INTEGER)")
	var pv testdata.Preview
	a.must("TestDataService.Preview", api.GenerateRequest{ConnectionID: ro.ID, Table: "person", Rows: 5, Seed: 3}, &pv)
	if len(pv.Columns) == 0 || pv.Rows != 5 {
		t.Fatalf("preview: %+v", pv)
	}
	a.wantCode("TestDataService.Generate", api.GenerateRequest{ConnectionID: ro.ID, Table: "person", Rows: 5}, errs.ReadonlyBlocked)
	a.wantCode("TestDataService.Generate", api.GenerateRequest{ConnectionID: ask.ID, Table: "person", Rows: 5}, errs.NeedsApproval)
	a.wantCode("TestDataService.Generate", api.GenerateRequest{ConnectionID: full.ID, Table: "person", Rows: 0}, errs.InvalidArgument)

	var tk task.Task
	a.must("TestDataService.Generate", api.GenerateRequest{ConnectionID: full.ID, Table: "person", Rows: 40, Seed: 9}, &tk)
	if tk.Kind != testdata.KindTestData || tk.ConnectionID != full.ID {
		t.Fatalf("task: %+v", tk)
	}
	if end := finish(t, ev, tk.ID); end.State != task.Succeeded {
		t.Fatalf("task ended %s: %+v", end.State, end)
	}
	if rows := a.runOne(t, sess.SessionID, "SELECT count(*) FROM person"); len(rows) != 1 || rows[0][0] != float64(43) {
		t.Fatalf("rows after the run: %v", rows)
	}
}
