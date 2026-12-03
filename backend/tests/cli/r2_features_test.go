package cli_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/store"
)

// groupWorld is the fake world over a real store, so groups (which need real rows) work.
func groupWorld(t *testing.T) (*world, *conn.Service) {
	t.Helper()
	w := newWorld()
	count := []domain.Column{{Position: 1, Name: "count", Kind: domain.CellInt}}
	plan := []domain.Column{{Position: 1, Name: "QUERY PLAN", Kind: domain.CellText}}
	w.drv.Results = map[string]testkit.Result{
		"SELECT COUNT(*) FROM (SELECT * FROM orders\n) AS dbview_count":                                                                                              {Columns: count, Rows: []domain.Row{{domain.Int(7)}}},
		"SELECT COUNT(*) FROM (SELECT * FROM (SELECT 1 AS one FROM (SELECT * FROM orders\n) AS dbview_cap) AS _dbview_page LIMIT 100001 OFFSET 0\n) AS dbview_count": {Columns: count, Rows: []domain.Row{{domain.Int(7)}}},
		"EXPLAIN (FORMAT JSON) SELECT * FROM orders":                                                                                                                 {Columns: plan, Rows: []domain.Row{{domain.Text(`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":1234.4}}]`)}}},
	}
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, w.drv)
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Second)
	conns := conn.New(db.Connections(), w.secrets, reg, ids, clock).WithGroups(db.Groups())
	w.svc = &cli.Services{Connections: conns, Schema: schema.New(conns), Query: query.New(conns, db.History(), ids, clock),
		Saved: query.NewSaved(conns, db.SavedQueries(), ids, clock), Settings: settings.New(db.Settings(), clock)}
	w.step(t, 0, "right", strings.Fields(createArgs)...)
	return w, conns
}

func TestConnectionsGroupFlags(t *testing.T) {
	ctx := context.Background()
	w, conns := groupWorld(t)
	w.step(t, 0, "right", strings.Fields(strings.Replace(createArgs, "--name main", "--name second", 1))...)
	if _, err := conns.SaveGroup(ctx, conn.GroupInput{Name: "Prod", Color: "red"}); err != nil {
		t.Fatal(err)
	}

	// Without groups the table has no group column; the JSON is the old shape.
	golden(t, "conn_list_ungrouped_human", w.step(t, 0, "", "connections", "list"))
	golden(t, "conn_update_group_json", w.step(t, 0, "", "connections", "update", "main", "--group", "prod", "--json"))
	golden(t, "conn_list_grouped_human", w.step(t, 0, "", "connections", "list"))
	golden(t, "conn_list_group_json", w.step(t, 0, "", "connections", "list", "--group", "Prod", "--json"))
	golden(t, "conn_list_group_none_human", w.step(t, 0, "", "connections", "list", "--group", "none"))

	w.step(t, 5, "", "connections", "update", "main", "--group", "nope", "--json")
	w.step(t, 5, "", "connections", "list", "--group", "nope", "--json")
	// An empty value takes the connection out of its group.
	w.step(t, 0, "", "connections", "update", "main", "--group", "", "--json")
	var env struct {
		Data []struct{ Name, Group string }
	}
	if err := json.Unmarshal([]byte(w.step(t, 0, "", "connections", "list", "--json")), &env); err != nil {
		t.Fatal(err)
	}
	for _, c := range env.Data {
		if c.Group != "" {
			t.Fatalf("still grouped: %+v", env.Data)
		}
	}
}

func TestSQLCountModes(t *testing.T) {
	w, _ := groupWorld(t)
	golden(t, "sql_count_mode_exact_json", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "exact", "--json"))
	golden(t, "sql_count_mode_auto_human", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "auto"))
	golden(t, "sql_count_mode_estimate_json", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "estimate", "--json"))
	golden(t, "sql_count_mode_estimate_human", w.step(t, 0, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "estimate"))
	w.step(t, 2, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "fast", "--json")
	w.step(t, 2, "", "sql", "count", "main", "--sql", "SELECT * FROM orders", "--mode", "auto", "--cap", "-1", "--json")
}

func TestSettingsEditorAndShortcutKeys(t *testing.T) {
	w, _ := groupWorld(t)
	golden(t, "settings_set_editor_json", w.step(t, 0, "", "settings", "set", "editor.fontSize", "16", "--json"))
	golden(t, "settings_get_shortcut_json", w.step(t, 0, "", "settings", "get", "shortcut.editor.run", "--json"))
	golden(t, "settings_set_shortcut_human", w.step(t, 0, "", "settings", "set", "shortcut.editor.run", "ctrl+alt+r"))
	w.step(t, 1, "", "settings", "set", "shortcut.editor.format", "ctrl+alt+r", "--json") // taken by editor.run (CONFLICT)
	w.step(t, 2, "", "settings", "set", "editor.fontSize", "400", "--json")
	w.step(t, 2, "", "settings", "set", "shortcut.editor.run", "Banana", "--json")
	w.step(t, 0, "", "settings", "unset", "shortcut.editor.run", "--json")
}
