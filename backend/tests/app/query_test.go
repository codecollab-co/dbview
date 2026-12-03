package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func TestExecuteSmallResultEventsAndPages(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	st := a.subscribe()
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT id, name, big FROM person ORDER BY id"})
	if len(ex) != 1 || ex[0].Status != app.StatusQueued || ex[0].StatementIndex != 1 || ex[0].Mode != "streamed" || ex[0].PageSize != 200 {
		t.Fatalf("executions: %+v", ex)
	}
	id := string(ex[0].ExecutionID)
	st.waitTerminal(id, 10*time.Second)

	want := []string{app.EventQueryStarted, app.EventQueryColumns, app.EventQueryRows, app.EventQueryDone}
	if got := st.forExecution(id); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("event order = %v, want %v", got, want)
	}
	var cols colsEvent
	var rows rowsEvent
	var done app.QueryDoneEvent
	for _, e := range st.all() {
		switch e.Name {
		case app.EventQueryColumns:
			e.into(t, &cols)
		case app.EventQueryDone:
			e.into(t, &done)
		}
	}
	var raw struct {
		Rows [][]any `json:"rows"`
	}
	for _, e := range st.all() {
		if e.Name == app.EventQueryRows {
			e.into(t, &rows)
			_ = json.Unmarshal(e.Data, &raw)
		}
	}
	if len(cols.Columns) != 3 || cols.Columns[0].Name != "id" {
		t.Fatalf("columns: %+v", cols.Columns)
	}
	if rows.FirstRow != 0 || len(raw.Rows) != 3 || rows.HasMore || rows.Truncated == nil {
		t.Fatalf("first page: %+v", rows)
	}
	// Integers beyond 2^53 arrive as strings, NULL as null.
	if raw.Rows[0][2] != "9007199254740993" || raw.Rows[1][2] != nil || raw.Rows[0][1] != "ada" {
		t.Fatalf("cells: %v", raw.Rows)
	}
	if done.RowCount == nil || *done.RowCount != 3 || done.HasMore {
		t.Fatalf("done: %+v", done)
	}

	info := a.getExec(ex[0].ExecutionID)
	if info.Status != app.StatusDone || info.RowCount == nil || *info.RowCount != 3 || info.DurationMs == nil || len(info.Columns) != 3 {
		t.Fatalf("GetExecution: %+v", info)
	}
	var p pageT
	a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 1, Count: 10}, &p)
	if p.FirstRow != 1 || len(p.Rows) != 2 || p.HasMore {
		t.Fatalf("page: %+v", p)
	}
	a.wantCode("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 0, Count: 0}, errs.InvalidArgument)
	a.wantCode("QueryService.GetPage", api.GetPageRequest{ExecutionID: ex[0].ExecutionID, Page: 1}, errs.NotSupported)

	// A statement without columns reports rowsAffected and never sends rows.
	ins := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "INSERT INTO person VALUES (9,'zed',1)"})
	st.waitTerminal(string(ins[0].ExecutionID), 10*time.Second)
	if names := st.forExecution(string(ins[0].ExecutionID)); strings.Join(names, ",") != "query.started,query.done" {
		t.Fatalf("DML events: %v", names)
	}
	if info := a.getExec(ins[0].ExecutionID); info.RowsAffected == nil || *info.RowsAffected != 1 || info.RowCount != nil {
		t.Fatalf("DML info: %+v", info)
	}

	// Closing frees the execution.
	a.must("QueryService.CloseExecution", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
	a.must("QueryService.CloseExecution", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
	a.wantCode("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, errs.NotFound)
}

func TestScriptStopsAtFailureAndContinues(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	st := a.subscribe()
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT 1; SELECT * FROM no_such_table; SELECT 3"})
	if len(ex) != 3 || ex[2].StatementCount != 3 {
		t.Fatalf("executions: %+v", ex)
	}
	for _, e := range ex {
		st.waitTerminal(string(e.ExecutionID), 10*time.Second)
	}
	got := []execInfo{a.getExec(ex[0].ExecutionID), a.getExec(ex[1].ExecutionID), a.getExec(ex[2].ExecutionID)}
	if got[0].Status != app.StatusDone || got[1].Status != app.StatusFailed || got[2].Status != app.StatusCancelled {
		t.Fatalf("statuses: %s %s %s", got[0].Status, got[1].Status, got[2].Status)
	}
	if got[1].Error == nil || got[1].Error.Code == "" || got[2].Error == nil || got[2].Error.Code != errs.Cancelled || !strings.Contains(got[2].Error.Detail, "skipped: statement 2 failed") {
		t.Fatalf("errors: %+v / %+v", got[1].Error, got[2].Error)
	}
	// Event order across the script: statement 1 ends before statement 2 starts.
	order := []string{}
	for _, e := range st.all() {
		if e.Name == app.EventQueryStarted || e.Name == app.EventQueryDone || e.Name == app.EventQueryFailed {
			var h struct{ ExecutionID string }
			e.into(t, &h)
			order = append(order, e.Name+":"+h.ExecutionID[len(h.ExecutionID)-4:])
		}
	}
	short := func(i int) string { id := string(ex[i].ExecutionID); return id[len(id)-4:] }
	wantOrder := fmt.Sprintf("query.started:%s,query.done:%s,query.started:%s,query.failed:%s,query.failed:%s", short(0), short(0), short(1), short(1), short(2))
	if strings.Join(order, ",") != wantOrder {
		t.Fatalf("order\n got %v\nwant %s", order, wantOrder)
	}

	ex = a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT * FROM nope; SELECT 3", ContinueOnError: true})
	if a.waitDone(ex[0].ExecutionID).Status != app.StatusFailed || a.waitDone(ex[1].ExecutionID).Status != app.StatusDone {
		t.Fatal("continueOnError did not run the second statement")
	}
}

func TestGuardModes(t *testing.T) {
	a := start(t, "")
	_, ro := sqliteConn(t, a, "read-only")
	e := a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ro.SessionID, SQL: "DELETE FROM person"}, errs.ReadonlyBlocked)
	if e.Risk == "" || e.NextAction != "change_mode" {
		t.Fatalf("blocked error lacks risk or next action: %+v", e)
	}
	if rows := a.runOne(t, ro.SessionID, "SELECT count(*) FROM person"); rows[0][0] != float64(3) {
		t.Fatalf("read in read-only mode: %v", rows)
	}

	_, ask := sqliteConn(t, a, "ask")
	n := a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ask.SessionID, SQL: "DELETE FROM person WHERE id = 3"}, errs.NeedsApproval)
	if n.NextAction != "confirm" {
		t.Fatalf("next action %q", n.NextAction)
	}
	ex := a.execute(api.ExecuteRequest{SessionID: ask.SessionID, SQL: "DELETE FROM person WHERE id = 3", Approved: true})
	if info := a.waitDone(ex[0].ExecutionID); info.Status != app.StatusDone || info.RowsAffected == nil || *info.RowsAffected != 1 {
		t.Fatalf("approved write: %+v", info)
	}

	var h api.ListHistoryResponse
	a.must("QueryService.ListHistory", api.ListHistoryRequest{}, &h)
	seen := map[string]bool{}
	for _, it := range h.Items {
		seen[it.Status] = true
		if it.Caller != "ui" {
			t.Fatalf("caller %q", it.Caller)
		}
	}
	if !seen["ok"] || !seen["blocked"] {
		t.Fatalf("history statuses: %v", seen)
	}
	a.wantCode("QueryService.ListHistory", api.ListHistoryRequest{Limit: 5000}, errs.InvalidArgument)
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ask.SessionID, SQL: "   "}, errs.InvalidArgument)
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: ask.SessionID, SQL: "select 1", Mode: "weird"}, errs.InvalidArgument)
}

func TestPagedMode(t *testing.T) {
	a := start(t, "")
	_, s := sqliteConn(t, a, "full")
	a.runOne(t, s.SessionID, "CREATE TABLE nums AS WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 25) SELECT i FROM n")
	st := a.subscribe()
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT i FROM nums ORDER BY i", Mode: "paged", PageSize: 10})
	st.waitTerminal(string(ex[0].ExecutionID), 10*time.Second)
	var first rowsEvent
	for _, e := range st.all() {
		if e.Name == app.EventQueryRows {
			e.into(t, &first)
		}
	}
	if len(first.Rows) != 10 || !first.HasMore {
		t.Fatalf("page 1 event: %d rows hasMore=%v", len(first.Rows), first.HasMore)
	}
	if info := a.getExec(ex[0].ExecutionID); info.Status != app.StatusDone || !info.HasMore || info.Mode != "paged" {
		t.Fatalf("paged info: %+v", info)
	}
	for page, want := range map[int]struct {
		n    int
		more bool
		from int
	}{1: {10, true, 0}, 2: {10, true, 10}, 3: {5, false, 20}} {
		var p pageT
		a.must("QueryService.GetPage", api.GetPageRequest{ExecutionID: ex[0].ExecutionID, Page: page}, &p)
		if len(p.Rows) != want.n || p.HasMore != want.more || p.FirstRow != want.from || p.Page == nil || *p.Page != page {
			t.Fatalf("page %d: %d rows more=%v first=%d", page, len(p.Rows), p.HasMore, p.FirstRow)
		}
	}
	a.wantCode("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 0, Count: 5}, errs.NotSupported)
	a.wantCode("QueryService.GetPage", api.GetPageRequest{ExecutionID: ex[0].ExecutionID, Page: 0}, errs.InvalidArgument)
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT 1; SELECT 2", Mode: "paged"}, errs.InvalidArgument)
}

const hugeSelect = "SELECT generate_series(1, 200000000)"

// Back-pressure: nobody asked for more than a page, so the server must stop reading near the page.
func TestBackPressureCursorToEvents(t *testing.T) {
	cfg, pw := pgConn(t, "pg-bp")
	a := start(t, "", withArgs("-prefetch", "1000"))
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	st := a.subscribe()
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: hugeSelect, PageSize: 100})
	id := string(ex[0].ExecutionID)
	st.waitFor(15*time.Second, "first page", func(e event) bool { return e.Name == app.EventQueryRows })
	time.Sleep(1500 * time.Millisecond) // a slow consumer: nothing is requested
	info := a.getExec(ex[0].ExecutionID)
	if info.Status != app.StatusStreaming || !info.HasMore {
		t.Fatalf("status %s hasMore %v", info.Status, info.HasMore)
	}
	// page (100) + prefetch (1000) + at most one read chunk (500)
	if info.RowsBuffered < 100 || info.RowsBuffered > 1600 {
		t.Fatalf("an idle consumer must not make the server read ahead: buffered %d rows", info.RowsBuffered)
	}
	if got := st.forExecution(id); got[len(got)-1] == app.EventQueryDone {
		t.Fatalf("a billion-row result finished by itself: %v", got)
	}

	// Asking for a window deeper in makes the server read that far, and the values are right.
	var p pageT
	a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 4000, Count: 50}, &p)
	if p.FirstRow != 4000 || len(p.Rows) != 50 || !p.HasMore || fmt.Sprint(p.Rows[0][0]) != "4001" || fmt.Sprint(p.Rows[49][0]) != "4050" {
		t.Fatalf("window: first=%d n=%d %v", p.FirstRow, len(p.Rows), p.Rows[0])
	}
	time.Sleep(500 * time.Millisecond)
	info = a.getExec(ex[0].ExecutionID)
	if info.RowsBuffered < 4050 || info.RowsBuffered > 4050+1000+500 {
		t.Fatalf("buffered %d after asking for row 4050", info.RowsBuffered)
	}
	// Progress events came, rate limited.
	prog := 0
	for _, e := range st.all() {
		if e.Name == app.EventQueryProgress {
			prog++
		}
	}
	if prog == 0 || prog > 60 {
		t.Fatalf("%d progress events", prog)
	}
	a.must("QueryService.CloseExecution", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
	if rows := a.runOne(t, s.SessionID, "SELECT 1"); len(rows) != 1 {
		t.Fatal("the session is not free after CloseExecution")
	}
}

func TestCancelMidStream(t *testing.T) {
	cfg, pw := pgConn(t, "pg-cancel")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	st := a.subscribe()

	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: hugeSelect})
	id := string(ex[0].ExecutionID)
	st.waitFor(15*time.Second, "rows", func(e event) bool { return e.Name == app.EventQueryRows })
	var p pageT
	go a.call("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 50_000_000, Count: 10}, &p) // a pending fetch must not outlive the cancel
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	a.must("QueryService.Cancel", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
	end := st.waitTerminal(id, 5*time.Second)
	if end.Name != app.EventQueryFailed {
		t.Fatalf("cancel ended with %s", end.Name)
	}
	var f app.QueryFailedEvent
	end.into(t, &f)
	if f.Error.Code != errs.Cancelled {
		t.Fatalf("code %s", f.Error.Code)
	}
	if d := time.Since(began); d > 3*time.Second {
		t.Fatalf("cancel took %s", d)
	}
	if info := a.getExec(ex[0].ExecutionID); info.Status != app.StatusCancelled || info.Error == nil || info.Error.Code != errs.Cancelled {
		t.Fatalf("info after cancel: %+v", info)
	}
	a.must("QueryService.Cancel", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil) // idempotent
	// The same session works again, and the cancelled statement is in the history.
	if rows := a.runOne(t, s.SessionID, "SELECT 42"); fmt.Sprint(rows[0][0]) != "42" {
		t.Fatalf("after cancel: %v", rows)
	}
	var h api.ListHistoryResponse
	a.must("QueryService.ListHistory", api.ListHistoryRequest{ConnectionID: v.ID}, &h)
	cancelled := false
	for _, it := range h.Items {
		cancelled = cancelled || it.Status == "cancelled"
	}
	if !cancelled {
		t.Fatalf("no cancelled entry in history: %+v", h.Items)
	}

	// Cancelling a queued statement skips it.
	ex = a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT pg_sleep(30); SELECT 2"})
	a.must("QueryService.Cancel", api.ExecutionRequest{ExecutionID: ex[1].ExecutionID}, nil)
	a.must("QueryService.Cancel", api.ExecutionRequest{ExecutionID: ex[0].ExecutionID}, nil)
	if a.waitDone(ex[0].ExecutionID).Status != app.StatusCancelled || a.waitDone(ex[1].ExecutionID).Status != app.StatusCancelled {
		t.Fatal("cancel of a script did not end both statements")
	}
}

// Dropping the HTTP request cancels a waiting FetchPage (the Go ctx is cancelled).
func TestAbortedFetchReleasesTheCall(t *testing.T) {
	cfg, pw := pgConn(t, "pg-abort")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT pg_sleep(3)"})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	e := a.callCtx(ctx, "QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 0, Count: 10}, nil)
	if e == nil || e.Code != errs.Cancelled {
		t.Fatalf("aborted call: %+v", e)
	}
	a.waitDone(ex[0].ExecutionID)
}

// Concurrent tabs: several sessions stream at once, each page is its own data.
func TestConcurrentTabs(t *testing.T) {
	cfg, pw := pgConn(t, "pg-tabs")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	const tabs = 4
	var wg sync.WaitGroup
	errc := make(chan error, tabs)
	for i := range tabs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var s app.SessionInfo
			if e := a.call("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s); e != nil {
				errc <- fmt.Errorf("tab %d: open: %s", i, e.Message)
				return
			}
			var r executeResp
			// Each tab counts from a different base, so a mix-up between tabs shows.
			sql := fmt.Sprintf("SELECT %d + generate_series(1, 100000000)", i*1_000_000_000) // in the select list, so it streams
			if e := a.call("QueryService.Execute", api.ExecuteRequest{SessionID: s.SessionID, SQL: sql, PageSize: 100}, &r); e != nil {
				errc <- fmt.Errorf("tab %d: execute: %s", i, e.Message)
				return
			}
			for _, from := range []int{0, 3000, 100, 12_000} {
				var p pageT
				if e := a.call("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: r.Executions[0].ExecutionID, From: from, Count: 20}, &p); e != nil {
					errc <- fmt.Errorf("tab %d: fetch %d: %s", i, from, e.Message)
					return
				}
				// Rows are JSON numbers, or strings beyond 2^53; Sprint of a float64 can use e-notation, so compare via json.
				raw, _ := json.Marshal(p.Rows[0][0])
				if want := fmt.Sprint(i*1_000_000_000 + from + 1); strings.Trim(string(raw), `"`) != want {
					errc <- fmt.Errorf("tab %d from %d: first value %s, want %s", i, from, raw, want)
					return
				}
			}
			if e := a.call("ConnectionService.CloseSession", api.SessionRequest{SessionID: s.SessionID}, nil); e != nil {
				errc <- fmt.Errorf("tab %d: close: %s", i, e.Message)
			}
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		t.Error(err)
	}
}

// A new Execute replaces what the session was doing, and CloseSession releases a streaming cursor.
func TestSupersedeAndCloseSessionWithOpenCursor(t *testing.T) {
	cfg, pw := pgConn(t, "pg-supersede")
	a := start(t, "")
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)

	first := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: hugeSelect})
	a.waitRows(first[0].ExecutionID)
	second := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT 7"})
	if a.waitDone(second[0].ExecutionID).Status != app.StatusDone {
		t.Fatal("the replacing statement did not finish")
	}
	old := a.getExec(first[0].ExecutionID)
	if old.Status != app.StatusDone || !old.HasMore || old.RowsBuffered == 0 {
		t.Fatalf("a replaced result keeps what it read and says more existed: %+v", old)
	}
	var p pageT
	a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: first[0].ExecutionID, From: 0, Count: 5}, &p)
	if len(p.Rows) != 5 || !p.HasMore {
		t.Fatalf("old result unreadable: %+v", p)
	}

	third := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: hugeSelect})
	a.waitRows(third[0].ExecutionID)
	began := time.Now()
	a.must("ConnectionService.CloseSession", api.SessionRequest{SessionID: s.SessionID}, nil)
	if time.Since(began) > 3*time.Second {
		t.Fatalf("CloseSession took %s", time.Since(began))
	}
	a.wantCode("QueryService.GetExecution", api.ExecutionRequest{ExecutionID: third[0].ExecutionID}, errs.NotFound)
	a.wantCode("QueryService.Execute", api.ExecuteRequest{SessionID: s.SessionID, SQL: "SELECT 1"}, errs.SessionClosed)
}

func TestForwardOnlyAndIdleTimeout(t *testing.T) {
	cfg, pw := pgConn(t, "pg-limits")
	a := start(t, "", withArgs("-prefetch", "300", "-max-buffered", "1000", "-idle-timeout", "1500ms"))
	v := saveConn(t, a, cfg, pw)
	var s app.SessionInfo
	a.must("ConnectionService.OpenSession", api.OpenSessionRequest{ConnectionID: v.ID}, &s)
	ex := a.execute(api.ExecuteRequest{SessionID: s.SessionID, SQL: hugeSelect, PageSize: 100})
	a.waitRows(ex[0].ExecutionID)
	var p pageT
	for from := 0; from < 6000; from += 500 { // scroll forward in steps
		a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: from, Count: 500}, &p)
	}
	info := a.getExec(ex[0].ExecutionID)
	if !info.ForwardOnly || info.FirstAvailableRow == 0 || info.RowsBuffered < 6000 {
		t.Fatalf("expected a forward-only window: %+v", info)
	}
	a.wantCode("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: 0, Count: 10}, errs.NotSupported)
	// Memory stays bounded: no more than max-buffered + one chunk are held.
	if held := info.RowsBuffered - info.FirstAvailableRow; held > 1000+500 {
		t.Fatalf("holding %d rows", held)
	}

	// Nobody asks any more: the cursor is closed after the idle time, buffered rows stay readable.
	// Poll instead of one fixed sleep: the timer fires late on a loaded 2-core CI runner.
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if info = a.getExec(ex[0].ExecutionID); info.Status != app.StatusStreaming {
			break
		}
	}
	if info.Status != app.StatusFailed || info.Error == nil || info.Error.Code != errs.Timeout {
		t.Fatalf("idle cursor: %+v", info)
	}
	a.must("QueryService.FetchPage", api.FetchPageRequest{ExecutionID: ex[0].ExecutionID, From: info.FirstAvailableRow, Count: 10}, &p)
	if len(p.Rows) != 10 {
		t.Fatal("rows read before the timeout must stay readable")
	}
	if rows := a.runOne(t, s.SessionID, "SELECT 1"); len(rows) != 1 {
		t.Fatal("session not free after the idle close")
	}
}
