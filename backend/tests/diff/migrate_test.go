package diff_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/diff"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

const seedA = `CREATE TABLE customers (id INTEGER PRIMARY KEY, email VARCHAR(80) NOT NULL, name VARCHAR(80), CONSTRAINT customers_email_key UNIQUE (email))
;;
CREATE TABLE products (id INTEGER PRIMARY KEY, sku VARCHAR(20) NOT NULL, price NUMERIC(10,2) NOT NULL DEFAULT 0)
;;
CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL, total NUMERIC(10,2) NOT NULL DEFAULT 0, note VARCHAR(200), CONSTRAINT orders_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id) ON DELETE CASCADE)
;;
CREATE INDEX orders_customer_ix ON orders (customer_id)
;;
CREATE TABLE order_items (order_id INTEGER NOT NULL, product_id INTEGER NOT NULL, qty INTEGER NOT NULL DEFAULT 1, PRIMARY KEY (order_id, product_id), CONSTRAINT oi_order_fk FOREIGN KEY (order_id) REFERENCES orders (id), CONSTRAINT oi_product_fk FOREIGN KEY (product_id) REFERENCES products (id))
;;
CREATE VIEW v_orders AS SELECT id, total FROM orders
;;
CREATE VIEW v_big AS SELECT id FROM v_orders WHERE total > 100`

const seedB = `CREATE TABLE customers (id INTEGER PRIMARY KEY, email VARCHAR(120) NOT NULL, name VARCHAR(80))
;;
CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL, total NUMERIC(10,2) NOT NULL DEFAULT 0, legacy VARCHAR(20))
;;
CREATE TABLE legacy_stuff (id INTEGER PRIMARY KEY)
;;
CREATE VIEW v_orders AS SELECT id FROM orders`

var wantItems = []string{
	"changed table:customers", "changed table:orders", "added table:order_items", "added table:products", "removed table:legacy_stuff",
	"added view:v_big", "changed view:v_orders",
}

func assertItems(t *testing.T, res diff.Result, want []string) {
	t.Helper()
	if len(res.Items) != len(want) {
		t.Fatalf("items: got %v want %v", keys(res), want)
	}
	for _, w := range want {
		st, key, _ := strings.Cut(w, " ")
		if !has(res, st, key) {
			t.Errorf("missing %q in %v", w, keys(res))
		}
	}
}

// Compare, plan both ways, apply, and compare again: the second compare must be empty (idempotence).
func TestMigrationIsIdempotent(t *testing.T) {
	for _, tgt := range targets {
		for _, dir := range []diff.Direction{diff.ToTarget, diff.ToSource} {
			t.Run(tgt.name+"/"+string(dir), func(t *testing.T) {
				l := newLab(t, tgt)
				l.exec("a", seedA)
				l.exec("b", seedB)
				res := l.compare("a", "b")
				assertItems(t, res, wantItems)
				for _, it := range res.Items {
					if it.Kind == "table" && it.Status == "changed" && len(it.Changes) == 0 {
						t.Errorf("%s has no change detail", it.Key)
					}
				}

				p := l.plan("a", "b", dir)
				if p.Plan.Empty || len(p.Plan.Steps) == 0 || p.Plan.Fingerprint == "" {
					t.Fatalf("empty plan: %+v", p.Plan)
				}
				if !p.Plan.Destructive {
					t.Errorf("a plan that drops a column and a table must be destructive")
				}
				for _, st := range p.Plan.Steps {
					if st.SQL == "" || st.Purpose == "" {
						t.Errorf("step without sql or purpose: %+v", st)
					}
				}
				out, err := l.applyPlan("a", "b", dir, p, true)
				if err != nil {
					t.Fatalf("apply: %v\n%+v", err, out.Steps)
				}
				if out.Failed != 0 || out.Completed == 0 {
					t.Fatalf("apply result: %+v", out)
				}
				if after := l.compare("a", "b"); !after.Identical {
					t.Fatalf("not identical after the plan: %v", keys(after))
				}
				// And nothing left to plan.
				if again := l.plan("a", "b", dir); !again.Plan.Empty {
					t.Fatalf("second plan is not empty: %+v", again.Plan.Steps)
				}
			})
		}
	}
}

// Selecting items: a table that points at an unselected new table is refused with a clear message; selecting both works.
func TestSelectionAndReferences(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			l.exec("a", seedA)
			l.exec("b", seedB)
			_, err := l.svc.Plan(context.Background(), diff.PlanRequest{Request: diff.Request{Source: l.ref("a"), Target: l.ref("b")}, Keys: []string{"table:order_items"}, Caller: cli})
			if errs.CodeOf(err) != errs.InvalidArgument || !strings.Contains(err.Error(), "products") {
				t.Fatalf("want INVALID_ARGUMENT naming products, got %v", err)
			}
			_, err = l.svc.Plan(context.Background(), diff.PlanRequest{Request: diff.Request{Source: l.ref("a"), Target: l.ref("b")}, Keys: []string{"table:nope"}, Caller: cli})
			if errs.CodeOf(err) != errs.NotFound {
				t.Fatalf("unknown key: %v", err)
			}
			p := l.plan("a", "b", diff.ToTarget, "table:products", "table:order_items", "table:legacy_stuff")
			if len(p.Items) != 3 || len(p.Plan.Steps) < 3 {
				t.Fatalf("plan: %+v", p)
			}
			if _, err := l.applyPlan("a", "b", diff.ToTarget, p, true, "table:products", "table:order_items", "table:legacy_stuff"); err != nil {
				t.Fatalf("apply: %v", err)
			}
			res := l.compare("a", "b")
			if has(res, "added", "table:products") || has(res, "removed", "table:legacy_stuff") || !has(res, "changed", "table:customers") {
				t.Fatalf("partial apply left %v", keys(res))
			}
		})
	}
}

// The Guard and the plan fingerprint stand between a plan and the database.
func TestApplyGuardsAndFingerprint(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			l.exec("a", seedA)
			l.exec("b", seedB)
			p := l.plan("a", "b", diff.ToTarget, "table:products")
			// Read-only: the plan itself says blocked, apply refuses.
			ro := l.plan("a", "b-ro", diff.ToTarget, "table:products")
			if ro.Plan.Approval.Verdict.String() != "block" {
				t.Errorf("read-only verdict: %v", ro.Plan.Approval.Verdict)
			}
			if _, err := l.applyPlan("a", "b-ro", diff.ToTarget, ro, true, "table:products"); errs.CodeOf(err) != errs.ReadonlyBlocked {
				t.Errorf("read-only apply: %v", err)
			}
			// Ask mode needs the approval flag.
			ask := l.plan("a", "b-ask", diff.ToTarget, "table:products")
			if _, err := l.applyPlan("a", "b-ask", diff.ToTarget, ask, false, "table:products"); errs.CodeOf(err) != errs.NeedsApproval {
				t.Errorf("ask apply without approval: %v", err)
			}
			// A plan that is not the reviewed one.
			p.Plan.Fingerprint = "0000000000000000"
			if _, err := l.applyPlan("a", "b", diff.ToTarget, p, true, "table:products"); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("stale fingerprint: %v", err)
			}
			p.Plan.Fingerprint = ""
			if _, err := l.applyPlan("a", "b", diff.ToTarget, p, true, "table:products"); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("missing fingerprint: %v", err)
			}
			if has(l.compare("a", "b"), "added", "table:products") == false {
				t.Errorf("a refused apply changed the target")
			}
		})
	}
}

// Two new tables that point at each other, and the same cycle dropped again.
func TestForeignKeyCycles(t *testing.T) {
	const cycle = `CREATE TABLE emp (id INTEGER PRIMARY KEY, dept_id INTEGER)
;;
CREATE TABLE dept (id INTEGER PRIMARY KEY, boss_id INTEGER)
;;
ALTER TABLE emp ADD CONSTRAINT emp_dept_fk FOREIGN KEY (dept_id) REFERENCES dept (id)
;;
ALTER TABLE dept ADD CONSTRAINT dept_boss_fk FOREIGN KEY (boss_id) REFERENCES emp (id)
;;
CREATE TABLE selfref (id INTEGER PRIMARY KEY, parent_id INTEGER, CONSTRAINT selfref_fk FOREIGN KEY (parent_id) REFERENCES selfref (id))`
	const cycleSQLite = `CREATE TABLE emp (id INTEGER PRIMARY KEY, dept_id INTEGER, CONSTRAINT emp_dept_fk FOREIGN KEY (dept_id) REFERENCES dept (id))
;;
CREATE TABLE dept (id INTEGER PRIMARY KEY, boss_id INTEGER, CONSTRAINT dept_boss_fk FOREIGN KEY (boss_id) REFERENCES emp (id))
;;
CREATE TABLE selfref (id INTEGER PRIMARY KEY, parent_id INTEGER, CONSTRAINT selfref_fk FOREIGN KEY (parent_id) REFERENCES selfref (id))`
	for _, tgt := range targets {
		for _, dir := range []diff.Direction{diff.ToTarget, diff.ToSource} {
			t.Run(tgt.name+"/"+string(dir), func(t *testing.T) {
				l := newLab(t, tgt)
				seed := cycle
				if tgt.name == "sqlite" {
					seed = cycleSQLite
				}
				// ToTarget creates the cycle in b; ToSource drops it from a, because the cycle only exists in a.
				l.exec("a", seed)
				p := l.plan("a", "b", dir)
				if _, err := l.applyPlan("a", "b", dir, p, true); err != nil {
					t.Fatalf("apply: %v\n%v", err, steps(p))
				}
				if after := l.compare("a", "b"); !after.Identical {
					t.Fatalf("not identical: %v\n%v", keys(after), steps(p))
				}
			})
		}
	}
}

func steps(p diff.Plan) string {
	var b strings.Builder
	for i, s := range p.Plan.Steps {
		b.WriteString(strings.TrimSpace(s.SQL) + "\n")
		_ = i
	}
	return b.String()
}

// Cross-family comparisons are refused, and the refusal says why.
func TestCrossDialectIsNotSupported(t *testing.T) {
	l := newLab(t, targets[0])
	path := filepath.Join(t.TempDir(), "x.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.conns.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{Name: "lite", TypeID: "sqlite", Database: path, Mode: domain.ModeFull}}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []diff.Request{{Source: l.ref("a"), Target: l.ref("lite")}, {Source: l.ref("lite"), Target: l.ref("a")}} {
		_, err := l.svc.Compare(context.Background(), req)
		if errs.CodeOf(err) != errs.NotSupported || !strings.Contains(err.Error(), "Cannot compare") {
			t.Errorf("want NOT_SUPPORTED, got %v", err)
		}
		if _, err := l.svc.Plan(context.Background(), diff.PlanRequest{Request: req, Caller: cli}); errs.CodeOf(err) != errs.NotSupported {
			t.Errorf("plan: want NOT_SUPPORTED, got %v", err)
		}
	}
}

// A serial column names a sequence the target does not have. The plan writes it as an identity column, and the two
// forms are not a difference afterwards (PostgreSQL only).
func TestSerialColumnsMigrate(t *testing.T) {
	for _, tgt := range targets {
		if tgt.dialect != domain.DialectPostgres {
			continue
		}
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			l.exec("a", "CREATE TABLE posts (id serial PRIMARY KEY, title text NOT NULL)\n;;\nCREATE TABLE tags (id serial PRIMARY KEY, name text, extra serial)")
			l.exec("b", "CREATE TABLE tags (id serial PRIMARY KEY, name text)")
			p := l.plan("a", "b", diff.ToTarget)
			out, err := l.applyPlan("a", "b", diff.ToTarget, p, true)
			if err != nil || out.Failed != 0 {
				t.Fatalf("apply: %v\n%+v", err, out.Steps)
			}
			if after := l.compare("a", "b"); !after.Identical {
				t.Fatalf("not identical after the plan: %v", keys(after))
			}
		})
	}
}
