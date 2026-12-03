package diff_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/domain"
)

type routineSeed struct {
	a, b string
	want []string
}

var routineSeeds = map[domain.Dialect]routineSeed{
	domain.DialectPostgres: {
		a: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION bump() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.n := COALESCE(NEW.n, 0) + 1; RETURN NEW; END $$
;;
CREATE TRIGGER audit_bump BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION bump()
;;
CREATE FUNCTION add_one(x integer) RETURNS integer LANGUAGE sql AS 'SELECT x + 1'
;;
CREATE PROCEDURE do_nothing() LANGUAGE sql AS 'SELECT 1'`,
		b: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION bump() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.n := 7; RETURN NEW; END $$
;;
CREATE TRIGGER audit_bump AFTER INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION bump()
;;
CREATE FUNCTION old_fn() RETURNS integer LANGUAGE sql AS 'SELECT 0'`,
		want: []string{"changed function:bump()", "changed trigger:audit_bump@audit_log", "added function:add_one(x integer)", "added procedure:do_nothing()", "removed function:old_fn()"},
	},
	domain.DialectMySQL: {
		a: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION add_one(x INTEGER) RETURNS INTEGER DETERMINISTIC RETURN x + 1
;;
CREATE PROCEDURE do_nothing() BEGIN SELECT 1; END
;;
CREATE TRIGGER audit_bump BEFORE INSERT ON audit_log FOR EACH ROW SET NEW.n = COALESCE(NEW.n, 0) + 1`,
		b: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION add_one(x INTEGER) RETURNS INTEGER DETERMINISTIC RETURN x + 2
;;
CREATE PROCEDURE old_proc() BEGIN SELECT 2; END
;;
CREATE TRIGGER audit_bump AFTER INSERT ON audit_log FOR EACH ROW SET @x = 1`,
		want: []string{"changed function:add_one()", "changed trigger:audit_bump@audit_log", "added procedure:do_nothing()", "removed procedure:old_proc()"},
	},
	domain.DialectMariaDB: {
		a: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION add_one(x INTEGER) RETURNS INTEGER DETERMINISTIC RETURN x + 1
;;
CREATE PROCEDURE do_nothing() BEGIN SELECT 1; END
;;
CREATE TRIGGER audit_bump BEFORE INSERT ON audit_log FOR EACH ROW SET NEW.n = COALESCE(NEW.n, 0) + 1`,
		b: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE FUNCTION add_one(x INTEGER) RETURNS INTEGER DETERMINISTIC RETURN x + 2
;;
CREATE PROCEDURE old_proc() BEGIN SELECT 2; END
;;
CREATE TRIGGER audit_bump AFTER INSERT ON audit_log FOR EACH ROW SET @x = 1`,
		want: []string{"changed function:add_one()", "changed trigger:audit_bump@audit_log", "added procedure:do_nothing()", "removed procedure:old_proc()"},
	},
	domain.DialectSQLite: {
		a: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE TRIGGER audit_bump AFTER INSERT ON audit_log BEGIN UPDATE audit_log SET n = 1 WHERE id = NEW.id; END
;;
CREATE TRIGGER audit_two AFTER DELETE ON audit_log BEGIN SELECT 1; END`,
		b: `CREATE TABLE audit_log (id INTEGER PRIMARY KEY, n INTEGER)
;;
CREATE TRIGGER audit_bump AFTER INSERT ON audit_log BEGIN UPDATE audit_log SET n = 2 WHERE id = NEW.id; END
;;
CREATE TRIGGER old_trg AFTER UPDATE ON audit_log BEGIN SELECT 2; END`,
		want: []string{"changed trigger:audit_bump@audit_log", "added trigger:audit_two@audit_log", "removed trigger:old_trg@audit_log"},
	},
}

// Routines and triggers differ, move over in both directions, and the schemas end up the same.
func TestRoutinesAndTriggers(t *testing.T) {
	for _, tgt := range targets {
		for _, dir := range []diff.Direction{diff.ToTarget, diff.ToSource} {
			t.Run(tgt.name+"/"+string(dir), func(t *testing.T) {
				l := newLab(t, tgt)
				seed := routineSeeds[tgt.dialect]
				l.exec("a", seed.a)
				l.exec("b", seed.b)
				res := l.compare("a", "b")
				var got []string
				for _, it := range res.Items {
					got = append(got, it.Status+" "+it.Key)
				}
				if len(got) != len(seed.want) {
					t.Fatalf("items %v, want %v", got, seed.want)
				}
				for _, w := range seed.want {
					st, key, _ := strings.Cut(w, " ")
					if !has(res, st, key) {
						t.Errorf("missing %q in %v", w, got)
					}
				}
				p := l.plan("a", "b", dir)
				if out, err := l.applyPlan("a", "b", dir, p, true); err != nil {
					t.Fatalf("apply: %v\n%+v\n%s", err, out.Steps, steps(p))
				}
				if after := l.compare("a", "b"); !after.Identical {
					t.Fatalf("not identical: %v\n%s", keys(after), steps(p))
				}
			})
		}
	}
}

// Names with quotes, semicolons, comment markers, spaces and accents survive the plan.
func TestHostileNames(t *testing.T) {
	names := map[domain.Dialect][2]string{
		domain.DialectPostgres: {`we"ird tbl; --x'`, `col "q" ; drop`},
		domain.DialectMySQL:    {"we`ird tbl; --x'\"", "col `q` ; drop é"},
		domain.DialectMariaDB:  {"we`ird tbl; --x'\"", "col `q` ; drop é"},
		domain.DialectSQLite:   {`we"ird tbl; --x'`, `col "q" ; drop é`},
	}
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			tbl, col := names[tgt.dialect][0], names[tgt.dialect][1]
			q := func(s string) string {
				if tgt.dialect == domain.DialectMySQL || tgt.dialect == domain.DialectMariaDB {
					return "`" + strings.ReplaceAll(s, "`", "``") + "`"
				}
				return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
			}
			l.exec("a", fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, %s VARCHAR(20) NOT NULL DEFAULT 'x;--')\n;;\nCREATE TABLE plain (id INTEGER PRIMARY KEY, %s INTEGER)\n;;\nCREATE INDEX %s ON %s (%s)",
				q(tbl), q(col), q(col), q("ix ; "+tbl[:3]), q(tbl), q(col)))
			l.exec("b", "CREATE TABLE plain (id INTEGER PRIMARY KEY)")
			res := l.compare("a", "b")
			if !has(res, "added", "table:"+tbl) || !has(res, "changed", "table:plain") {
				t.Fatalf("items: %v", keys(res))
			}
			for _, dir := range []diff.Direction{diff.ToTarget} {
				p := l.plan("a", "b", dir)
				if out, err := l.applyPlan("a", "b", dir, p, true); err != nil {
					t.Fatalf("apply: %v\n%+v\n%s", err, out.Steps, steps(p))
				}
			}
			if after := l.compare("a", "b"); !after.Identical {
				t.Fatalf("not identical: %v", keys(after))
			}
			// Drop it again, in the other direction.
			l.exec("a", "DROP TABLE "+q(tbl))
			p := l.plan("a", "b", diff.ToTarget)
			if _, err := l.applyPlan("a", "b", diff.ToTarget, p, true); err != nil {
				t.Fatalf("drop: %v\n%s", err, steps(p))
			}
			if after := l.compare("a", "b"); has(after, "removed", "table:"+tbl) {
				t.Fatalf("table still there: %v", keys(after))
			}
		})
	}
}

// 300 tables on each side, some different: compare and apply stay quick and the result is empty.
func TestLargeSchema(t *testing.T) {
	const n = 300
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			var a, b []string
			for i := 0; i < n; i++ {
				ddlA := fmt.Sprintf("CREATE TABLE t%03d (id INTEGER PRIMARY KEY, name VARCHAR(40) NOT NULL, ref INTEGER)", i)
				a = append(a, ddlA)
				switch {
				case i%100 == 7: // changed column type
					b = append(b, fmt.Sprintf("CREATE TABLE t%03d (id INTEGER PRIMARY KEY, name VARCHAR(60) NOT NULL, ref INTEGER)", i))
				case i%100 >= 50: // missing on the target
				default:
					b = append(b, ddlA)
				}
			}
			l.exec("a", strings.Join(a, "\n;;\n"))
			l.exec("b", strings.Join(b, "\n;;\n"))
			start := time.Now()
			res := l.compare("a", "b")
			took := time.Since(start)
			if res.Source.Tables != n || len(res.Items) != 150+3 || res.Counts.Added != 150 || res.Counts.Changed != 3 {
				t.Fatalf("counts: tables %d, items %d, %+v", res.Source.Tables, len(res.Items), res.Counts)
			}
			t.Logf("compare of %d tables: %s", n, took)
			if took > 60*time.Second {
				t.Errorf("compare took %s", took)
			}
			p := l.plan("a", "b", diff.ToTarget)
			if out, err := l.applyPlan("a", "b", diff.ToTarget, p, true); err != nil {
				t.Fatalf("apply: %v (step %d)", err, out.Failed)
			}
			if after := l.compare("a", "b"); !after.Identical {
				t.Fatalf("not identical: %d items", len(after.Items))
			}
		})
	}
}

// Two schemas (PostgreSQL) or two databases (MySQL family) of one connection, with a foreign key, a view and a routine.
func TestTwoSchemasOfOneConnection(t *testing.T) {
	for _, tgt := range targets[:3] {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			ctx := context.Background()
			var src, dst diff.Ref
			if tgt.dialect == domain.DialectPostgres {
				l.exec("a", `CREATE SCHEMA s1
;;
CREATE SCHEMA s2
;;
CREATE TABLE s1.parent (id INTEGER PRIMARY KEY)
;;
CREATE TABLE s1.child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES s1.parent (id))
;;
CREATE VIEW s1.v_child AS SELECT id FROM s1.child
;;
CREATE FUNCTION s1.one() RETURNS integer LANGUAGE sql AS 'SELECT 1'`)
				src, dst = diff.Ref{Connection: "a", Schema: "s1"}, diff.Ref{Connection: "a", Schema: "s2"}
			} else {
				a, b := dbNames(tgt)
				l.exec("a", `CREATE TABLE parent (id INTEGER PRIMARY KEY)
;;
CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL, CONSTRAINT child_fk FOREIGN KEY (parent_id) REFERENCES parent (id))
;;
CREATE VIEW v_child AS SELECT id FROM child
;;
CREATE FUNCTION one() RETURNS INTEGER DETERMINISTIC RETURN 1`)
				src, dst = diff.Ref{Connection: "admin", Database: a}, diff.Ref{Connection: "admin", Database: b}
			}
			res, err := l.svc.Compare(ctx, diff.Request{Source: src, Target: dst})
			if err != nil {
				t.Fatal(err)
			}
			if !has(res, "added", "table:child") || !has(res, "added", "view:v_child") || len(res.Items) != 4 {
				t.Fatalf("items: %v", keys(res))
			}
			req := diff.PlanRequest{Request: diff.Request{Source: src, Target: dst}, Direction: diff.ToTarget, Caller: cli}
			p, err := l.svc.Plan(ctx, req)
			if err != nil {
				t.Fatalf("plan: %v", err)
			}
			for _, s := range p.Plan.Steps {
				if tgt.dialect == domain.DialectPostgres && strings.Contains(s.SQL, "s1") {
					t.Errorf("a step still names the source schema: %s", s.SQL)
				}
			}
			if _, err := l.svc.Apply(ctx, diff.ApplyRequest{PlanRequest: req, Approved: true, Fingerprint: p.Plan.Fingerprint}); err != nil {
				t.Fatalf("apply: %v\n%s", err, steps(p))
			}
			if after, err := l.svc.Compare(ctx, diff.Request{Source: src, Target: dst}); err != nil || !after.Identical {
				t.Fatalf("not identical: %v %v", err, keys(after))
			}
		})
	}
}

// Sequences are compared and reported, but no plan is written for them.
func TestSequencesAreComparedNotPlanned(t *testing.T) {
	l := newLab(t, targets[0])
	l.exec("a", "CREATE SEQUENCE invoice_no START 100\n;;\nCREATE TABLE t (id INTEGER PRIMARY KEY)")
	l.exec("b", "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	res := l.compare("a", "b")
	if !has(res, "added", "sequence:invoice_no") {
		t.Fatalf("items: %v", keys(res))
	}
	for _, it := range res.Items {
		if it.Kind == "sequence" && (it.Plannable || it.Note == "") {
			t.Errorf("sequence item: %+v", it)
		}
	}
	p := l.plan("a", "b", diff.ToTarget)
	if !p.Plan.Empty || len(p.Skipped) != 1 || p.Skipped[0].Key != "sequence:invoice_no" {
		t.Fatalf("plan: empty=%v skipped=%+v", p.Plan.Empty, p.Skipped)
	}
}

// Two equal schemas, and the same schema against itself, have no differences.
func TestIdenticalSchemas(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			l.exec("a", seedA)
			l.exec("b", seedA)
			if res := l.compare("a", "b"); !res.Identical || res.Counts.Same == 0 {
				t.Fatalf("equal schemas differ: %v", keys(res))
			}
			if res := l.compare("a", "a"); !res.Identical {
				t.Fatalf("self compare differs: %v", keys(res))
			}
			if p := l.plan("a", "b", diff.ToTarget); !p.Plan.Empty {
				t.Fatalf("plan is not empty: %s", steps(p))
			}
		})
	}
}
