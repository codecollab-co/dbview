package ai

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// aiCaller is how AI agent requests are named in the approval trail.
const aiCaller = "ai"

type approverAdapter struct {
	svc  *approval.Service
	poll time.Duration
}

// NewApprover adapts the approval service to the Approver port. Wait polls
// every poll (default 500 ms) because the service has no wake-up channel.
func NewApprover(svc *approval.Service, poll time.Duration) Approver {
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	return &approverAdapter{svc: svc, poll: poll}
}

func (a *approverAdapter) Request(ctx context.Context, r ApprovalRequest) (string, error) {
	ap, err := a.svc.Request(ctx, approval.NewRequest{
		ConnectionID: r.ConnectionID, ConnectionName: r.ConnectionName, SQL: r.SQL, Reason: r.Reason, Caller: aiCaller,
	})
	return ap.ID, err
}

func (a *approverAdapter) Wait(ctx context.Context, id string) (ApprovalState, error) {
	for {
		ap, err := a.svc.Get(ctx, id)
		if err != nil {
			return "", err
		}
		switch ap.Status {
		case approval.Approved, approval.Used:
			return ApprovalApproved, nil
		case approval.Rejected:
			return ApprovalRejected, nil
		case approval.Expired:
			return ApprovalExpired, nil
		}
		if err := sleepCtx(ctx, a.poll); err != nil {
			return "", ctxError(ctx, err)
		}
	}
}

func (a *approverAdapter) Consume(ctx context.Context, id string, c domain.ConnectionID, sql string) error {
	// The agent always works in the connection's own database and schema, which is how the request was made.
	if err := a.svc.Consume(ctx, id, c, "", "", sql); err != nil {
		return errs.From(err)
	}
	return nil
}
