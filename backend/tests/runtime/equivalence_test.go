package runtime_test

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/runtime"
)

// scrub removes what legitimately differs between two runs of the same statement.
func scrub(res query.RunResult) query.RunResult {
	for i := range res.Statements {
		res.Statements[i].DurationMs = 0
	}
	return res
}

func errBody(err error) any {
	if err == nil {
		return nil
	}
	e := errs.From(err)
	return [6]any{e.Code, e.Message, e.Detail, e.Hint, e.NextAction, e.Risk}
}

// TestAttachedEqualsHeadless runs one scenario through the in-process services and
// through the socket and demands identical results, errors included.
func TestAttachedEqualsHeadless(t *testing.T) {
	r := newRig(t)
	remote, _ := r.start(t, 0)
	ctx := context.Background()
	cli := guard.Caller{Type: guard.CallerCLI}
	id := string(r.conn.ID)

	runs := []query.RunRequest{
		{Connection: "sample", SQL: "SELECT * FROM items ORDER BY id", Caller: cli},
		{Connection: id, SQL: "SELECT id, name FROM items ORDER BY id", Caller: cli, Page: &query.PageSpec{No: 2, Size: 1}},
		{Connection: "sample", SQL: "SELECT 1; SELECT 'two'", Caller: cli},
		{Connection: "sample", SQL: "SELECT * FROM items", Caller: cli, Limit: 2},
		{Connection: "sample", SQL: "DELETE FROM items", Caller: cli, DryRun: true},
		{Connection: "sample", SQL: "DELETE FROM items", Caller: cli},                      // READONLY_BLOCKED
		{Connection: "sample", SQL: "SELECT * FROM nope", Caller: cli},                     // database error
		{Connection: "missing", SQL: "SELECT 1", Caller: cli},                              // NOT_FOUND
		{Connection: "sample", SQL: "SELECT 1", Caller: cli, Page: &query.PageSpec{No: 0}}, // INVALID_ARGUMENT
	}
	for _, req := range runs {
		want, wantErr := r.local.Run(ctx, req)
		got, gotErr := remote.Run(ctx, req)
		if !reflect.DeepEqual(scrub(got), scrub(want)) {
			t.Errorf("Run(%q) differs\n attached: %+v\n headless: %+v", req.SQL, scrub(got), scrub(want))
		}
		if !reflect.DeepEqual(errBody(gotErr), errBody(wantErr)) {
			t.Errorf("Run(%q) error differs\n attached: %v\n headless: %v", req.SQL, gotErr, wantErr)
		}
	}

	wantTypes, _ := r.local.Types(ctx)
	for i := range wantTypes {
		wantTypes[i].OptionKeys = nil // the allow-list of driver options stays in the process that saves connections; it is not on the wire
	}
	if gotTypes, err := remote.Types(ctx); err != nil || !reflect.DeepEqual(gotTypes, wantTypes) {
		t.Errorf("Types differ: %v %v", gotTypes, err)
	}
	wantList, _ := r.local.ListConnections(ctx)
	if got, err := remote.ListConnections(ctx); err != nil || !reflect.DeepEqual(got, wantList) {
		t.Errorf("ListConnections differ: %v %v", got, err)
	}
	wantConn, _ := r.local.ResolveConnection(ctx, "sample")
	if got, err := remote.ResolveConnection(ctx, "sample"); err != nil || !reflect.DeepEqual(got, wantConn) {
		t.Errorf("ResolveConnection differs: %v %v", got, err)
	}
	if _, err := remote.ResolveConnection(ctx, "nobody"); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("ResolveConnection(nobody) = %v, want NOT_FOUND", err)
	}

	wantDB, _ := r.local.Databases(ctx, "sample")
	gotDB, err := remote.Databases(ctx, "sample")
	if err != nil || !reflect.DeepEqual(gotDB, wantDB) {
		t.Errorf("Databases differ: %v %v", gotDB, err)
	}
	wantSch, _ := r.local.Schemas(ctx, "sample", "")
	if got, err := remote.Schemas(ctx, "sample", ""); err != nil || !reflect.DeepEqual(got, wantSch) {
		t.Errorf("Schemas differ: %v %v", got, err)
	}
	wantObj, _ := r.local.Objects(ctx, "sample", "", "", domain.KindTable)
	if got, err := remote.Objects(ctx, "sample", "", "", domain.KindTable); err != nil || !reflect.DeepEqual(got, wantObj) {
		t.Errorf("Objects differ: %v %v", got, err)
	}
	wantTab, _ := r.local.Table(ctx, "sample", "", "", "items")
	if got, err := remote.Table(ctx, "sample", "", "", "items"); err != nil || !reflect.DeepEqual(got, wantTab) {
		t.Errorf("Table differs: %v %v", got, err)
	}
	if _, err := remote.Table(ctx, "sample", "", "", "nope"); errs.CodeOf(err) != errs.CodeOf(func() error { _, e := r.local.Table(ctx, "sample", "", "", "nope"); return e }()) {
		t.Errorf("Table(nope) error code differs: %v", err)
	}

	wantRep, _ := r.local.TestConnection(ctx, r.conn)
	gotRep, err := remote.TestConnection(ctx, r.conn)
	if err != nil || gotRep.OK != wantRep.OK || len(gotRep.Steps) != len(wantRep.Steps) || !reflect.DeepEqual(gotRep.Server, wantRep.Server) {
		t.Errorf("TestConnection differs: %+v vs %+v (%v)", gotRep, wantRep, err)
	}

	// The history is shared state; both views must list the same entries.
	wantHist, _ := r.local.History(ctx, "", 100)
	gotHist, err := remote.History(ctx, "", 100)
	if err != nil || !reflect.DeepEqual(gotHist, wantHist) {
		t.Errorf("History differs (%d vs %d entries): %v", len(gotHist), len(wantHist), err)
	}
}

func TestSaveAndDeleteThroughTheSocketKeepThePasswordSecret(t *testing.T) {
	r := newRig(t)
	remote, _ := r.start(t, 0)
	ctx := context.Background()
	pw := domain.Secret("hunter2-secret")
	saved, err := remote.SaveConnection(ctx, conn.SaveInput{
		Connection: domain.Connection{Name: "pg-one", TypeID: "postgres", Host: "db.example", Port: 5432, Database: "app", User: "me", Mode: domain.ModeReadOnly},
		Password:   &pw,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.HasPassword() {
		t.Fatal("the password did not arrive: connection has no secret")
	}
	got, err := r.app.Secrets.Get(saved.SecretRef)
	if err != nil || got != pw {
		t.Fatalf("stored password = %v, %v; want the one sent (not a placeholder)", got.Reveal(), err)
	}
	if err := remote.DeleteConnection(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Secrets.Get(saved.SecretRef); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("password survived the delete: %v", err)
	}
	if _, err := remote.SaveConnection(ctx, conn.SaveInput{Connection: domain.Connection{Name: "bad name", TypeID: "nope"}}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("invalid save = %v, want INVALID_ARGUMENT", err)
	}
}

// A socket client is the CLI whatever it claims, so it cannot borrow the caller rules of the UI.
func TestSocketClientCannotClaimAnotherCaller(t *testing.T) {
	r := newRig(t)
	remote, _ := r.start(t, 0)
	ctx := context.Background()
	if _, err := remote.Run(ctx, query.RunRequest{Connection: "sample", SQL: "SELECT 1", Caller: guard.Caller{Type: guard.CallerUI}}); err != nil {
		t.Fatal(err)
	}
	hist, _ := r.local.History(ctx, "", 1)
	if len(hist) != 1 || hist[0].Caller != string(guard.CallerCLI) {
		t.Fatalf("history caller = %+v, want cli", hist)
	}
}

func TestConcurrentCallsAreSafe(t *testing.T) {
	r := newRig(t)
	remote, _ := r.start(t, 0)
	ctx := context.Background()
	var wg sync.WaitGroup
	errc := make(chan error, 64)
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 3 {
			case 0:
				res, err := remote.Run(ctx, query.RunRequest{Connection: "sample", SQL: "SELECT * FROM items", Caller: guard.Caller{Type: guard.CallerCLI}})
				if err == nil && res.Statements[0].RowCount != 3 {
					err = errs.New(errs.Internal, "wrong row count")
				}
				errc <- err
			case 1:
				_, err := remote.Table(ctx, "sample", "", "", "items")
				errc <- err
			default:
				_, err := remote.ListConnections(ctx)
				errc <- err
			}
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestClientIsACore(t *testing.T) {
	var _ runtime.Core = (*runtime.Client)(nil)
	var _ runtime.Core = runtime.Local{}
}
