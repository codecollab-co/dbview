package ddl_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/errs"
)

func names(list []ddl.ObjectInfo) []string {
	out := make([]string, len(list))
	for i, o := range list {
		out[i] = o.Name
	}
	return out
}

func TestViews(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			ctx := context.Background()
			parent := parentTable()
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
			l.exec("INSERT INTO parents (id, label) VALUES (1, 'one'), (2, 'two')")

			l.must(ddl.Spec{Action: ddl.CreateView, Name: "v1", Definition: "SELECT id, label FROM parents;"})
			if _, err := l.plan(ddl.Spec{Action: ddl.CreateView, Name: "v1", Definition: "SELECT 1"}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("create over an existing view: %v", err)
			}
			list, err := l.svc.List(ctx, "lab", "", l.schema, "view")
			if err != nil || !slices.Contains(names(list), "v1") {
				t.Fatalf("list: %v %v", err, list)
			}
			def, err := l.svc.Definition(ctx, "lab", "", l.schema, "view", "v1", "", "")
			if err != nil || !strings.Contains(strings.ToLower(def.Select), "parents") || !strings.Contains(strings.ToUpper(def.SQL), "VIEW") {
				t.Fatalf("definition: %v %+v", err, def)
			}
			// edit the definition: take the text, change it, replace
			edited := "SELECT id, label, id + 1 AS next_id FROM parents WHERE id > 1"
			rp, err := l.plan(ddl.Spec{Action: ddl.ReplaceView, Name: "v1", Definition: edited})
			if err != nil || len(rp.Steps) == 0 {
				t.Fatal(err)
			}
			t.Log("\n" + sqlOf(rp))
			l.must(ddl.Spec{Action: ddl.ReplaceView, Name: "v1", Definition: edited})
			if got := l.scalar("SELECT count(*) FROM v1"); got != "1" {
				t.Errorf("replaced view returns %s rows", got)
			}
			// a view definition is a read-only query
			for _, bad := range []string{"", "DELETE FROM parents", "SELECT 1; DROP TABLE parents", "CREATE TABLE x (a int)"} {
				if _, err := l.plan(ddl.Spec{Action: ddl.CreateView, Name: "v2", Definition: bad}); errs.CodeOf(err) != errs.InvalidArgument {
					t.Errorf("definition %q: %v", bad, err)
				}
			}
			dp, err := l.plan(ddl.Spec{Action: ddl.DropView, Name: "v1"})
			if err != nil || !strings.Contains(sqlOf(dp), "IF EXISTS") {
				t.Fatalf("drop plan: %v %s", err, sqlOf(dp))
			}
			l.must(ddl.Spec{Action: ddl.DropView, Name: "v1"})
			if _, err := l.plan(ddl.Spec{Action: ddl.DropView, Name: "v1"}); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("drop of a missing view: %v", err)
			}
		})
	}
}

type routineCase struct {
	tgt                          string
	kind                         ddl.RoutineKind
	name                         string
	create, replace              string
	onTable                      string
	arguments                    string
	check, wantBefore, wantAfter string
}

func routineCases() []routineCase {
	return []routineCase{
		{tgt: "postgres", kind: ddl.Function, name: "add_one", arguments: "i integer",
			create:  "CREATE OR REPLACE FUNCTION add_one(i integer) RETURNS integer LANGUAGE sql AS $$ SELECT i + 1 $$",
			replace: "CREATE OR REPLACE FUNCTION add_one(i integer) RETURNS integer LANGUAGE sql AS $$ SELECT i + 100 $$",
			check:   "SELECT add_one(1)", wantBefore: "2", wantAfter: "101"},
		{tgt: "postgres", kind: ddl.Procedure, name: "bump", arguments: "",
			create:  "CREATE OR REPLACE PROCEDURE bump() LANGUAGE sql AS $$ UPDATE parents SET label = 'p1' WHERE id = 1 $$",
			replace: "CREATE OR REPLACE PROCEDURE bump() LANGUAGE sql AS $$ UPDATE parents SET label = 'p2' WHERE id = 1 $$",
			check:   "CALL bump()", wantBefore: "p1", wantAfter: "p2"},
		{tgt: "postgres", kind: ddl.Trigger, name: "trg_up", onTable: "parents",
			create:     "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW EXECUTE FUNCTION trg_fn()",
			replace:    "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW EXECUTE FUNCTION trg_fn2()",
			wantBefore: "UP", wantAfter: "up"},
		{tgt: "mysql", kind: ddl.Function, name: "add_one",
			create:  "CREATE FUNCTION add_one(i INT) RETURNS INT DETERMINISTIC RETURN i + 1",
			replace: "CREATE FUNCTION add_one(i INT) RETURNS INT DETERMINISTIC RETURN i + 100",
			check:   "SELECT add_one(1)", wantBefore: "2", wantAfter: "101"},
		{tgt: "mysql", kind: ddl.Procedure, name: "bump",
			create:  "CREATE PROCEDURE bump() BEGIN UPDATE parents SET label = 'p1' WHERE id = 1; SELECT 1; END",
			replace: "CREATE PROCEDURE bump() BEGIN UPDATE parents SET label = 'p2' WHERE id = 1; SELECT 1; END",
			check:   "CALL bump()", wantBefore: "p1", wantAfter: "p2"},
		{tgt: "mysql", kind: ddl.Trigger, name: "trg_up", onTable: "parents",
			create:     "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW SET NEW.label = UPPER(NEW.label)",
			replace:    "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW SET NEW.label = LOWER(NEW.label)",
			wantBefore: "UP", wantAfter: "up"},
		{tgt: "mariadb", kind: ddl.Function, name: "add_one",
			create:  "CREATE FUNCTION add_one(i INT) RETURNS INT DETERMINISTIC RETURN i + 1",
			replace: "CREATE OR REPLACE FUNCTION add_one(i INT) RETURNS INT DETERMINISTIC RETURN i + 100",
			check:   "SELECT add_one(1)", wantBefore: "2", wantAfter: "101"},
		{tgt: "mariadb", kind: ddl.Procedure, name: "bump",
			create:  "CREATE PROCEDURE bump() BEGIN UPDATE parents SET label = 'p1' WHERE id = 1; SELECT 1; END",
			replace: "CREATE PROCEDURE bump() BEGIN UPDATE parents SET label = 'p2' WHERE id = 1; SELECT 1; END",
			check:   "CALL bump()", wantBefore: "p1", wantAfter: "p2"},
		{tgt: "mariadb", kind: ddl.Trigger, name: "trg_up", onTable: "parents",
			create:     "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW SET NEW.label = UPPER(NEW.label)",
			replace:    "CREATE TRIGGER trg_up BEFORE INSERT ON parents FOR EACH ROW SET NEW.label = LOWER(NEW.label)",
			wantBefore: "UP", wantAfter: "up"},
		{tgt: "sqlite", kind: ddl.Trigger, name: "trg_up", onTable: "parents",
			create:     "CREATE TRIGGER trg_up AFTER INSERT ON parents BEGIN UPDATE parents SET label = upper(label) WHERE id = NEW.id; END",
			replace:    "CREATE TRIGGER trg_up AFTER INSERT ON parents BEGIN UPDATE parents SET label = lower(label) WHERE id = NEW.id; END",
			wantBefore: "UP", wantAfter: "up"},
	}
}

func TestRoutinesAndTriggers(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			ctx := context.Background()
			parent := parentTable()
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
			l.exec("INSERT INTO parents (id, label) VALUES (1, 'one')")
			if tgt.name == "postgres" {
				l.exec("CREATE FUNCTION trg_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.label := upper(NEW.label); RETURN NEW; END $$")
				l.exec("CREATE FUNCTION trg_fn2() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.label := lower(NEW.label); RETURN NEW; END $$")
			}
			next := 10
			for _, rc := range routineCases() {
				if rc.tgt != tgt.name {
					continue
				}
				t.Run(string(rc.kind), func(t *testing.T) {
					spec := ddl.Spec{Action: ddl.CreateRoutine, Routine: rc.kind, Name: rc.name, Definition: rc.create, OnTable: rc.onTable}
					p, err := l.plan(spec)
					if err != nil {
						t.Fatal(err)
					}
					if p.Steps[0].Kind.String() != "ddl" || !p.Steps[0].Passthrough {
						t.Errorf("a routine is a ddl pass-through: %+v", p.Steps[0])
					}
					l.must(spec)
					list, err := l.svc.List(ctx, "lab", "", l.schema, string(rc.kind))
					if err != nil || !slices.Contains(names(list), rc.name) {
						t.Fatalf("list: %v %v", err, list)
					}
					def, err := l.svc.Definition(ctx, "lab", "", l.schema, string(rc.kind), rc.name, "", rc.onTable)
					if err != nil || !strings.Contains(strings.ToLower(def.SQL), strings.ToLower(rc.name)) {
						t.Fatalf("definition: %v %+v", err, def)
					}
					probe := func() string {
						if rc.kind == ddl.Trigger {
							next++
							l.exec("INSERT INTO parents (id, label) VALUES (" + itoa(next) + ", 'Up')")
							return l.scalar("SELECT label FROM parents WHERE id = " + itoa(next))
						}
						if rc.kind == ddl.Procedure {
							l.exec(rc.check)
							return l.scalar("SELECT label FROM parents WHERE id = 1")
						}
						return l.scalar(rc.check)
					}
					if got := probe(); got != rc.wantBefore && (rc.kind != ddl.Trigger || !strings.EqualFold(got, "up")) {
						t.Errorf("before replace: %q, want %q", got, rc.wantBefore)
					}
					rspec := ddl.Spec{Action: ddl.ReplaceRoutine, Routine: rc.kind, Name: rc.name, Definition: rc.replace, OnTable: rc.onTable}
					rp, err := l.plan(rspec)
					if err != nil {
						t.Fatal(err)
					}
					t.Log("\n" + sqlOf(rp))
					l.must(rspec)
					if got := probe(); !strings.EqualFold(got, rc.wantAfter) {
						t.Errorf("after replace: %q, want %q", got, rc.wantAfter)
					}
					l.must(ddl.Spec{Action: ddl.DropRoutine, Routine: rc.kind, Name: rc.name, OnTable: rc.onTable, Arguments: rc.arguments})
					list, _ = l.svc.List(ctx, "lab", "", l.schema, string(rc.kind))
					if slices.Contains(names(list), rc.name) {
						t.Errorf("still listed after the drop")
					}
				})
			}
			// a definition must be a CREATE of the stated kind
			if _, err := l.plan(ddl.Spec{Action: ddl.CreateRoutine, Routine: ddl.Trigger, Name: "x", Definition: "DROP TABLE parents"}); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("a DROP as a routine definition: %v", err)
			}
			if _, err := l.plan(ddl.Spec{Action: ddl.CreateRoutine, Routine: ddl.Function, Name: "x", Definition: "CREATE TRIGGER x AFTER INSERT ON parents BEGIN SELECT 1; END"}); errs.CodeOf(err) != errs.InvalidArgument && errs.CodeOf(err) != errs.NotSupported {
				t.Errorf("a trigger as a function: %v", err)
			}
		})
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
