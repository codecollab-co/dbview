package store_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
)

func ids(list []domain.Connection) []string {
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = string(c.ID)
	}
	return out
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGroupsOrderMoveAndDelete(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	for _, c := range []domain.Connection{sample("c1", "A"), sample("c2", "B"), sample("c3", "C")} {
		if err := db.Connections().Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	g := db.Groups()
	for i, name := range []string{"Prod", "Dev"} {
		if err := g.Save(ctx, domain.Group{ID: domain.GroupID("g" + string(rune('1'+i))), Name: name, Color: "red", Position: i}); err != nil {
			t.Fatal(err)
		}
	}
	// Groups are listed in the order they were put in, then moved.
	list, _ := g.List(ctx)
	if len(list) != 2 || list[0].Name != "Prod" || list[1].Name != "Dev" {
		t.Fatalf("groups: %+v", list)
	}
	if err := g.MoveGroups(ctx, []domain.GroupID{"g2"}, "g1"); err != nil {
		t.Fatal(err)
	}
	if list, _ = g.List(ctx); list[0].Name != "Dev" {
		t.Fatalf("after move: %+v", list)
	}
	// Collapsed and colour round-trip through Save.
	list[0].Collapsed, list[0].Color = true, "#112233"
	if err := g.Save(ctx, list[0]); err != nil {
		t.Fatal(err)
	}
	if got, _ := g.List(ctx); !got[0].Collapsed || got[0].Color != "#112233" {
		t.Fatalf("group fields: %+v", got[0])
	}

	// Connections: into a group, in the order given, before another.
	if err := g.MoveConnections(ctx, []domain.ConnectionID{"c3", "c1"}, "g1", ""); err != nil {
		t.Fatal(err)
	}
	if err := g.MoveConnections(ctx, []domain.ConnectionID{"c2"}, "g1", "c1"); err != nil {
		t.Fatal(err)
	}
	all, _ := db.Connections().List(ctx)
	var inG1 []domain.Connection
	for _, c := range all {
		if c.GroupID == "g1" {
			inG1 = append(inG1, c)
		}
	}
	if !same(ids(inG1), []string{"c3", "c2", "c1"}) {
		t.Fatalf("order in group: %v", ids(inG1))
	}
	// A connection is found by name whether or not it is grouped.
	if c, err := db.Connections().FindByName(ctx, "B"); err != nil || c.ID != "c2" {
		t.Fatalf("FindByName: %+v %v", c, err)
	}
	if err := g.MoveConnections(ctx, []domain.ConnectionID{"nope"}, "g1", ""); err == nil {
		t.Fatal("an unknown connection must fail")
	}
	if err := g.MoveConnections(ctx, []domain.ConnectionID{"c1"}, "nope", ""); err == nil {
		t.Fatal("an unknown group must fail")
	}
	// Deleting a group keeps its connections, ungrouped.
	if err := g.Delete(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	all, _ = db.Connections().List(ctx)
	if len(all) != 3 {
		t.Fatalf("connections lost: %v", ids(all))
	}
	for _, c := range all {
		if c.GroupID != "" {
			t.Fatalf("still grouped: %+v", c)
		}
	}
}

func TestHistoryFilters(t *testing.T) {
	ctx := context.Background()
	db, _ := open(t)
	if err := db.Connections().Save(ctx, sample("c1", "Main")); err != nil {
		t.Fatal(err)
	}
	h := db.History()
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	rows := int64(3)
	add := func(i int, e query.HistoryEntry) {
		e.ID, e.At, e.ConnectionID, e.ConnectionName = "h"+strconv.Itoa(i), base.Add(time.Duration(i)*time.Minute), "c1", "Main"
		if e.Kind == "" {
			e.Kind = "query"
		}
		if e.Caller == "" {
			e.Caller = "ui"
		}
		if err := h.Add(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	add(1, query.HistoryEntry{SQL: "SELECT 1", Status: "ok", DurationMs: 19, Rows: &rows})
	add(2, query.HistoryEntry{SQL: "SELECT 100% FROM t_x", Status: "failed", ErrorCode: "DATABASE_ERROR", ErrorMessage: "relation does not exist"})
	add(3, query.HistoryEntry{SQL: "DROP TABLE t", Status: "blocked", Caller: "mcp"})
	add(4, query.HistoryEntry{SQL: "VACUUM", Status: "ok", Kind: "admin", Caller: "cli"})

	count := func(f query.HistoryFilter) []string {
		t.Helper()
		got, err := h.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(got))
		for i, e := range got {
			out[i] = e.ID
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if !same(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	eq("all newest first", count(query.HistoryFilter{Limit: 10}), "h4", "h3", "h2", "h1")
	eq("status", count(query.HistoryFilter{Status: "ok", Limit: 10}), "h4", "h1")
	eq("kind", count(query.HistoryFilter{Kind: "admin"}), "h4")
	eq("caller", count(query.HistoryFilter{Caller: "mcp"}), "h3")
	eq("search sql, any case", count(query.HistoryFilter{Search: "vacuum"}), "h4")
	eq("search error message", count(query.HistoryFilter{Search: "does not exist"}), "h2")
	eq("search is literal, % and _ are not wildcards", count(query.HistoryFilter{Search: "100%"}), "h2")
	eq("search _ literal", count(query.HistoryFilter{Search: "t_x"}), "h2")
	eq("search wildcard char alone", count(query.HistoryFilter{Search: "%"}), "h2")
	eq("search connection name", count(query.HistoryFilter{Search: "main", Limit: 10}), "h4", "h3", "h2", "h1")
	eq("since", count(query.HistoryFilter{Since: base.Add(2 * time.Minute)}), "h4", "h3", "h2")
	eq("until is exclusive", count(query.HistoryFilter{Until: base.Add(2 * time.Minute)}), "h1")
	eq("combined", count(query.HistoryFilter{Status: "ok", Search: "select"}), "h1")
	// Keyset paging by the last entry of the previous page.
	first := count(query.HistoryFilter{Limit: 2})
	eq("page 1", first, "h4", "h3")
	eq("page 2", count(query.HistoryFilter{Limit: 2, BeforeAt: base.Add(3 * time.Minute), BeforeID: "h3"}), "h2", "h1")
}
