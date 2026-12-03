package pg_test

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// metaDDL builds the objects the metadata tests read. Everything lives in the schema r2_meta.
const metaDDL = `
CREATE TYPE r2_meta.mood AS ENUM ('sad', 'ok', 'happy');
CREATE TYPE r2_meta.pair AS (a int, b text);
CREATE DOMAIN r2_meta.posint AS int CHECK (VALUE > 0);
CREATE TABLE r2_meta.parent (id serial PRIMARY KEY, code text NOT NULL, CONSTRAINT parent_code_key UNIQUE (code));
COMMENT ON TABLE r2_meta.parent IS 'the parent table';
CREATE TABLE r2_meta.child (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  parent_id int NOT NULL,
  label text,
  qty int CONSTRAINT qty_positive CHECK (qty > 0),
  total int GENERATED ALWAYS AS (qty * 2) STORED,
  m r2_meta.mood DEFAULT 'ok',
  CONSTRAINT child_parent_fk FOREIGN KEY (parent_id) REFERENCES r2_meta.parent (id) ON UPDATE SET NULL ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX child_label_idx ON r2_meta.child (lower(label), qty) INCLUDE (total) WHERE qty > 1;
CREATE INDEX child_label_hash ON r2_meta.child USING hash (label);
COMMENT ON COLUMN r2_meta.child.label IS 'what it is';
CREATE VIEW r2_meta.child_v AS SELECT id, label FROM r2_meta.child;
COMMENT ON VIEW r2_meta.child_v IS 'a view';
CREATE MATERIALIZED VIEW r2_meta.child_mv AS SELECT label, count(*) AS n FROM r2_meta.child GROUP BY label;
CREATE FUNCTION r2_meta.twice(a int) RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT a * 2';
CREATE FUNCTION r2_meta.twice(a text) RETURNS text LANGUAGE sql IMMUTABLE AS 'SELECT a || a';
CREATE PROCEDURE r2_meta.bump() LANGUAGE sql AS 'SELECT 1';
CREATE FUNCTION r2_meta.audit() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END';
CREATE TRIGGER child_audit BEFORE INSERT ON r2_meta.child FOR EACH ROW EXECUTE FUNCTION r2_meta.audit();
CREATE SEQUENCE r2_meta.loose START 10 INCREMENT 5;
CREATE TABLE r2_meta.part (id int NOT NULL, d date NOT NULL) PARTITION BY RANGE (d);
CREATE TABLE r2_meta.part_2026 PARTITION OF r2_meta.part FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
`

func adminURL(cfg driver.OpenConfig, db string) string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(cfg.User, cfg.Secret.Reveal()),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Path: "/" + db, RawQuery: "sslmode=disable"}
	return u.String()
}

func exec(t *testing.T, cfg driver.OpenConfig, db, sql string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, adminURL(cfg, db))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, sql); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func metaFixture(t *testing.T) driver.OpenConfig {
	t.Helper()
	cfg := cfgFromEnv(t)
	exec(t, cfg, cfg.Database, `DROP SCHEMA IF EXISTS r2_meta CASCADE; CREATE SCHEMA r2_meta;`+metaDDL)
	t.Cleanup(func() { exec(t, cfg, cfg.Database, `DROP SCHEMA IF EXISTS r2_meta CASCADE`) })
	return cfg
}

func table(t *testing.T, m driver.MetadataReader, name string) domain.TableDetail {
	t.Helper()
	d, err := m.Table(context.Background(), domain.ObjectRef{Schema: "r2_meta", Name: name, Kind: domain.KindTable})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

func TestTableDetailIsDeep(t *testing.T) {
	cfg := metaFixture(t)
	m := open(t, cfg).Meta()

	parent := table(t, m, "parent")
	if parent.Comment != "the parent table" || parent.Owner == "" || parent.Engine != "heap" || parent.Stats == nil || parent.Stats.DataBytes == nil || parent.Stats.IndexBytes == nil {
		t.Errorf("parent facts: %+v", parent)
	}
	if !parent.Columns[0].AutoIncrement || parent.Columns[0].Identity != "" || !strings.HasPrefix(parent.Columns[0].Default, "nextval(") {
		t.Errorf("serial column: %+v", parent.Columns[0])
	}
	if len(parent.Uniques) != 1 || parent.Uniques[0].Name != "parent_code_key" || !reflect.DeepEqual(parent.Uniques[0].Columns, []string{"code"}) {
		t.Errorf("uniques: %+v", parent.Uniques)
	}
	if len(parent.Indexes) != 2 || !parent.Indexes[0].Primary || parent.Indexes[0].Method != "btree" || !parent.Indexes[1].Unique || parent.Indexes[1].Primary {
		t.Errorf("parent indexes: %+v", parent.Indexes)
	}

	child := table(t, m, "child")
	id, label, total, mood := child.Columns[0], child.Columns[2], child.Columns[4], child.Columns[5]
	if !id.AutoIncrement || id.Identity != "always" || id.Default != "" {
		t.Errorf("identity column: %+v", id)
	}
	if label.Comment != "what it is" || !label.Nullable {
		t.Errorf("label: %+v", label)
	}
	if total.Generated == nil || !total.Generated.Stored || total.Generated.Expression != "(qty * 2)" || total.Default != "" {
		t.Errorf("generated column: %+v", total)
	}
	if mood.Default != "'ok'::r2_meta.mood" {
		t.Errorf("enum default: %q", mood.Default)
	}
	if !reflect.DeepEqual(child.ForeignKeys, []domain.ForeignKey{{
		Name: "child_parent_fk", Columns: []string{"parent_id"}, RefSchema: "r2_meta", RefTable: "parent", RefColumns: []string{"id"},
		OnUpdate: "SET NULL", OnDelete: "CASCADE", Deferrable: true, InitiallyDeferred: true,
	}}) {
		t.Errorf("foreign keys: %+v", child.ForeignKeys)
	}
	if !reflect.DeepEqual(child.Checks, []domain.CheckConstraint{{Name: "qty_positive", Expression: "(qty > 0)"}}) {
		t.Errorf("checks: %+v", child.Checks)
	}
	byName := map[string]domain.IndexInfo{}
	for _, ix := range child.Indexes {
		byName[ix.Name] = ix
	}
	partial := byName["child_label_idx"]
	if !reflect.DeepEqual(partial.Columns, []string{"lower(label)", "qty"}) || !reflect.DeepEqual(partial.Include, []string{"total"}) || partial.Where != "qty > 1" || partial.Unique || partial.Method != "btree" {
		t.Errorf("partial index: %+v", partial)
	}
	if byName["child_label_hash"].Method != "hash" || byName["child_pkey"].Primary != true {
		t.Errorf("indexes: %+v", byName)
	}
	if partial.Visible != nil {
		t.Errorf("PostgreSQL cannot hide an index, so visible must be absent: %+v", partial)
	}

	view, err := m.Table(context.Background(), domain.ObjectRef{Schema: "r2_meta", Name: "child_v"})
	if err != nil || view.Ref.Kind != domain.KindView || view.Comment != "a view" || view.Stats != nil || len(view.Columns) != 2 {
		t.Errorf("view: %+v %v", view, err)
	}
	mv, err := m.Table(context.Background(), domain.ObjectRef{Schema: "r2_meta", Name: "child_mv"})
	if err != nil || mv.Ref.Kind != domain.KindMaterializedView {
		t.Errorf("materialized view: %+v %v", mv, err)
	}
	// JSON never carries null lists
	b, _ := json.Marshal(parent)
	if strings.Contains(string(b), ":null") {
		t.Errorf("null in %s", b)
	}
	if _, err := m.Table(context.Background(), domain.ObjectRef{Schema: "r2_meta", Name: "loose"}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("a sequence is not a table: %v", err)
	}
}

func TestObjectsOfEveryKind(t *testing.T) {
	cfg := metaFixture(t)
	m := open(t, cfg).Meta()
	names := func(kind domain.ObjectKind) string {
		refs, err := m.Objects(context.Background(), "r2_meta", kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		var out []string
		for _, r := range refs {
			s := r.Name
			if r.Table != "" {
				s = r.Table + "." + s
			}
			if r.Args != "" {
				s += "(" + r.Args + ")"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	want := map[domain.ObjectKind]string{
		domain.KindTable:            "child parent part part_2026",
		domain.KindView:             "child_v",
		domain.KindMaterializedView: "child_mv",
		domain.KindSequence:         "child_id_seq loose parent_id_seq",
		domain.KindFunction:         "audit twice(a integer) twice(a text)",
		domain.KindProcedure:        "bump",
		domain.KindTrigger:          "child.child_audit",
		domain.KindType:             "mood pair posint",
	}
	for kind, w := range want {
		if got := names(kind); got != w {
			t.Errorf("%s: got %q, want %q", kind, got, w)
		}
	}
	if got := names(domain.KindIndex); !strings.Contains(got, "child.child_label_idx") || !strings.Contains(got, "parent.parent_pkey") {
		t.Errorf("indexes: %s", got)
	}
}

func TestSearchColumns(t *testing.T) {
	cfg := metaFixture(t)
	m := open(t, cfg).Meta()
	hits, err := m.SearchColumns(context.Background(), "", "LABEL", 50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		if h.Object.Schema == "r2_meta" {
			got = append(got, h.Object.Name+"."+h.Column+":"+string(h.Object.Kind))
		}
	}
	want := "child.label:table child_mv.label:materialized_view child_v.label:view"
	if strings.Join(got, " ") != want {
		t.Errorf("got %v want %s", got, want)
	}
	if hits, _ := m.SearchColumns(context.Background(), "r2_meta", "label", 1); len(hits) != 1 {
		t.Errorf("the limit is not applied: %v", hits)
	}
}

func TestDDLRoundTripInAFreshDatabase(t *testing.T) {
	cfg := metaFixture(t)
	ctx := context.Background()
	src := open(t, cfg).Meta()

	// The DDL of every object, in an order the objects can be created in.
	objects := []domain.ObjectRef{
		{Name: "mood", Kind: domain.KindType}, {Name: "pair", Kind: domain.KindType}, {Name: "posint", Kind: domain.KindType},
		{Name: "parent", Kind: domain.KindTable}, {Name: "child", Kind: domain.KindTable},
		{Name: "part", Kind: domain.KindTable}, // its DDL carries the partition part_2026
		{Name: "child_v", Kind: domain.KindView}, {Name: "child_mv", Kind: domain.KindMaterializedView},
		{Name: "twice", Args: "a integer", Kind: domain.KindFunction}, {Name: "twice", Args: "a text", Kind: domain.KindFunction},
		{Name: "bump", Kind: domain.KindProcedure}, {Name: "loose", Kind: domain.KindSequence},
	}
	// the trigger function the trigger calls comes first; the trigger itself is part of the table's DDL
	audit := domain.ObjectRef{Name: "audit", Kind: domain.KindFunction}
	objects = append([]domain.ObjectRef{audit}, objects...)
	var script []string
	for _, o := range objects {
		o.Schema = "r2_meta"
		text, err := src.DDL(ctx, o)
		if err != nil {
			t.Fatalf("%s %s: %v", o.Kind, o.Name, err)
		}
		script = append(script, text)
	}

	clone := "r2_meta_clone"
	exec(t, cfg, cfg.Database, `DROP DATABASE IF EXISTS `+clone)
	exec(t, cfg, cfg.Database, `CREATE DATABASE `+clone)
	t.Cleanup(func() { exec(t, cfg, cfg.Database, `DROP DATABASE IF EXISTS `+clone) })
	exec(t, cfg, clone, "CREATE SCHEMA r2_meta;\n"+strings.Join(script, "\n\n"))

	cc := cfg
	cc.Database = clone
	dst := open(t, cc).Meta()
	for _, name := range []string{"parent", "child", "part", "part_2026", "child_v", "child_mv"} {
		a, b := table(t, src, name), table(t, dst, name)
		a.Stats, b.Stats = nil, nil
		a.Ref.Catalog, b.Ref.Catalog = "", ""
		if !reflect.DeepEqual(a, b) {
			aj, _ := json.MarshalIndent(a, "", " ")
			bj, _ := json.MarshalIndent(b, "", " ")
			t.Errorf("%s differs after the round trip\noriginal:\n%s\nclone:\n%s", name, aj, bj)
		}
	}
	// objects other than tables: the clone has the same list
	for _, kind := range domain.ObjectKinds {
		a, _ := src.Objects(ctx, "r2_meta", kind)
		b, _ := dst.Objects(ctx, "r2_meta", kind)
		if len(a) != len(b) {
			t.Errorf("%s: %d objects, the clone has %d", kind, len(a), len(b))
		}
	}
	// the owned sequence moved with its column
	text, err := src.DDL(ctx, domain.ObjectRef{Schema: "r2_meta", Name: "parent", Kind: domain.KindTable})
	if err != nil || !strings.Contains(text, "CREATE SEQUENCE") || !strings.Contains(text, "OWNED BY") ||
		!strings.Contains(text, "COMMENT ON TABLE") {
		t.Errorf("parent DDL:\n%s", text)
	}
	child, _ := src.DDL(ctx, domain.ObjectRef{Schema: "r2_meta", Name: "child", Kind: domain.KindTable})
	for _, want := range []string{"CREATE INDEX child_label_idx", "CREATE TRIGGER child_audit", "COMMENT ON COLUMN", "GENERATED ALWAYS AS IDENTITY", "FOREIGN KEY"} {
		if !strings.Contains(child, want) {
			t.Errorf("child DDL lacks %q:\n%s", want, child)
		}
	}
}

func TestDDLErrors(t *testing.T) {
	cfg := metaFixture(t)
	m := open(t, cfg).Meta()
	ctx := context.Background()
	for _, tc := range []struct {
		ref  domain.ObjectRef
		code errs.Code
	}{
		{domain.ObjectRef{Schema: "r2_meta", Name: "ghost", Kind: domain.KindTable}, errs.NotFound},
		{domain.ObjectRef{Schema: "r2_meta", Name: "child_v", Kind: domain.KindTable}, errs.NotFound},
		{domain.ObjectRef{Schema: "r2_meta", Name: "ghost", Kind: domain.KindFunction}, errs.NotFound},
		{domain.ObjectRef{Schema: "r2_meta", Name: "twice", Kind: domain.KindFunction}, errs.InvalidArgument}, // two overloads
		{domain.ObjectRef{Schema: "r2_meta", Name: "ghost", Kind: domain.KindTrigger}, errs.NotFound},
		{domain.ObjectRef{Schema: "r2_meta", Name: "ghost", Kind: domain.KindType}, errs.NotFound},
		{domain.ObjectRef{Schema: "r2_meta", Name: "ghost", Kind: domain.KindSequence}, errs.NotFound},
	} {
		if _, err := m.DDL(ctx, tc.ref); errs.CodeOf(err) != tc.code {
			t.Errorf("%s %s: want %s, got %v", tc.ref.Kind, tc.ref.Name, tc.code, err)
		}
	}
}
