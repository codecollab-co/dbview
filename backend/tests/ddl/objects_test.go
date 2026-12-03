package ddl_test

import (
	"context"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/ddl"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func hasRisk(p ddl.Plan, code string) bool {
	for _, s := range p.Steps {
		for _, r := range s.Risks {
			if r.Code == code {
				return true
			}
		}
	}
	return false
}

func TestDropTruncateCopyRename(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			parent := parentTable()
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &parent})
			l.exec("INSERT INTO parents (id, label) VALUES (1, 'one'), (2, 'two'), (3, 'three')")
			l.must(ddl.Spec{Action: ddl.CreateView, Name: "v_parents", Definition: "SELECT id, label FROM parents"})
			child := ddl.Table{Name: "kids", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "parent_id", Type: "integer"}},
				PrimaryKey:  &ddl.PrimaryKey{Columns: []string{"id"}},
				ForeignKeys: []ddl.ForeignKey{{Name: "fk_kids_parent", Columns: []string{"parent_id"}, RefTable: "parents", RefColumns: []string{"id"}}}}
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &child})

			// copy: structure only, then with data
			l.must(ddl.Spec{Action: ddl.CopyTable, Name: "parents", NewName: "parents_structure"})
			if got := l.scalar("SELECT count(*) FROM parents_structure"); got != "0" {
				t.Errorf("structure copy has %s rows", got)
			}
			cp := l.must(ddl.Spec{Action: ddl.CopyTable, Name: "parents", NewName: "parents_full", WithData: true})
			if got := l.scalar("SELECT count(*) FROM parents_full"); got != "3" {
				t.Errorf("data copy has %s rows", got)
			}
			if !strings.Contains(sqlOf(cp.Plan), "INSERT INTO") || !hasRisk(cp.Plan, ddl.RiskLongRunning) {
				t.Errorf("copy with data should say it is long running:\n%s", sqlOf(cp.Plan))
			}
			if _, err := l.plan(ddl.Spec{Action: ddl.CopyTable, Name: "parents", NewName: "parents_full"}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("copy onto an existing table: %v", err)
			}
			if _, err := l.plan(ddl.Spec{Action: ddl.CopyTable, Name: "ghost", NewName: "x"}); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("copy of a missing table: %v", err)
			}
			a, _ := l.table("parents")
			b, _ := l.table("parents_full")
			if len(a.Columns) != len(b.Columns) || (a.PrimaryKey == nil) != (b.PrimaryKey == nil) {
				t.Errorf("copy differs from the source: %+v vs %+v", a, b)
			}

			// rename
			l.must(ddl.Spec{Action: ddl.RenameTable, Name: "parents_full", NewName: "parents_renamed"})
			if got := l.scalar("SELECT count(*) FROM parents_renamed"); got != "3" {
				t.Errorf("renamed table has %s rows", got)
			}
			if _, err := l.plan(ddl.Spec{Action: ddl.RenameTable, Name: "parents_renamed", NewName: "parents"}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("rename onto an existing table: %v", err)
			}

			// truncate
			tp, err := l.plan(ddl.Spec{Action: ddl.TruncateTable, Name: "parents_renamed"})
			if err != nil || !tp.Destructive || !hasRisk(tp, ddl.RiskDataLoss) {
				t.Fatalf("truncate is not labelled destructive: %v %+v", err, tp)
			}
			l.must(ddl.Spec{Action: ddl.TruncateTable, Name: "parents_renamed"})
			if got := l.scalar("SELECT count(*) FROM parents_renamed"); got != "0" {
				t.Errorf("truncate left %s rows", got)
			}

			// drop: dependencies are listed, the plan is destructive
			dp, err := l.plan(ddl.Spec{Action: ddl.DropTable, Name: "parents"})
			if err != nil {
				t.Fatal(err)
			}
			kinds := map[string]bool{}
			for _, d := range dp.Dependencies {
				kinds[d.Kind] = true
			}
			if !dp.Destructive || !hasRisk(dp, ddl.RiskIrreversible) || !kinds["view"] || !kinds["foreign_key"] || len(dp.Warnings) == 0 {
				t.Errorf("drop of a referenced table: destructive=%v deps=%+v warnings=%v", dp.Destructive, dp.Dependencies, dp.Warnings)
			}
			if !strings.Contains(sqlOf(dp), "IF EXISTS") {
				t.Errorf("drop without IF EXISTS: %s", sqlOf(dp))
			}
			l.must(ddl.Spec{Action: ddl.DropTable, Name: "parents_renamed"})
			l.must(ddl.Spec{Action: ddl.DropTable, Name: "parents_structure"})
			if _, err := l.plan(ddl.Spec{Action: ddl.DropTable, Name: "parents_renamed"}); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("drop of a missing table: %v", err)
			}
			// dropping a table that others reference fails on the server (PostgreSQL, MySQL) and says which step
			if tgt.name != "sqlite" {
				if _, err := l.apply(context.Background(), "lab", l.at(ddl.Spec{Action: ddl.DropTable, Name: "parents"})); err == nil {
					t.Errorf("dropped a referenced table without CASCADE")
				}
			}
			if tgt.name == "postgres" {
				if out := l.must(ddl.Spec{Action: ddl.DropTable, Name: "parents", Cascade: true}); !strings.Contains(sqlOf(out.Plan), "CASCADE") {
					t.Errorf("cascade missing")
				}
			}
		})
	}
}

func TestCascadeIsPostgresOnly(t *testing.T) {
	l := newLab(t, targets[3], "full")
	tb := parentTable()
	l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
	if _, err := l.plan(ddl.Spec{Action: ddl.DropTable, Name: "parents", Cascade: true}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("cascade on SQLite: %v", err)
	}
}

func TestSchemasAndDatabases(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			ctx := context.Background()
			if tgt.name != "postgres" {
				for _, a := range []ddl.Action{ddl.CreateSchema, ddl.DropSchema} {
					if _, err := l.plan(ddl.Spec{Action: a, Name: "r2_s"}); errs.CodeOf(err) != errs.NotSupported {
						t.Errorf("%s: %v", a, err)
					}
				}
			}
			if tgt.name == "sqlite" {
				for _, a := range []ddl.Action{ddl.CreateDatabase, ddl.DropDatabase} {
					if _, err := l.plan(ddl.Spec{Action: a, Name: "r2_db"}); errs.CodeOf(err) != errs.NotSupported {
						t.Errorf("%s: %v", a, err)
					}
				}
				return
			}
			// a second database next to the lab's own
			l.drop(ctx, ddl.Spec{Action: ddl.DropDatabase, Name: "r2_ddl_extra"})
			p, err := l.svc.Plan(ctx, ddl.Request{Connection: "admin", Caller: cli, Spec: ddl.Spec{Action: ddl.CreateDatabase, Name: "r2_ddl_extra"}})
			if err != nil || p.Transactional || len(p.Steps) != 1 {
				t.Fatalf("create database plan: %v %+v", err, p)
			}
			if _, err := l.apply(ctx, "admin", ddl.Spec{Action: ddl.CreateDatabase, Name: "r2_ddl_extra"}); err != nil {
				t.Fatal(err)
			}
			if _, err := l.svc.Plan(ctx, ddl.Request{Connection: "admin", Caller: cli, Spec: ddl.Spec{Action: ddl.CreateDatabase, Name: "r2_ddl_extra"}}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("create twice: %v", err)
			}
			if p, err := l.svc.Plan(ctx, ddl.Request{Connection: "admin", Caller: cli, Spec: ddl.Spec{Action: ddl.CreateDatabase, Name: "r2_ddl_extra", IfNotExists: true}}); err != nil || !p.Empty {
				t.Errorf("create if not exists should be empty: %v %+v", err, p)
			}
			dp, err := l.svc.Plan(ctx, ddl.Request{Connection: "admin", Caller: cli, Spec: ddl.Spec{Action: ddl.DropDatabase, Name: "r2_ddl_extra"}})
			if err != nil || !dp.Destructive || !hasRisk(dp, ddl.RiskIrreversible) {
				t.Fatalf("drop database not labelled: %v %+v", err, dp)
			}
			if _, err := l.apply(ctx, "admin", ddl.Spec{Action: ddl.DropDatabase, Name: "r2_ddl_extra"}); err != nil {
				t.Fatal(err)
			}
			if _, err := l.svc.Plan(ctx, ddl.Request{Connection: "admin", Caller: cli, Spec: ddl.Spec{Action: ddl.DropDatabase, Name: "r2_ddl_extra"}}); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("drop twice: %v", err)
			}
			if tgt.name == "postgres" {
				// the database the connection is on cannot be dropped
				if _, err := l.plan(ddl.Spec{Action: ddl.DropDatabase, Name: dbName(tgt)}); errs.CodeOf(err) != errs.InvalidArgument {
					t.Errorf("drop own database: %v", err)
				}
				l.must(ddl.Spec{Action: ddl.CreateSchema, Name: "r2_s"})
				if _, err := l.plan(ddl.Spec{Action: ddl.CreateSchema, Name: "r2_s"}); errs.CodeOf(err) != errs.Conflict {
					t.Errorf("create schema twice: %v", err)
				}
				tb := parentTable()
				l.must(ddl.Spec{Action: ddl.CreateTable, Schema: "r2_s", Table: &tb})
				if got, err := l.svc.Table(ctx, "lab", "", "r2_s", "parents"); err != nil || got.Name != "parents" {
					t.Errorf("table in the new schema: %v %+v", err, got)
				}
				sp, err := l.plan(ddl.Spec{Action: ddl.DropSchema, Name: "r2_s"})
				if err != nil || !sp.Destructive || !hasRisk(sp, ddl.RiskMayFail) {
					t.Fatalf("drop schema plan: %v %+v", err, sp)
				}
				if _, err := l.apply(ctx, "lab", ddl.Spec{Action: ddl.DropSchema, Name: "r2_s"}); err == nil {
					t.Errorf("dropped a non-empty schema without CASCADE")
				}
				l.must(ddl.Spec{Action: ddl.DropSchema, Name: "r2_s", Cascade: true})
				if _, err := l.plan(ddl.Spec{Action: ddl.DropSchema, Name: "pg_catalog"}); errs.CodeOf(err) != errs.InvalidArgument {
					t.Errorf("drop system schema: %v", err)
				}
			}
		})
	}
}

func TestDestructiveAlterIsLabelled(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			tb := everyKind("kinds")
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
			want := tb
			want.Columns = tb.Columns[:len(tb.Columns)-1] // drop blob_col
			want.Columns = append([]ddl.Column(nil), want.Columns...)
			p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &want})
			if err != nil {
				t.Fatal(err)
			}
			if !p.Destructive || !hasRisk(p, ddl.RiskDataLoss) {
				t.Errorf("dropping a column is not labelled destructive: %+v", p)
			}
			// shrinking a varchar is flagged too
			shrink := tb
			shrink.Columns = append([]ddl.Column(nil), tb.Columns...)
			for i := range shrink.Columns {
				if shrink.Columns[i].Name == "title" {
					shrink.Columns[i].Length = 10
				}
			}
			p, err = l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &shrink})
			if err != nil || !p.Destructive {
				t.Errorf("shrinking a column is not destructive: %v %+v", err, p)
			}
			if !strings.Contains(sqlOf(p), "10") {
				t.Errorf("plan lacks the new length: %s", sqlOf(p))
			}
		})
	}
}

func TestHostileNames(t *testing.T) {
	names := []string{`we"ird`, "a b", "back`tick", "select", "order", "user", "ünï-çödé 表", "it's", "semi;colon", "--dash", "/*c*/", `back\slash`, "1; DROP TABLE x"}
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			for i, name := range names {
				t.Run(name, func(t *testing.T) {
					other := names[(i+1)%len(names)]
					tb := ddl.Table{Name: name, Comment: "it's a \\ comment; -- not SQL", Columns: []ddl.Column{
						{Name: "id", Type: "integer"},
						{Name: other, Type: "varchar", Length: 30, Default: "'it''s'; --", Comment: `C:\temp 'x'`},
						{Name: "from", Type: "text"},
					}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}},
						Indexes: []ddl.Index{{Columns: []string{other}}}}
					if tgt.name == "sqlite" {
						tb.Comment, tb.Columns[1].Comment = "", ""
					}
					tb.Columns[1].Default = "'it''s'"
					l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
					got, err := l.table(name)
					if err != nil {
						t.Fatalf("read back: %v", err)
					}
					if len(got.Columns) != 3 || got.Columns[1].Name != other {
						t.Fatalf("columns: %+v", got.Columns)
					}
					if p, err := l.plan(ddl.Spec{Action: ddl.AlterTable, Table: &tb}); err != nil || !p.Empty {
						t.Fatalf("not idempotent: %v\n%s", err, sqlOf(p))
					}
					// rename it, add a column, then drop it, with the hostile name quoted every time
					tb2 := tb
					tb2.Columns = append(append([]ddl.Column(nil), tb.Columns...), ddl.Column{Name: name + "2", Type: "integer"})
					l.must(ddl.Spec{Action: ddl.AlterTable, Table: &tb2})
					l.must(ddl.Spec{Action: ddl.RenameTable, Name: name, NewName: other})
					l.must(ddl.Spec{Action: ddl.DropTable, Name: other})
				})
			}
		})
	}
}

func TestControlCharactersAreRefused(t *testing.T) {
	l := newLab(t, targets[3], "full")
	for _, name := range []string{"", "  ", "a\x00b", "a\nb", "tab\there"} {
		tb := ddl.Table{Name: name, Columns: []ddl.Column{{Name: "id", Type: "integer"}}}
		if _, err := l.plan(ddl.Spec{Action: ddl.CreateTable, Table: &tb}); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("table %q: %v", name, err)
		}
		tb = ddl.Table{Name: "t", Columns: []ddl.Column{{Name: name, Type: "integer"}}}
		if _, err := l.plan(ddl.Spec{Action: ddl.CreateTable, Table: &tb}); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("column %q: %v", name, err)
		}
	}
	// a default that smuggles a second statement is refused, not run
	tb := ddl.Table{Name: "t", Columns: []ddl.Column{{Name: "id", Type: "integer", Default: "1); DROP TABLE x; --"}}}
	if _, err := l.plan(ddl.Spec{Action: ddl.CreateTable, Table: &tb}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("injected default: %v", err)
	}
	tb = ddl.Table{Name: "t", Columns: []ddl.Column{{Name: "id", Native: "integer); DROP TABLE x; --"}}}
	if _, err := l.plan(ddl.Spec{Action: ddl.CreateTable, Table: &tb}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Errorf("injected type: %v", err)
	}
}

func TestFailureMidway(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt, "full")
			tb := ddl.Table{Name: "fm", Columns: []ddl.Column{{Name: "id", Type: "integer"}, {Name: "v", Type: "varchar", Length: 20}}, PrimaryKey: &ddl.PrimaryKey{Columns: []string{"id"}}}
			l.must(ddl.Spec{Action: ddl.CreateTable, Table: &tb})
			l.exec("INSERT INTO fm (id, v) VALUES (1, 'dup'), (2, 'dup')")
			want := tb
			want.Columns = append(append([]ddl.Column(nil), tb.Columns...), ddl.Column{Name: "extra", Type: "integer"})
			want.Uniques = []ddl.Unique{{Name: "uq_v", Columns: []string{"v"}}}

			out, err := l.apply(context.Background(), "lab", l.at(ddl.Spec{Action: ddl.AlterTable, Table: &want}))
			if err == nil {
				t.Fatal("the duplicate values should have made the unique constraint fail")
			}
			if out.Failed == 0 || out.Steps[out.Failed-1].Status != "failed" || out.Steps[out.Failed-1].ErrorMessage == "" {
				t.Fatalf("the failed step is not reported: %+v", out)
			}
			if !strings.Contains(err.Error(), "Step ") {
				t.Errorf("error does not name the step: %v", err)
			}
			for _, s := range out.Steps[out.Failed:] {
				if s.Status != "skipped" {
					t.Errorf("a step after the failure ran: %+v", s)
				}
			}
			cur, terr := l.table("fm")
			if terr != nil {
				t.Fatal(terr)
			}
			hasExtra := false
			for _, c := range cur.Columns {
				hasExtra = hasExtra || c.Name == "extra"
			}
			if out.RolledBack != p(tgt) {
				t.Errorf("rolledBack=%v, want %v", out.RolledBack, p(tgt))
			}
			if p(tgt) && hasExtra {
				t.Errorf("transactional database kept the column added before the failure")
			}
			if !p(tgt) && !hasExtra {
				t.Errorf("MySQL and MariaDB commit each statement: the earlier step should have stayed (and be reported as ok)")
			}
			if !p(tgt) && out.Steps[0].Status != "ok" {
				t.Errorf("earlier step status: %+v", out.Steps[0])
			}
			if got := l.scalar("SELECT count(*) FROM fm"); got != "2" {
				t.Errorf("rows changed: %s", got)
			}
		})
	}
}

// p reports whether the database runs DDL inside a transaction.
func p(tgt target) bool { return tgt.name == "postgres" || tgt.name == "sqlite" }

func TestModesAndCallers(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			tb := parentTable()
			spec := ddl.Spec{Action: ddl.CreateTable, Table: &tb}
			ctx := context.Background()

			ro := newLab(t, tgt, "read-only")
			plan, err := ro.plan(spec)
			if err != nil || plan.Approval.Verdict != guard.Block || plan.Approval.Code != string(errs.ReadonlyBlocked) {
				t.Fatalf("read-only plan: %v %+v", err, plan.Approval)
			}
			if _, err := ro.svc.Apply(ctx, ddl.ApplyRequest{Request: ddl.Request{Connection: "lab", Caller: cli, Spec: ro.at(spec)}, Approved: true, Fingerprint: plan.Fingerprint}); errs.CodeOf(err) != errs.ReadonlyBlocked {
				t.Errorf("read-only apply, even approved: %v", err)
			}
			if _, err := ro.table("parents"); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("read-only apply created the table: %v", err)
			}

			ask := newLab(t, tgt, "ask")
			req := ddl.Request{Connection: "lab", Caller: guard.Caller{Type: guard.CallerUI}, Spec: ask.at(spec)}
			plan, err = ask.svc.Plan(ctx, req)
			if err != nil || plan.Approval.Verdict != guard.NeedsApproval {
				t.Fatalf("ask plan: %v %+v", err, plan.Approval)
			}
			if _, err := ask.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Fingerprint: plan.Fingerprint}); errs.CodeOf(err) != errs.NeedsApproval {
				t.Errorf("ask apply without the confirm flag: %v", err)
			}
			if _, err := ask.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Approved: true}); errs.CodeOf(err) != errs.InvalidArgument {
				t.Errorf("apply without a fingerprint: %v", err)
			}
			if _, err := ask.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Approved: true, Fingerprint: "0000000000000000"}); errs.CodeOf(err) != errs.Conflict {
				t.Errorf("apply of a plan that was not reviewed: %v", err)
			}
			if _, err := ask.table("parents"); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("a refused apply created the table: %v", err)
			}

			full := newLab(t, tgt, "full")
			for _, c := range []struct {
				caller guard.Caller
				code   errs.Code
			}{
				{guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}, errs.PermissionDenied},
				{guard.Caller{Type: guard.CallerMCP, Policy: guard.PolicyNone}, errs.PermissionDenied},
				{guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyWriteWithApproval}, errs.NeedsApproval},
				{guard.Caller{Type: guard.CallerCLI}, errs.NeedsApproval},
			} {
				req := ddl.Request{Connection: "lab", Caller: c.caller, Spec: full.at(spec)}
				plan, err := full.svc.Plan(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := full.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Fingerprint: plan.Fingerprint}); errs.CodeOf(err) != c.code {
					t.Errorf("%+v: got %v, want %s", c.caller, err, c.code)
				}
			}
			if _, err := full.table("parents"); errs.CodeOf(err) != errs.NotFound {
				t.Errorf("an unapproved agent apply created the table: %v", err)
			}
			// the UI in full mode needs no confirm flag, but still needs the reviewed fingerprint
			req = ddl.Request{Connection: "lab", Caller: guard.Caller{Type: guard.CallerUI}, Spec: full.at(spec)}
			plan, _ = full.svc.Plan(ctx, req)
			if _, err := full.svc.Apply(ctx, ddl.ApplyRequest{Request: req, Fingerprint: plan.Fingerprint}); err != nil {
				t.Errorf("UI apply in full mode: %v", err)
			}
		})
	}
}
