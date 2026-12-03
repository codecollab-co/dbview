package app

import (
	"context"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/driver"
)

// Execution is one statement and its result. The runner goroutine writes it; calls from the UI read it.
// Memory stays bounded: the runner reads ahead of the highest row the UI asked for by Limits.Prefetch
// rows only, and keeps at most Limits.MaxBuffered rows.
type Execution struct {
	m         *Executions
	sess      *Session
	sessionID domain.SessionID
	conn      domain.Connection
	// immutable
	id       domain.ExecutionID
	index    int
	count    int
	sql      string
	kind     guard.Kind
	mode     string
	pageSize int
	lazy     bool // the cursor stays open and is read on demand (last statement of a streamed script)
	finished chan struct{}

	mu           sync.Mutex
	notify       chan struct{} // closed and replaced on every change
	status       string
	cols         []domain.Column
	base         int // absolute row number of buf[0]
	buf          []domain.Row
	want         int // highest row (exclusive) the UI asked for, at least one page
	moreBeyond   bool
	forwardOnly  bool
	rowsAffected *int64
	started      time.Time
	active       time.Duration // time the server spent on the statement: Query and every Next, not the time a cursor sat open
	fill         query.SourceFiller
	duration     time.Duration
	failure      *ErrorBody
	reason       string
	cancel       context.CancelFunc
	idle         *time.Timer
	firstSent    bool
	lastProgress time.Time
	lastSentRows int
}

func (e *Execution) broadcastLocked() {
	close(e.notify)
	e.notify = make(chan struct{})
}

func (e *Execution) terminalLocked() bool {
	return e.status == StatusDone || e.status == StatusFailed || e.status == StatusCancelled
}

func (e *Execution) totalLocked() int { return e.base + len(e.buf) }

// Info returns a snapshot.
func (e *Execution) Info() ExecutionInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := ExecutionInfo{
		ExecutionID: e.id, SessionID: e.sessionID, StatementIndex: e.index, StatementCount: e.count,
		SQL: e.sql, Kind: e.kind.String(), Mode: e.mode, PageSize: e.pageSize, Status: e.status,
		Columns: e.cols, RowsBuffered: e.totalLocked(), ForwardOnly: e.forwardOnly, FirstAvailableRow: e.base,
		HasMore: !e.terminalLocked() && e.status != StatusQueued || e.moreBeyond, Error: e.failure,
	}
	if info.Columns == nil {
		info.Columns = []domain.Column{}
	}
	if e.status == StatusDone {
		n := e.totalLocked()
		if len(e.cols) > 0 {
			info.RowCount = &n
		}
		info.RowsAffected = e.rowsAffected
		ms := e.duration.Milliseconds()
		info.DurationMs = &ms
	}
	return info
}

func (e *Execution) publish(ev interface{ EventName() string }) { e.m.bus.Publish(ev) }

// skip ends a statement that never ran.
func (e *Execution) skip(detail string) {
	e.mu.Lock()
	if e.status != StatusQueued {
		e.mu.Unlock()
		return
	}
	body := ToErrorBody(errs.New(errs.Cancelled, "The statement did not run.").WithDetail(detail), "")
	e.status, e.failure = StatusCancelled, &body
	e.broadcastLocked()
	close(e.finished)
	e.mu.Unlock()
	e.publish(QueryFailedEvent{ExecutionID: e.id, Error: body})
}

// cancelNow is the user's Cancel: a queued statement is skipped, a running one is stopped on the server.
func (e *Execution) cancelNow() {
	e.mu.Lock()
	queued := e.status == StatusQueued
	if !queued && !e.terminalLocked() {
		if e.reason == "" {
			e.reason = reasonCancel
		}
		if e.cancel != nil {
			e.cancel()
		}
	}
	e.mu.Unlock()
	if queued {
		e.skip("cancelled before it started")
	}
}

// release stops the statement without reporting an error and waits until its cursor is closed.
func (e *Execution) release() {
	e.mu.Lock()
	switch {
	case e.terminalLocked():
		e.mu.Unlock()
		return
	case e.status == StatusQueued:
		e.mu.Unlock()
		e.skip("skipped: the result was closed")
		return
	}
	if e.reason == "" {
		e.reason = reasonRelease
	}
	if e.cancel != nil {
		e.cancel()
	}
	e.mu.Unlock()
	<-e.finished
}

func (e *Execution) armIdleLocked() {
	if e.idle != nil {
		e.idle.Reset(e.m.lim.IdleTimeout)
		return
	}
	e.idle = time.AfterFunc(e.m.lim.IdleTimeout, func() {
		e.mu.Lock()
		if e.status == StatusStreaming && e.reason == "" {
			e.reason = reasonIdle
			e.cancel()
		}
		e.mu.Unlock()
	})
}

// run executes the statement. It returns an error when the statement failed or was cancelled.
func (e *Execution) run(ctx context.Context) error {
	e.mu.Lock()
	if e.status != StatusQueued {
		e.mu.Unlock()
		return errs.New(errs.Cancelled, "The statement was cancelled before it started.")
	}
	ectx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.cancel, e.status, e.started = cancel, StatusRunning, e.m.now()
	e.broadcastLocked()
	e.mu.Unlock()
	e.publish(QueryStartedEvent{ExecutionID: e.id, SessionID: e.sessionID, StatementIndex: e.index, SQL: e.sql, Kind: e.kind.String()})

	drv := e.sess.driverSession()
	sqlText := e.sql
	if e.mode == "paged" {
		sqlText = drv.(driver.Pager).WrapPage(e.sql, e.pageSize+1, 0) // checked in Execute
	}
	if d, err := e.m.conns.Dialect(e.conn); err == nil {
		e.fill = query.Sources(ectx, drv.Meta(), d, e.sql) // while the session is free
	}
	t0 := e.m.now()
	cur, err := drv.Query(ectx, driver.Statement{SQL: sqlText})
	e.addActive(e.m.now().Sub(t0))
	if err != nil {
		return e.conclude(ectx, nil, false, err)
	}
	exhausted, err := e.read(ectx, cur)
	if exhausted && err == nil {
		if n, ok := cur.RowsAffected(); ok {
			e.mu.Lock()
			e.rowsAffected = &n
			e.mu.Unlock()
		}
	}
	_ = cur.Close()
	return e.conclude(ectx, cur, exhausted, err)
}

// cap returns the row count at which a non-lazy statement stops reading, or 0 for a lazy one.
func (e *Execution) capRows() int {
	switch {
	case e.lazy:
		return 0
	case e.mode == "paged":
		return e.pageSize
	}
	return e.m.lim.ScriptRows
}

func (e *Execution) addActive(d time.Duration) {
	e.mu.Lock()
	e.active += d
	e.mu.Unlock()
}

func (e *Execution) read(ctx context.Context, cur driver.Cursor) (exhausted bool, err error) {
	cols := cur.Columns()
	if e.fill != nil && len(cols) > 0 {
		cols = e.fill(cols)
	}
	e.mu.Lock()
	e.cols = cols
	e.broadcastLocked()
	e.mu.Unlock()
	if len(cols) > 0 {
		e.publish(QueryColumnsEvent{ExecutionID: e.id, Columns: cols})
	}
	capRows := e.capRows()
	for {
		e.mu.Lock()
		for {
			if ctx.Err() != nil {
				e.mu.Unlock()
				return false, ctx.Err()
			}
			target := capRows + 1
			if e.lazy {
				target = e.want + e.m.lim.Prefetch
			}
			if e.totalLocked() < target {
				break
			}
			if !e.lazy { // read one row past the cap to know that more exist
				e.mu.Unlock()
				return false, nil
			}
			e.armIdleLocked()
			ch := e.notify
			e.mu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
			}
			e.mu.Lock()
		}
		need := chunkRows
		if capRows > 0 {
			need = min(need, capRows+1-e.totalLocked())
		}
		e.mu.Unlock()

		t0 := e.m.now()
		rows, done, err := cur.Next(need)
		e.addActive(e.m.now().Sub(t0))
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			return false, err
		}

		e.mu.Lock()
		e.buf = append(e.buf, rows...)
		if len(e.buf) > e.m.lim.MaxBuffered+chunkRows {
			drop := len(e.buf) - e.m.lim.MaxBuffered
			e.buf = append([]domain.Row(nil), e.buf[drop:]...)
			e.base += drop
			e.forwardOnly = true
		}
		first, progress := e.eventsLocked(done)
		e.broadcastLocked()
		e.mu.Unlock()
		if first != nil {
			e.publish(*first)
		}
		if progress != nil {
			e.publish(*progress)
		}
		if done {
			return true, nil
		}
	}
}

// eventsLocked decides which events follow a read: the first page once, then rate-limited progress.
func (e *Execution) eventsLocked(exhausted bool) (*QueryRowsEvent, *QueryProgressEvent) {
	total := e.totalLocked()
	if !e.firstSent {
		if len(e.cols) == 0 || (total < e.pageSize && !exhausted) {
			return nil, nil
		}
		n := min(e.pageSize, len(e.buf))
		e.firstSent, e.lastProgress, e.lastSentRows = true, e.m.now(), n
		if e.lazy && !exhausted {
			e.status = StatusStreaming
		}
		rows := append([]domain.Row{}, e.buf[:n]...)
		return &QueryRowsEvent{ExecutionID: e.id, FirstRow: 0, Rows: rows, Truncated: truncatedIn(rows, 0),
			HasMore: total > n || !exhausted}, nil
	}
	if exhausted || total == e.lastSentRows || e.m.now().Sub(e.lastProgress) < e.m.lim.ProgressEvery {
		return nil, nil
	}
	e.lastProgress, e.lastSentRows = e.m.now(), total
	return nil, &QueryProgressEvent{ExecutionID: e.id, RowsBuffered: total, HasMore: true}
}

func truncatedIn(rows []domain.Row, first int) []TruncatedCell {
	out := []TruncatedCell{}
	for i, r := range rows {
		for j, c := range r {
			if c.Truncated {
				out = append(out, TruncatedCell{Row: first + i, Col: j, Size: c.Size})
			}
		}
	}
	return out
}

// conclude sets the final state, sends the closing event and writes the history.
func (e *Execution) conclude(ctx context.Context, cur driver.Cursor, exhausted bool, runErr error) error {
	e.sess.observe(e.sql, runErr) // manual-transaction bookkeeping (txn.go), before anyone can see the statement as finished
	e.mu.Lock()
	if e.idle != nil {
		e.idle.Stop()
	}
	if cap := e.capRows(); cap > 0 && len(e.buf) > cap { // the extra row only proved that more exist
		e.buf, e.moreBeyond = e.buf[:cap], true
	}
	e.duration = e.active // the statement's own time: a cursor left open for scrolling is not part of it
	var failure error
	status := StatusDone
	switch {
	case runErr != nil && ctx.Err() != nil:
		switch e.reason {
		case reasonCancel:
			status, failure = StatusCancelled, errs.New(errs.Cancelled, "The statement was cancelled.")
		case reasonIdle:
			status, failure = StatusFailed, errs.New(errs.Timeout, "The result was closed because nobody scrolled it for a while.").
				WithHint("Run the statement again.")
			e.moreBeyond = true
		default: // released: the user moved on; what was read stays available
			e.moreBeyond = true
		}
	case runErr != nil:
		status, failure = StatusFailed, runErr
	default:
		if !exhausted && e.capRows() == 0 {
			e.moreBeyond = true
		}
	}
	e.status = status
	var body *ErrorBody
	if failure != nil {
		b := ToErrorBody(failure, "")
		body = &b
		e.failure = body
	}
	total := e.totalLocked()
	hasCols := len(e.cols) > 0
	done := QueryDoneEvent{ExecutionID: e.id, RowsAffected: e.rowsAffected, DurationMs: e.duration.Milliseconds(),
		HasMore: e.moreBeyond, ForwardOnly: e.forwardOnly}
	if hasCols {
		done.RowCount = &total
	}
	e.broadcastLocked()
	close(e.finished)
	e.mu.Unlock()

	hist, rows := "ok", (*int64)(nil)
	switch status {
	case StatusCancelled:
		hist = "cancelled"
	case StatusFailed:
		hist = "failed"
	default:
		if hasCols {
			n := int64(total)
			rows = &n
		} else if done.RowsAffected != nil {
			rows = done.RowsAffected
		}
	}
	e.m.record(e.conn, e.sess.Info(), e.sql, e.kind, hist, e.duration, rows, failure)
	if body != nil {
		e.publish(QueryFailedEvent{ExecutionID: e.id, Error: *body})
		return failure
	}
	e.publish(done)
	return nil
}

// Fetch returns rows [from, from+count) of a streamed result, asking the runner to read that far.
func (e *Execution) Fetch(ctx context.Context, from, count int) (Page, error) {
	if from < 0 || count < 1 || count > maxPageRows {
		return Page{}, errs.Newf(errs.InvalidArgument, "Ask for 1 to %d rows from row 0 on.", maxPageRows).WithDetail("field: count")
	}
	if e.mode == "paged" {
		return Page{}, errs.New(errs.NotSupported, "This result is paged.").WithHint("Use GetPage.")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.idle != nil && e.status == StatusStreaming {
		e.idle.Reset(e.m.lim.IdleTimeout)
	}
	if e.lazy && !e.terminalLocked() && from+count > e.want {
		e.want = from + count
		e.broadcastLocked()
	}
	for {
		if from < e.base {
			return Page{}, errs.New(errs.NotSupported, "Those rows were dropped to save memory.").
				WithHint("This result is forward-only; run the query again to go back.")
		}
		if e.totalLocked() >= from+count || e.terminalLocked() {
			break
		}
		ch := e.notify
		e.mu.Unlock()
		select {
		case <-ch:
			e.mu.Lock()
		case <-ctx.Done():
			e.mu.Lock()
			return Page{}, ctx.Err()
		}
	}
	have := e.totalLocked()
	if from >= have && e.failure != nil && e.status != StatusDone {
		return Page{}, &errs.Error{Code: e.failure.Code, Message: e.failure.Message, Detail: e.failure.Detail, Hint: e.failure.Hint}
	}
	end := min(from+count, have)
	rows := []domain.Row{}
	if from < end {
		rows = append(rows, e.buf[from-e.base:end-e.base]...)
	}
	return Page{ExecutionID: e.id, FirstRow: from, Rows: rows, Truncated: truncatedIn(rows, from),
		HasMore: have > end || !e.terminalLocked() || e.moreBeyond, ForwardOnly: e.forwardOnly, RowsBuffered: have}, nil
}

// GetPage runs one page of a paged result: the statement again, with limit and offset.
func (e *Execution) GetPage(ctx context.Context, page int) (Page, error) {
	if e.mode != "paged" {
		return Page{}, errs.New(errs.NotSupported, "This result is streamed.").WithHint("Use FetchPage.")
	}
	if page < 1 {
		return Page{}, errs.New(errs.InvalidArgument, "The page number starts at 1.").WithDetail("field: page")
	}
	drv := e.sess.driverSession()
	pager, ok := drv.(driver.Pager)
	if !ok {
		return Page{}, errs.New(errs.NotSupported, "This database cannot page results yet.")
	}
	offset := (page - 1) * e.pageSize
	cur, err := drv.Query(ctx, driver.Statement{SQL: pager.WrapPage(e.sql, e.pageSize+1, offset)})
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = cur.Close() }()
	rows := []domain.Row{}
	for done := false; !done && len(rows) <= e.pageSize; {
		var chunk []domain.Row
		if chunk, done, err = cur.Next(min(chunkRows, e.pageSize+1-len(rows))); err != nil {
			return Page{}, err
		}
		rows = append(rows, chunk...)
	}
	more := len(rows) > e.pageSize
	if more {
		rows = rows[:e.pageSize]
	}
	return Page{ExecutionID: e.id, FirstRow: offset, Rows: rows, Truncated: truncatedIn(rows, offset),
		HasMore: more, RowsBuffered: offset + len(rows), Page: &page}, nil
}
