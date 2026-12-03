package app

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/txn"
)

// Event names of manual transactions and data editing (see the e2e contract, section 5).
const (
	EventTxnState         = "txn.state"
	EventTxnRolledBack    = "txn.rolledback"
	EventDataEditProgress = "dataedit.progress"
)

// TxnStateEvent reports the transaction of a console session after it changed or after a statement ran in it.
type TxnStateEvent struct {
	SessionID domain.SessionID `json:"sessionId"`
	Status    txn.Status       `json:"status"`
}

// EventName implements events.Event.
func (TxnStateEvent) EventName() string { return EventTxnState }

// TxnRolledBackEvent says DBView rolled a transaction back by itself: the idle timeout passed, or the session
// closed with the transaction open. The message is the warning to show.
type TxnRolledBackEvent struct {
	SessionID  domain.SessionID `json:"sessionId"`
	Reason     string           `json:"reason"` // idle or closed
	Statements int              `json:"statements"`
	Message    string           `json:"message"`
}

// EventName implements events.Event.
func (TxnRolledBackEvent) EventName() string { return EventTxnRolledBack }

// DataEditProgressEvent is sent after each statement of a commit.
type DataEditProgressEvent struct {
	EditID string `json:"editId"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

// EventName implements events.Event.
func (DataEditProgressEvent) EventName() string { return EventDataEditProgress }

// Tx returns the transaction state of a console session, creating it on first use. A metadata session has none.
func (m *Sessions) Tx(ctx context.Context, id domain.SessionID) (*txn.Tx, error) {
	s, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	if s.meta {
		return nil, errs.New(errs.InvalidArgument, "The explorer's session has no transactions.").WithHint("Open a console session.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx != nil {
		return s.tx, nil
	}
	c, err := m.conns.Get(ctx, s.info.ConnectionID)
	if err != nil {
		return nil, err
	}
	d, err := m.conns.Dialect(c)
	if err != nil {
		return nil, err
	}
	idle := txn.DefaultIdleTimeout
	if m.idle != nil {
		idle = m.idle(ctx)
	}
	s.tx = txn.New(txn.Config{
		Session: s.driverSession, Dialect: d, Mode: c.Mode, Caller: guard.Caller{Type: guard.CallerUI}, Now: m.now, IdleTimeout: idle,
		OnExpire: func(st txn.Status, err error) {
			msg := "The transaction was rolled back after " + (time.Duration(st.IdleTimeoutMs) * time.Millisecond).String() + " without a statement."
			if err != nil {
				msg += " The rollback failed: " + errs.From(err).Message
			}
			m.bus.Publish(TxnRolledBackEvent{SessionID: id, Reason: "idle", Statements: st.Statements, Message: msg})
			m.bus.Publish(TxnStateEvent{SessionID: id, Status: s.tx.Status()})
		},
	})
	return s.tx, nil
}

// currentTx returns the session's transaction state without creating it.
func (s *Session) currentTx() *txn.Tx {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tx
}

// observe tells the session's transaction about a statement the console ran, and publishes the new state.
func (s *Session) observe(sql string, err error) {
	tx := s.currentTx()
	if tx == nil {
		return
	}
	before := tx.Status()
	tx.Observe(sql, err)
	if after := tx.Status(); after.Open || before.Open {
		s.m.bus.Publish(TxnStateEvent{SessionID: s.info.SessionID, Status: after})
	}
}

// closeTx rolls back an open transaction before the session goes away and announces it.
func (s *Session) closeTx() {
	tx := s.currentTx()
	if tx == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, _ := tx.Close(ctx)
	if res.Warning != "" {
		s.m.bus.Publish(TxnRolledBackEvent{SessionID: s.info.SessionID, Reason: "closed", Statements: res.Statements, Message: res.Warning})
	}
}

// refuseScopeChange stops a scope change that would replace the driver session under an open transaction.
func (s *Session) refuseScopeChange() error {
	if tx := s.currentTx(); tx != nil && tx.Status().Open {
		return errs.New(errs.Conflict, "A transaction is open on this session.").
			WithHint("Commit or roll it back before switching database or schema; the switch opens a new connection.")
	}
	return nil
}
