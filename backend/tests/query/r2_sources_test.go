package query_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// metaFake knows one table, shop.person(id, Name).
type metaFake struct{ driver.MetadataReader }

func (metaFake) Table(_ context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	if ref.Name != "person" {
		return domain.TableDetail{}, context.Canceled
	}
	return domain.TableDetail{Ref: domain.ObjectRef{Schema: "shop", Name: "person"}, Columns: []domain.ColumnInfo{{Name: "id"}, {Name: "Name"}}}, nil
}

func fill(t *testing.T, d domain.Dialect, sql string, cols ...string) []domain.Column {
	t.Helper()
	f := query.Sources(context.Background(), metaFake{}, d, sql)
	in := make([]domain.Column, len(cols))
	for i, c := range cols {
		in[i] = domain.Column{Position: i + 1, Name: c}
	}
	if f == nil {
		return in
	}
	return f(in)
}

func TestSourceColumnsOfASingleTableSelect(t *testing.T) {
	pg := domain.DialectPostgres
	got := fill(t, pg, `SELECT id, "Name" AS who FROM shop.person WHERE id > 1 ORDER BY 1 LIMIT 5`, "id", "who")
	if got[0].Table != "person" || got[0].Schema != "shop" || got[0].SourceName != "id" || got[1].SourceName != "Name" || got[1].Name != "who" {
		t.Fatalf("named and aliased: %+v", got)
	}
	got = fill(t, pg, `SELECT * FROM person`, "id", "Name")
	if got[1].Table != "person" || got[1].SourceName != "Name" {
		t.Fatalf("star: %+v", got)
	}
	// An expression gives no source, and with one next to "*" nothing can be told apart.
	got = fill(t, pg, `SELECT id, upper("Name") AS u FROM person`, "id", "u")
	if got[0].Table != "person" || got[1].Table != "" {
		t.Fatalf("expression: %+v", got)
	}
	got = fill(t, pg, `SELECT *, 1 AS id FROM person`, "id", "Name", "id")
	for _, c := range got {
		if c.Table != "" {
			t.Fatalf("star with expression: %+v", got)
		}
	}
	// Not a single table, or an unknown one: no source at all.
	for _, sql := range []string{
		`SELECT id FROM person a JOIN other b ON a.id = b.id`, `SELECT DISTINCT id FROM person`, `SELECT id FROM person GROUP BY id`,
		`SELECT id FROM person UNION SELECT id FROM person`, `SELECT id FROM (SELECT id FROM person) s`, `SELECT id FROM missing`, `UPDATE person SET id = 1`,
		`SELECT 1`, `WITH x AS (SELECT 1) SELECT * FROM x`,
	} {
		for _, c := range fill(t, pg, sql, "id") {
			if c.Table != "" {
				t.Errorf("%q has a source: %+v", sql, c)
			}
		}
	}
	// MySQL quotes with backticks and ignores the case of column names.
	got = fill(t, domain.DialectMySQL, "SELECT `NAME` FROM `person`", "NAME")
	if got[0].SourceName != "Name" {
		t.Fatalf("mysql: %+v", got)
	}
	// The same name twice in one result cannot be told apart.
	got = fill(t, pg, `SELECT id, id FROM person`, "id", "id")
	if got[0].Table != "" || got[1].Table != "" {
		t.Fatalf("duplicate names: %+v", got)
	}
	if query.Sources(context.Background(), nil, pg, "SELECT id FROM person") != nil {
		t.Fatal("no metadata, no filler")
	}
}
