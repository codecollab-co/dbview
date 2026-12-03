package query_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

type world struct {
	svc  *query.Service
	drv  *testkit.Driver
	hist *testkit.History
}

func ints(n int) []domain.Row {
	rows := make([]domain.Row, n)
	for i := range rows {
		rows[i] = domain.Row{domain.Int(int64(i + 1))}
	}
	return rows
}

func affected(n int64) *int64 { return &n }

func newWorld(t *testing.T, mode domain.AccessMode) *world {
	t.Helper()
	col := []domain.Column{{Position: 1, Name: "n", TypeName: "int4", Kind: domain.CellInt}}
	drv := &testkit.Driver{Results: map[string]testkit.Result{
		"SELECT n":       {Columns: col, Rows: ints(5)},
		"SELECT big":     {Columns: col, Rows: ints(5000)},
		"SELECT none":    {Columns: col, Rows: nil},
		"SELECT wide":    {Columns: col, Rows: []domain.Row{{domain.Text(string(make([]byte, domain.MaxCellBytes+10)))}}},
		"SELECT slow":    {Columns: col, WaitForCancel: true},
		"SELECT boom":    {Err: errs.New(errs.DatabaseError, "division by zero")},
		"INSERT INTO t":  {Affected: affected(3), WritesData: true},
		"CREATE TABLE t": {WritesData: true},
	}}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", DefaultPort: 5432, Dialect: domain.DialectPostgres}, drv)
	ids := &testkit.SeqIDs{}
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Millisecond)
	conns := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, ids, clock)
	if _, err := conns.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
		Name: "db", TypeID: "postgres", Host: "h", Database: "main", Mode: mode,
	}}); err != nil {
		t.Fatal(err)
	}
	h := &testkit.History{}
	return &world{svc: query.New(conns, h, ids, clock), drv: drv, hist: h}
}

func req(sql string) query.RunRequest {
	return query.RunRequest{Connection: "db", SQL: sql, Caller: guard.Caller{Type: guard.CallerUI}}
}

func TestRunsASelectAndReturnsTypedRows(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	res, err := w.svc.Run(context.Background(), req("SELECT n"))
	if err != nil {
		t.Fatal(err)
	}
	st := res.Statements[0]
	if !st.Executed || st.RowCount != 5 || st.HasMore || len(st.Columns) != 1 || st.Rows[4][0].Int != 5 {
		t.Fatalf("%+v", st)
	}
	if len(w.hist.Entries) != 1 || w.hist.Entries[0].Status != "ok" || *w.hist.Entries[0].Rows != 5 {
		t.Fatalf("history %+v", w.hist.Entries)
	}
}

func TestStreamedLimitKeepsOnlyTheFirstRows(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	r := req("SELECT big")
	r.Limit = 7
	res, err := w.svc.Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if st := res.Statements[0]; st.RowCount != 7 || !st.HasMore {
		t.Fatalf("%+v", st)
	}
	res, _ = w.svc.Run(context.Background(), req("SELECT big"))
	if st := res.Statements[0]; st.RowCount != query.DefaultLimit || !st.HasMore {
		t.Fatalf("default limit: rowCount %d hasMore %v", st.RowCount, st.HasMore)
	}
	res, _ = w.svc.Run(context.Background(), req("SELECT n"))
	if res.Statements[0].HasMore {
		t.Fatal("5 rows under the limit must not say there are more")
	}
}

func TestPagedMode(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	r := req("SELECT big")
	r.Page = &query.PageSpec{No: 3, Size: 100}
	res, err := w.svc.Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	st := res.Statements[0]
	if st.RowCount != 100 || st.Rows[0][0].Int != 201 || st.Page == nil || !st.Page.HasNext || st.Page.FirstRow != 201 {
		t.Fatalf("%+v page %+v", st.Rows[0], st.Page)
	}
	r.Page = &query.PageSpec{No: 50, Size: 100} // exactly the last page
	res, _ = w.svc.Run(context.Background(), r)
	if st := res.Statements[0]; st.RowCount != 100 || st.Page.HasNext {
		t.Fatalf("last page: %d rows, hasNext %v", st.RowCount, st.Page.HasNext)
	}
	r.Page = &query.PageSpec{No: 51, Size: 100}
	res, _ = w.svc.Run(context.Background(), r)
	if st := res.Statements[0]; st.RowCount != 0 || st.Page.HasNext {
		t.Fatalf("past the end: %+v", st)
	}
}

func TestPagedModeRules(t *testing.T) {
	w := newWorld(t, domain.ModeFull)
	ctx := context.Background()
	cases := map[string]query.RunRequest{
		"two statements":    {SQL: "SELECT n; SELECT n", Page: &query.PageSpec{No: 1}},
		"not a select":      {SQL: "INSERT INTO t", Page: &query.PageSpec{No: 1}},
		"page zero":         {SQL: "SELECT n", Page: &query.PageSpec{No: 0}},
		"page size too big": {SQL: "SELECT n", Page: &query.PageSpec{No: 1, Size: query.MaxPageSize + 1}},
	}
	for name, r := range cases {
		r.Connection, r.Caller = "db", guard.Caller{Type: guard.CallerUI}
		if _, err := w.svc.Run(ctx, r); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(w.drv.Executed()) != 0 {
		t.Fatalf("nothing may run: %v", w.drv.Executed())
	}
}

func TestInvalidRequests(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	ctx := context.Background()
	bad := []query.RunRequest{
		{SQL: "SELECT n"}, // no connection
		{Connection: "db", SQL: "SELECT n", Limit: -1},
		{Connection: "db", SQL: "SELECT n", Limit: query.MaxLimit + 1},
		{Connection: "db", SQL: "SELECT n", Timeout: -time.Second},
		{Connection: "db", SQL: "  "},
	}
	for i, r := range bad {
		if _, err := w.svc.Run(ctx, r); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("case %d: %v", i, err)
		}
	}
	if _, err := w.svc.Run(ctx, query.RunRequest{Connection: "ghost", SQL: "SELECT n"}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("unknown connection: %v", err)
	}
}

func TestReadOnlyBlocksWritesBeforeTheDriverIsOpened(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	res, err := w.svc.Run(context.Background(), req("SELECT n; INSERT INTO t"))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.ReadonlyBlocked {
		t.Fatalf("%v", err)
	}
	if len(w.drv.Opened()) != 0 || len(w.drv.Executed()) != 0 {
		t.Fatal("a blocked call must not open a session or run the earlier SELECT")
	}
	if res.Statements[0].Executed || len(res.Statements) != 2 {
		t.Fatalf("%+v", res.Statements)
	}
	if len(w.hist.Entries) != 1 || w.hist.Entries[0].Status != "blocked" || w.hist.Entries[0].ErrorCode != "READONLY_BLOCKED" {
		t.Fatalf("history %+v", w.hist.Entries)
	}
}

func TestApprovalFlow(t *testing.T) {
	w := newWorld(t, domain.ModeAsk)
	cli := guard.Caller{Type: guard.CallerCLI}
	r := query.RunRequest{Connection: "db", SQL: "INSERT INTO t", Caller: cli}
	if _, err := w.svc.Run(context.Background(), r); errs.CodeOf(err) != errs.NeedsApproval {
		t.Fatalf("%v", err)
	}
	if len(w.drv.Executed()) != 0 {
		t.Fatal("must not run without approval")
	}
	r.Approved = true
	res, err := w.svc.Run(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if st := res.Statements[0]; st.RowsAffected == nil || *st.RowsAffected != 3 || !st.Executed {
		t.Fatalf("%+v", st)
	}
	// The entry shows the verdict that applied, and that approval was needed and given.
	if st := res.Statements[0]; st.Verdict != guard.Allow || !st.Approved || st.Reason == "" {
		t.Fatalf("an approved write reads %q approved=%v reason=%q", st.Verdict, st.Approved, st.Reason)
	}
	// Approval never overrides a block.
	ro := newWorld(t, domain.ModeReadOnly)
	r.Approved = true
	if _, err := ro.svc.Run(context.Background(), r); errs.CodeOf(err) != errs.ReadonlyBlocked {
		t.Fatalf("approval overrode a block: %v", err)
	}
}

func TestDryRunNeverTouchesTheDatabase(t *testing.T) {
	w := newWorld(t, domain.ModeAsk)
	r := req("SELECT n; INSERT INTO t")
	r.DryRun = true
	res, err := w.svc.Run(context.Background(), r)
	if err != nil || !res.DryRun || len(res.Statements) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if res.Statements[1].Verdict != guard.NeedsApproval || res.Statements[0].Executed {
		t.Fatalf("%+v", res.Statements)
	}
	if len(w.drv.Opened()) != 0 || len(w.hist.Entries) != 0 {
		t.Fatal("a dry run must open nothing and log nothing")
	}
}

func TestServerSideReadOnlyIsTheSecondLayer(t *testing.T) {
	// The guard thinks this is a read; the server refuses it because the session is read-only.
	w := newWorld(t, domain.ModeReadOnly)
	w.drv.Results["SELECT sneaky()"] = testkit.Result{WritesData: true}
	_, err := w.svc.Run(context.Background(), req("SELECT sneaky()"))
	if errs.CodeOf(err) != errs.ReadonlyBlocked {
		t.Fatalf("%v", err)
	}
	if w.hist.Entries[0].Status != "failed" {
		t.Fatalf("history %+v", w.hist.Entries)
	}
	if got := w.drv.Opened(); len(got) != 1 || !got[0].ReadOnly {
		t.Fatalf("session must be opened read-only: %+v", got)
	}
}

func TestFailureKeepsEarlierResults(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	res, err := w.svc.Run(context.Background(), req("SELECT n; SELECT boom; SELECT n"))
	if errs.CodeOf(err) != errs.DatabaseError {
		t.Fatalf("%v", err)
	}
	if len(res.Statements) != 3 || res.Statements[0].RowCount != 5 || !res.Statements[1].Executed || res.Statements[2].Executed {
		t.Fatalf("%+v", res.Statements)
	}
	if len(w.hist.Entries) != 2 || w.hist.Entries[1].Status != "failed" || w.hist.Entries[1].ErrorMessage != "division by zero" {
		t.Fatalf("history %+v", w.hist.Entries)
	}
}

func TestTimeoutAndCancelAreLoggedAsCancelled(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	r := req("SELECT slow")
	r.Timeout = 20 * time.Millisecond
	if _, err := w.svc.Run(context.Background(), r); errs.CodeOf(err) != errs.Timeout {
		t.Fatalf("timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := w.svc.Run(ctx, req("SELECT slow")); errs.CodeOf(err) != errs.Cancelled {
		t.Fatalf("cancel: %v", err)
	}
	if len(w.hist.Entries) != 2 {
		t.Fatalf("a cancelled run must still reach the history: %+v", w.hist.Entries)
	}
}

func TestLongValuesAreCounted(t *testing.T) {
	// The fake does not truncate; mark the cell as the real driver would.
	w := newWorld(t, domain.ModeReadOnly)
	cell := domain.Text("x")
	cell.Truncated = true
	w.drv.Results["SELECT cut"] = testkit.Result{Rows: []domain.Row{{cell}, {cell}}}
	res, err := w.svc.Run(context.Background(), req("SELECT cut"))
	if err != nil || res.Statements[0].TruncatedCells != 2 {
		t.Fatalf("%+v %v", res.Statements[0], err)
	}
}

func TestHistoryFailureBecomesAWarning(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	w.hist.FailAdd = errs.New(errs.Internal, "disk full")
	res, err := w.svc.Run(context.Background(), req("SELECT n"))
	if err != nil {
		t.Fatalf("a history failure must not fail the query: %v", err)
	}
	if len(res.Warnings) != 1 || res.Statements[0].RowCount != 5 {
		t.Fatalf("%+v", res)
	}
}

func TestAgentsGetOneStatementAndTheirPolicy(t *testing.T) {
	w := newWorld(t, domain.ModeFull)
	agent := guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}
	if _, err := w.svc.Run(context.Background(), query.RunRequest{Connection: "db", SQL: "SELECT n", Caller: agent}); err != nil {
		t.Fatal(err)
	}
	_, err := w.svc.Run(context.Background(), query.RunRequest{Connection: "db", SQL: "INSERT INTO t", Caller: agent})
	if errs.CodeOf(err) != errs.PermissionDenied {
		t.Fatalf("%v", err)
	}
	if w.hist.Entries[0].Kind != "agent" || w.hist.Entries[0].Caller != "agent" {
		t.Fatalf("history %+v", w.hist.Entries[0])
	}
}

func TestSchemaAndDatabaseReachTheDriver(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	r := req("SELECT n")
	r.Database, r.Schema = "other", "sales"
	if _, err := w.svc.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := w.drv.Opened(); got[0].Database != "other" || got[0].Schema != "sales" {
		t.Fatalf("%+v", got)
	}
}

func TestHistoryListing(t *testing.T) {
	w := newWorld(t, domain.ModeReadOnly)
	_, _ = w.svc.Run(context.Background(), req("SELECT n"))
	_, _ = w.svc.Run(context.Background(), req("SELECT none"))
	got, err := w.svc.History(context.Background(), "db", 10)
	if err != nil || len(got) != 2 || got[0].SQL != "SELECT none" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := w.svc.History(context.Background(), "ghost", 10); errs.CodeOf(err) != errs.NotFound {
		t.Fatal(err)
	}
	if _, err := w.svc.History(context.Background(), "", 5000); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatal(err)
	}
}
