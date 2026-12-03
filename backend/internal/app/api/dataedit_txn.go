package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/internal/app"
)

// TxnService is manual transaction mode for a console session: begin, commit, rollback, savepoints and the
// status shown in the status bar. A transaction left idle is rolled back (setting txn.idleTimeout), and a session
// that closes with one open rolls it back; both are announced with txn.rolledback.
type TxnService struct{ a *app.App }

// TxnSessionRequest names a console session.
type TxnSessionRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
}

// TxnNameRequest is a savepoint call.
type TxnNameRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Name      string           `json:"name"`
}

// SetManualRequest switches manual mode.
type SetManualRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Manual    bool             `json:"manual"`
}

func (s *TxnService) call(ctx context.Context, method string, id domain.SessionID, fn func(*txn.Tx) error) (txn.Status, error) {
	return do(ctx, s.a, method, func(ctx context.Context) (txn.Status, error) {
		tx, err := s.a.Sessions.Tx(ctx, id)
		if err != nil {
			return txn.Status{}, err
		}
		err = fn(tx)
		st := tx.Status()
		s.a.Bus.Publish(app.TxnStateEvent{SessionID: id, Status: st})
		return st, err
	})
}

// Status returns the session's transaction state.
func (s *TxnService) Status(ctx context.Context, req TxnSessionRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Status", req.SessionID, func(*txn.Tx) error { return nil })
}

// SetManual turns manual mode on (a transaction opens at once, and a new one after every commit or rollback) or
// off (refused while a transaction is open, so nothing is committed or lost by accident).
func (s *TxnService) SetManual(ctx context.Context, req SetManualRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.SetManual", req.SessionID, func(tx *txn.Tx) error { return tx.SetManual(ctx, req.Manual) })
}

// Begin opens a transaction without switching to manual mode.
func (s *TxnService) Begin(ctx context.Context, req TxnSessionRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Begin", req.SessionID, func(tx *txn.Tx) error { return tx.Begin(ctx) })
}

// Commit keeps the transaction's changes. SESSION_BUSY while a statement or an open result holds the session.
func (s *TxnService) Commit(ctx context.Context, req TxnSessionRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Commit", req.SessionID, func(tx *txn.Tx) error { return tx.Commit(ctx) })
}

// Rollback drops the transaction's changes.
func (s *TxnService) Rollback(ctx context.Context, req TxnSessionRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Rollback", req.SessionID, func(tx *txn.Tx) error { return tx.Rollback(ctx) })
}

// Savepoint marks a point inside the transaction.
func (s *TxnService) Savepoint(ctx context.Context, req TxnNameRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Savepoint", req.SessionID, func(tx *txn.Tx) error { return tx.Savepoint(ctx, req.Name) })
}

// RollbackTo undoes everything since the savepoint, which stays; it also repairs a PostgreSQL transaction that a failed statement aborted.
func (s *TxnService) RollbackTo(ctx context.Context, req TxnNameRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.RollbackTo", req.SessionID, func(tx *txn.Tx) error { return tx.RollbackTo(ctx, req.Name) })
}

// Release forgets a savepoint; its changes stay in the transaction.
func (s *TxnService) Release(ctx context.Context, req TxnNameRequest) (txn.Status, error) {
	return s.call(ctx, "TxnService.Release", req.SessionID, func(tx *txn.Tx) error { return tx.Release(ctx, req.Name) })
}
