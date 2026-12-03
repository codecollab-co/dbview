package fixbackend_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
)

// pick returns the text for the rig's dialect.
func (r *rig) pick(pg, mysql, sqlite string) string {
	switch r.dialect {
	case domain.DialectPostgres:
		return pg
	case domain.DialectSQLite:
		return sqlite
	}
	return mysql
}

func (r *rig) spec(table string, rows int64, seed int64) testdata.Spec {
	return testdata.Spec{Connection: r.conn.ID, Table: table, Rows: rows, Seed: seed, Approved: true, Caller: guard.CallerUI}
}

// generate runs a generation to its end and fails the test unless it succeeded.
func (r *rig) generate(spec testdata.Spec) task.Task {
	r.t.Helper()
	tk, err := r.a.TestData.Start(r.ctx, spec)
	if err != nil {
		r.t.Fatalf("start %s: %v", spec.Table, err)
	}
	ctx, cancel := context.WithTimeout(r.ctx, 4*time.Minute)
	defer cancel()
	done, err := r.a.Tasks.Wait(ctx, tk.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	if done.State != task.Succeeded {
		log, _ := r.a.Tasks.Log(r.ctx, done.ID, 0, 50)
		var lines []string
		for _, l := range log {
			lines = append(lines, l.Level+": "+l.Line)
		}
		r.t.Fatalf("task %s is %s: %+v\n%s", spec.Table, done.State, done.Error, strings.Join(lines, "\n"))
	}
	return done
}

func (r *rig) one(sql string) string {
	r.t.Helper()
	rows := r.sql(sql)
	if len(rows) != 1 || len(rows[0]) != 1 {
		r.t.Fatalf("%s -> %v", sql, rows)
	}
	return rows[0][0]
}

func (r *rig) n(sql string) int {
	r.t.Helper()
	n, err := strconv.Atoi(strings.SplitN(r.one(sql), ".", 2)[0])
	if err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (r *rig) digest(sql string) string {
	h := sha256.New()
	for _, row := range r.sql(sql) {
		h.Write([]byte(strings.Join(row, "\x1f") + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// schema creates the five tables of the main scenario.
func (r *rig) schema() {
	r.drop("w4_lines", "w4_member", "w4_pairs", "w4_orders", "w4_people2", "w4_people", "w4_groups")
	serial := r.pick("serial PRIMARY KEY", "int AUTO_INCREMENT PRIMARY KEY", "INTEGER PRIMARY KEY")
	boolean := r.pick("boolean", "tinyint(1)", "boolean")
	uid := r.pick("uuid", "char(36)", "text")
	people := func(name string) string {
		return "CREATE TABLE " + name + " (id " + serial + ", email varchar(80) NOT NULL UNIQUE, first_name varchar(30), age integer CHECK (age BETWEEN 18 AND 90), " +
			"status varchar(10) NOT NULL CHECK (status IN ('new','paid','void')), balance decimal(10,2), is_active " + boolean + ", created_at " +
			r.pick("timestamp", "datetime", "datetime") + ", uid " + uid + ", note text, score smallint)"
	}
	r.sql(people("w4_people"))
	r.sql(people("w4_people2"))
	r.sql("CREATE TABLE w4_groups (gid integer PRIMARY KEY, gname varchar(20))")
	r.sql("CREATE TABLE w4_orders (id " + serial + ", person_id integer NOT NULL, ref varchar(12) NOT NULL UNIQUE, qty integer NOT NULL, " +
		"price decimal(8,2) NOT NULL, placed date, parent_id integer, FOREIGN KEY (person_id) REFERENCES w4_people(id), FOREIGN KEY (parent_id) REFERENCES w4_orders(id))")
	r.sql("CREATE TABLE w4_member (person_id integer NOT NULL, gid integer NOT NULL, joined date, PRIMARY KEY (person_id, gid), FOREIGN KEY (person_id) REFERENCES w4_people(id), FOREIGN KEY (gid) REFERENCES w4_groups(gid))")
	r.sql("CREATE TABLE w4_pairs (a integer NOT NULL, b integer NOT NULL, PRIMARY KEY (a, b), FOREIGN KEY (a) REFERENCES w4_groups(gid), FOREIGN KEY (b) REFERENCES w4_groups(gid))")
	r.sql("CREATE TABLE w4_lines (order_id integer NOT NULL, line_no integer NOT NULL, sku varchar(20), PRIMARY KEY (order_id, line_no), FOREIGN KEY (order_id) REFERENCES w4_orders(id))")
}

func TestGenerateRelatedTables(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.schema()
		const people, orders = 1500, 3000

		// Preview shows the plan and the first rows; it writes nothing and gives the same answer twice.
		pv, err := r.a.TestData.Preview(r.ctx, r.spec("w4_people", people, 7))
		if err != nil {
			t.Fatal(err)
		}
		pv2, _ := r.a.TestData.Preview(r.ctx, r.spec("w4_people", people, 7))
		other, _ := r.a.TestData.Preview(r.ctx, r.spec("w4_people", people, 8))
		if len(pv.Sample) != testdata.PreviewRows || len(pv.Columns) != 10 || len(pv.Skipped) != 1 || pv.Skipped[0].Column != "id" {
			t.Fatalf("preview: %d rows, %d columns, skipped %+v", len(pv.Sample), len(pv.Columns), pv.Skipped)
		}
		if strings.Join(rowText(pv.Sample), "|") != strings.Join(rowText(pv2.Sample), "|") || strings.Join(rowText(pv.Sample), "|") == strings.Join(rowText(other.Sample), "|") {
			t.Fatal("the same seed must give the same rows, and another seed other rows")
		}
		gens := map[string]string{}
		for _, c := range pv.Columns {
			gens[c.Name] = c.Generator
		}
		if gens["email"] != "email" || gens["first_name"] != "firstName" || gens["status"] != "enum" || gens["age"] != "int" || gens["balance"] != "decimal" || gens["created_at"] != "timestamp" || gens["is_active"] != "bool" {
			t.Fatalf("generators: %v", gens)
		}
		if r.n("SELECT COUNT(*) FROM w4_people") != 0 {
			t.Fatal("preview wrote rows")
		}

		done := r.generate(r.spec("w4_people", people, 7))
		if res := resultOf(t, done); res.Written != people || res.Rows != people || res.Seed != 7 || (r.dialect == domain.DialectPostgres) != (res.Mode == "copy") {
			t.Fatalf("result: %+v", res)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people"); got != people {
			t.Fatalf("people: %d", got)
		}
		if got := r.n("SELECT COUNT(DISTINCT email) FROM w4_people"); got != people {
			t.Fatalf("unique emails: %d", got)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people WHERE status NOT IN ('new','paid','void')"); got != 0 {
			t.Fatalf("status outside the check: %d", got)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people WHERE age < 18 OR age > 90"); got != 0 {
			t.Fatalf("age outside the check: %d", got)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people WHERE substr(CAST(created_at AS " + r.pick("varchar", "char", "varchar") + "), 1, 4) NOT BETWEEN '2020' AND '2025'"); got != 0 {
			t.Fatalf("dates outside the default range: %d", got)
		}
		if nulls := r.n("SELECT COUNT(*) FROM w4_people WHERE note IS NULL"); nulls < people*5/100 || nulls > people*16/100 {
			t.Fatalf("nullable column has %d NULL of %d", nulls, people)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people WHERE age IS NULL"); got == 0 {
			t.Fatal("a nullable column with a check still gets NULLs")
		}
		if got := r.n("SELECT COUNT(*) FROM w4_people WHERE status IS NULL OR email IS NULL"); got != 0 {
			t.Fatalf("NOT NULL columns: %d", got)
		}
		// The preview is the start of the run: every sampled e-mail was written.
		for _, row := range pv.Sample {
			if got := r.n("SELECT COUNT(*) FROM w4_people WHERE email = " + r.lit(*row[0])); got != 1 {
				t.Fatalf("sampled e-mail %q found %d times", *row[0], got)
			}
		}
		// The same seed into a second table gives the same data.
		r.generate(r.spec("w4_people2", people, 7))
		const cols = "SELECT email, first_name, age, status, balance, is_active, created_at, uid, note, score FROM %s ORDER BY email"
		if a, b := r.digest(strings.Replace(cols, "%s", "w4_people", 1)), r.digest(strings.Replace(cols, "%s", "w4_people2", 1)); a != b {
			t.Fatal("same seed, different data")
		}

		r.generate(r.spec("w4_groups", 40, 1))
		if got := r.sql("SELECT MIN(gid), MAX(gid) FROM w4_groups"); got[0][0] != "1" || got[0][1] != "40" {
			t.Fatalf("groups continue as a sequence: %v", got)
		}
		// A table with rows already: the key continues after the largest value.
		r.generate(r.spec("w4_groups", 10, 2))
		if got := r.sql("SELECT MIN(gid), MAX(gid), COUNT(*) FROM w4_groups"); got[0][1] != "50" || got[0][2] != "50" {
			t.Fatalf("groups after a second run: %v", got)
		}

		r.generate(r.spec("w4_orders", orders, 3))
		if got := r.n("SELECT COUNT(*) FROM w4_orders o LEFT JOIN w4_people p ON p.id = o.person_id WHERE p.id IS NULL"); got != 0 {
			t.Fatalf("orders without a person: %d", got)
		}
		if got := r.n("SELECT COUNT(DISTINCT ref) FROM w4_orders"); got != orders {
			t.Fatalf("unique refs: %d", got)
		}
		if got := r.n("SELECT COUNT(DISTINCT person_id) FROM w4_orders"); got < 200 {
			t.Fatalf("orders point at only %d people", got)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_orders WHERE parent_id IS NOT NULL"); got != 0 {
			t.Fatalf("a self reference on an empty table has no parent to take: %d", got)
		}

		// Composite keys: made of two foreign keys (walk the combinations), or of a foreign key and a number.
		r.generate(r.spec("w4_member", 5000, 4))
		if got := r.n("SELECT COUNT(*) FROM (SELECT DISTINCT person_id, gid FROM w4_member) m"); got != 5000 {
			t.Fatalf("distinct member pairs: %d", got)
		}
		_, err = r.a.TestData.Preview(r.ctx, r.spec("w4_pairs", 50*50+1, 4))
		if codeOf(err) != errs.InvalidArgument || !strings.Contains(err.Error(), "combinations") {
			t.Fatalf("more rows than combinations: %v", err)
		}
		r.generate(r.spec("w4_pairs", 50*50, 4))
		if got := r.n("SELECT COUNT(*) FROM (SELECT DISTINCT a, b FROM w4_pairs) m"); got != 2500 {
			t.Fatalf("every combination exactly once: %d", got)
		}
		r.generate(r.spec("w4_lines", 4000, 5))
		if got := r.n("SELECT COUNT(*) FROM (SELECT DISTINCT order_id, line_no FROM w4_lines) m"); got != 4000 {
			t.Fatalf("distinct lines: %d", got)
		}

		// A self reference now has parents.
		r.generate(r.spec("w4_orders", 500, 6))
		if got := r.n("SELECT COUNT(*) FROM w4_orders WHERE parent_id IS NOT NULL"); got == 0 {
			t.Fatal("the second run should point some orders at the first")
		}
	})
}

func rowText(sample [][]*string) []string {
	var out []string
	for _, row := range sample {
		for _, c := range row {
			if c == nil {
				out = append(out, "<NULL>")
			} else {
				out = append(out, *c)
			}
		}
	}
	return out
}

func resultOf(t *testing.T, tk task.Task) testdata.Result {
	t.Helper()
	var res testdata.Result
	if err := jsonUnmarshal(tk.Result, &res); err != nil {
		t.Fatalf("result: %v (%s)", err, tk.Result)
	}
	return res
}

func TestGenerateModesAndRefusals(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.drop("w4_view_src", "w4_plain")
		r.sql("CREATE TABLE w4_plain (id integer PRIMARY KEY, name varchar(20), flag " + r.pick("boolean", "tinyint(1)", "boolean") + ", n smallint)")
		r.sql("CREATE TABLE w4_view_src (id integer PRIMARY KEY)")
		r.sql("DROP VIEW IF EXISTS w4_a_view")
		r.sql("CREATE VIEW w4_a_view AS SELECT id FROM w4_view_src")
		t.Cleanup(func() { r.sql("DROP VIEW IF EXISTS w4_a_view") })

		ro := r.withMode(domain.ModeReadOnly)
		_, err := ro.a.TestData.Start(ro.ctx, ro.spec("w4_plain", 5, 1))
		if codeOf(err) != errs.ReadonlyBlocked {
			t.Fatalf("read-only: %v", err)
		}
		if _, err := ro.a.TestData.Preview(ro.ctx, ro.spec("w4_plain", 5, 1)); err != nil {
			t.Fatalf("a preview writes nothing, so a read-only connection may show it: %v", err)
		}
		ask := r.withMode(domain.ModeAsk)
		s := ask.spec("w4_plain", 5, 1)
		s.Approved = false
		if _, err := ask.a.TestData.Start(ask.ctx, s); codeOf(err) != errs.NeedsApproval {
			t.Fatalf("ask without approval: %v", err)
		}
		if got := r.n("SELECT COUNT(*) FROM w4_plain"); got != 0 {
			t.Fatalf("a refused run wrote %d rows", got)
		}
		ask.generate(ask.spec("w4_plain", 5, 1)) // approved: runs
		if got := r.n("SELECT COUNT(*) FROM w4_plain"); got != 5 {
			t.Fatalf("approved run wrote %d rows", got)
		}
		// Agents have no access.
		agent := r.spec("w4_plain", 5, 1)
		agent.Caller = guard.CallerAgent
		if _, err := r.a.TestData.Start(r.ctx, agent); codeOf(err) != errs.PermissionDenied {
			t.Fatalf("agent: %v", err)
		}

		for name, tc := range map[string]struct {
			spec testdata.Spec
			code errs.Code
		}{
			"no rows":        {r.spec("w4_plain", 0, 1), errs.InvalidArgument},
			"too many rows":  {r.spec("w4_plain", testdata.MaxRows+1, 1), errs.InvalidArgument},
			"missing table":  {r.spec("w4_not_there", 5, 1), errs.NotFound},
			"a view":         {r.spec("w4_a_view", 5, 1), errs.NotSupported},
			"no table name":  {r.spec("", 5, 1), errs.InvalidArgument},
			"bad null ratio": {withRatio(r.spec("w4_plain", 5, 1), 1.5), errs.InvalidArgument},
			"unknown column": {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "nope"}), errs.InvalidArgument},
			"unknown gen":    {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "name", Generator: "magic"}), errs.InvalidArgument},
			"wrong type":     {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "n", Generator: "email"}), errs.InvalidArgument},
			"two rules":      {withRule(withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "n"}), testdata.ColumnRule{Column: "n"}), errs.InvalidArgument},
			"enum no values": {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "name", Generator: "enum"}), errs.InvalidArgument},
			"bad min":        {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "n", Generator: "int", Min: "x"}), errs.InvalidArgument},
			"empty range":    {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "n", Min: "5", Max: "1"}), errs.InvalidArgument},
			"out of type":    {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "n", Min: "40000", Max: "50000"}), errs.InvalidArgument},
			"unique bool":    {withRule(r.spec("w4_plain", 5, 1), testdata.ColumnRule{Column: "flag", Generator: "sequence"}), errs.InvalidArgument},
		} {
			if _, err := r.a.TestData.Preview(r.ctx, tc.spec); codeOf(err) != tc.code {
				t.Errorf("%s: preview gave %v, want %s", name, err, tc.code)
			}
			if _, err := r.a.TestData.Start(r.ctx, tc.spec); codeOf(err) != tc.code {
				t.Errorf("%s: start gave %v, want %s", name, err, tc.code)
			}
		}
	})
}

func withRatio(s testdata.Spec, v float64) testdata.Spec { s.NullRatio = &v; return s }
func withRule(s testdata.Spec, r testdata.ColumnRule) testdata.Spec {
	s.Columns = append(s.Columns, r)
	return s
}

// Rules override the choice of the generator; unique columns that cannot hold the rows are refused up front.
func TestGenerateRulesAndUniqueRanges(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		r.drop("w4_rules", "w4_tiny")
		r.sql("CREATE TABLE w4_rules (id integer PRIMARY KEY, label varchar(30), qty integer, day date, code char(3), price decimal(6,2), kind varchar(10) NOT NULL)")
		spec := r.spec("w4_rules", 300, 11)
		zero := 0.0
		spec.Columns = []testdata.ColumnRule{
			{Column: "label", Generator: "const", Value: "fixed 'text' \\ done", NullRatio: &zero},
			{Column: "qty", Generator: "int", Min: "10", Max: "12", NullRatio: &zero},
			{Column: "day", Generator: "date", Min: "2024-02-01", Max: "2024-02-10"},
			{Column: "code", Generator: "enum", Values: []string{"AAA", "BBB"}},
			{Column: "price", Generator: "decimal", Min: "0.5", Max: "0.75"},
			{Column: "kind", Generator: "skip"},
		}
		pv, err := r.a.TestData.Preview(r.ctx, spec)
		if err != nil || len(pv.Skipped) < 1 || len(pv.Warnings) == 0 || !strings.Contains(strings.Join(pv.Warnings, " "), "kind") {
			t.Fatalf("preview: %+v %v", pv, err)
		}
		// Skipping a NOT NULL column without a default is allowed (the user knows best) but warned; make it fail clearly.
		tk, err := r.a.TestData.Start(r.ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		done, _ := r.a.Tasks.Wait(r.ctx, tk.ID)
		if done.State != task.Failed || done.Error == nil {
			t.Fatalf("a missing NOT NULL value must fail the task: %+v", done)
		}
		if r.dialect != domain.DialectMySQL && r.dialect != domain.DialectMariaDB { // MySQL non-strict modes fill ''
			if got := r.n("SELECT COUNT(*) FROM w4_rules"); got != 0 {
				t.Fatalf("the failed batch left %d rows", got)
			}
		}
		r.sql("DELETE FROM w4_rules")
		spec.Columns[5] = testdata.ColumnRule{Column: "kind", Generator: "const", Value: "x"}
		r.generate(spec)
		if got := r.one("SELECT COUNT(*) FROM w4_rules WHERE label = " + r.lit("fixed 'text' \\ done")); got != "300" {
			t.Fatalf("const with quotes and a backslash: %s", got)
		}
		if got := r.sql("SELECT MIN(qty), MAX(qty), MIN(day), MAX(day), MIN(code), MAX(code), MIN(price), MAX(price) FROM w4_rules"); got[0][0] != "10" || got[0][1] != "12" ||
			!strings.HasPrefix(got[0][2], "2024-02-01") || got[0][4] != "AAA" || got[0][5] != "BBB" || got[0][6] != "0.50" && got[0][6] != "0.5" {
			t.Fatalf("ranges: %v", got)
		}

		// Unique columns that cannot hold the rows.
		r.sql("CREATE TABLE w4_tiny (id integer PRIMARY KEY, grade integer UNIQUE CHECK (grade BETWEEN 1 AND 5), flag " + r.pick("boolean", "tinyint(1)", "boolean") + " UNIQUE, d date UNIQUE)")
		for name, s := range map[string]testdata.Spec{
			"range of 5 for 6 unique rows": r.spec("w4_tiny", 6, 1),
		} {
			if _, err := r.a.TestData.Preview(r.ctx, s); codeOf(err) != errs.InvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		fits := r.spec("w4_tiny", 2, 1)
		fits.Columns = []testdata.ColumnRule{{Column: "d", Min: "2024-01-01", Max: "2024-01-02"}}
		r.generate(fits)
		if got := r.n("SELECT COUNT(DISTINCT grade) FROM w4_tiny"); got != 2 {
			t.Fatalf("unique grades: %d", got)
		}
	})
}

// A table and columns whose names need every kind of quoting, with a foreign key and a unique text column.
func TestGenerateHostileNames(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		parent, child := "p'a\"r`;--ent", "c'h\"i`;--ld"
		col, txt := "k\"e`y';--", "s'\"`;--text"
		r.drop(child, parent)
		r.sql("CREATE TABLE " + r.q(parent) + " (" + r.q(col) + " integer PRIMARY KEY, " + r.q(txt) + " varchar(40))")
		r.sql("CREATE TABLE " + r.q(child) + " (id " + r.pick("serial PRIMARY KEY", "int AUTO_INCREMENT PRIMARY KEY", "INTEGER PRIMARY KEY") + ", " + r.q("ref'\"`;--") + " integer NOT NULL, " +
			r.q(txt) + " varchar(40) NOT NULL UNIQUE, FOREIGN KEY (" + r.q("ref'\"`;--") + ") REFERENCES " + r.q(parent) + " (" + r.q(col) + "))")
		r.generate(r.spec(parent, 50, 9))
		r.generate(r.spec(child, 400, 9))
		if got := r.n("SELECT COUNT(*) FROM " + r.q(child) + " c LEFT JOIN " + r.q(parent) + " p ON p." + r.q(col) + " = c." + r.q("ref'\"`;--") + " WHERE p." + r.q(col) + " IS NULL"); got != 0 {
			t.Fatalf("orphans: %d", got)
		}
		if got := r.n("SELECT COUNT(DISTINCT " + r.q(txt) + ") FROM " + r.q(child)); got != 400 {
			t.Fatalf("unique text: %d", got)
		}
		// A hostile column name in a rule is just a name that is not there.
		s := r.spec(child, 5, 1)
		s.Columns = []testdata.ColumnRule{{Column: "x\"; DROP TABLE " + parent + "; --", Generator: "const", Value: "1"}}
		if _, err := r.a.TestData.Preview(r.ctx, s); codeOf(err) != errs.InvalidArgument {
			t.Fatalf("hostile rule: %v", err)
		}
		if got := r.n("SELECT COUNT(*) FROM " + r.q(parent)); got != 50 {
			t.Fatalf("parent: %d", got)
		}
	})
}

// A run that is cancelled part-way and resumed ends with exactly the rows asked for, no row twice.
func TestGenerateCancelAndResume(t *testing.T) {
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		rows := int64(300_000)
		if raceBuild {
			rows = 60_000
		}
		r.drop("w4_big")
		r.sql("CREATE TABLE w4_big (id integer PRIMARY KEY, email varchar(80) NOT NULL UNIQUE, n integer)")
		spec := r.spec("w4_big", rows, 21)
		tk, err := r.a.TestData.Start(r.ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Minute)
		for {
			cur, err := r.a.Tasks.Get(r.ctx, tk.ID)
			if err != nil {
				t.Fatal(err)
			}
			if cur.Progress.Rows > 0 || cur.State.Final() || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = r.a.Tasks.Cancel(r.ctx, tk.ID)
		done, err := r.a.Tasks.Wait(r.ctx, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		if done.State == task.Succeeded {
			t.Log("the run finished before the cancel; resume is not exercised on this database")
		} else {
			partial := r.n("SELECT COUNT(*) FROM w4_big")
			if partial == 0 || int64(partial) >= rows {
				t.Fatalf("after the cancel the table holds %d rows", partial)
			}
			res, err := r.a.Tasks.Resume(r.ctx, tk.ID)
			if err != nil {
				t.Fatal(err)
			}
			if done, err = r.a.Tasks.Wait(r.ctx, res.ID); err != nil || done.State != task.Succeeded {
				t.Fatalf("resume: %v %+v", err, done)
			}
		}
		if got := r.n("SELECT COUNT(*) FROM w4_big"); int64(got) != rows {
			t.Fatalf("rows after resume: %d, want %d", got, rows)
		}
		if got := r.n("SELECT COUNT(DISTINCT email) FROM w4_big"); int64(got) != rows {
			t.Fatalf("unique e-mails after resume: %d", got)
		}
		if got := r.sql("SELECT MIN(id), MAX(id) FROM w4_big"); got[0][0] != "1" || got[0][1] != strconv.FormatInt(rows, 10) {
			t.Fatalf("ids: %v", got)
		}
		// The data is the same as one uninterrupted run with the same seed.
		r.drop("w4_big2")
		r.sql("CREATE TABLE w4_big2 (id integer PRIMARY KEY, email varchar(80) NOT NULL UNIQUE, n integer)")
		r.generate(r.spec("w4_big2", rows, 21))
		if a, b := r.digest("SELECT id, email, n FROM w4_big ORDER BY id"), r.digest("SELECT id, email, n FROM w4_big2 ORDER BY id"); a != b {
			t.Fatal("a resumed run and an uninterrupted run with one seed differ")
		}
	})
}

// The most rows one run may write.
func TestGenerateOneMillionRows(t *testing.T) {
	if testing.Short() {
		t.Skip("one million rows")
	}
	each(t, domain.ModeFull, func(t *testing.T, r *rig) {
		rows := int64(testdata.MaxRows)
		if raceBuild {
			rows = 100_000
		}
		r.drop("w4_million")
		r.sql("CREATE TABLE w4_million (id integer PRIMARY KEY, email varchar(80) NOT NULL UNIQUE, name varchar(40), amount decimal(10,2), at " + r.pick("timestamp", "datetime", "datetime") + ")")
		start := time.Now()
		done := r.generate(r.spec("w4_million", rows, 3))
		t.Logf("%d rows in %s (%s)", rows, time.Since(start).Round(time.Millisecond), resultOf(t, done).Mode)
		if got := r.n("SELECT COUNT(*) FROM w4_million"); int64(got) != rows {
			t.Fatalf("rows: %d", got)
		}
	})
}
