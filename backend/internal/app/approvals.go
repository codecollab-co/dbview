package app

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
)

// Event names of the approval queue.
const (
	EventApprovalWaiting  = "approval.waiting"
	EventApprovalResolved = "approval.resolved"
)

// ApprovalWaitingEvent is sent once for every request that starts waiting for a decision,
// whoever made it (the AI agent here or an MCP client in another process).
type ApprovalWaitingEvent struct {
	Approval approval.Approval `json:"approval"`
	Pending  int               `json:"pending"` // requests waiting now, this one included
}

// EventName implements events.Event.
func (ApprovalWaitingEvent) EventName() string { return EventApprovalWaiting }

// ApprovalResolvedEvent is sent when a waiting request is decided or expires.
type ApprovalResolvedEvent struct {
	ID      string          `json:"id"`
	Status  approval.Status `json:"status"`
	Pending int             `json:"pending"`
}

// EventName implements events.Event.
func (ApprovalResolvedEvent) EventName() string { return EventApprovalResolved }

// StartApprovalWatch publishes approval.waiting and approval.resolved until ctx ends. It polls the
// app database because requests may come from another process (the MCP server) that shares it.
// Shutdown stops it.
func (a *App) StartApprovalWatch(ctx context.Context) {
	every := a.approvalPoll
	if every <= 0 {
		every = time.Second
	}
	ctx, a.stopWatch = context.WithCancel(ctx)
	go func() {
		known := map[string]bool{}
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			a.watchApprovals(ctx, known)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (a *App) watchApprovals(ctx context.Context, known map[string]bool) {
	list, err := a.Approvals.List(ctx, approval.Filter{Status: approval.Pending, Limit: 200})
	if err != nil {
		if ctx.Err() == nil {
			a.Log.Warn("approval watch", "error", err)
		}
		return
	}
	now := map[string]bool{}
	for _, p := range list {
		now[p.ID] = true
		if !known[p.ID] {
			a.Bus.Publish(ApprovalWaitingEvent{Approval: p, Pending: len(list)})
		}
	}
	for id := range known {
		if now[id] {
			continue
		}
		st := approval.Expired
		if g, err := a.Approvals.Get(ctx, id); err == nil {
			st = g.Status
		}
		a.Bus.Publish(ApprovalResolvedEvent{ID: id, Status: st, Pending: len(list)})
	}
	clear(known)
	for id := range now {
		known[id] = true
	}
}
