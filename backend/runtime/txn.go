package runtime

import (
	"context"

	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/txn"
)

// Manual transactions of the CLI live in the runtime: the process that keeps the session open between commands.

type txnRunParams struct {
	Request query.RunRequest `json:"request"`
	Session string           `json:"session,omitempty"`
	Begin   bool             `json:"begin,omitempty"`
}

type txnRunResult struct {
	Result wireRunResult `json:"result"`
	Status txn.Status    `json:"status"`
}

type txnControlParams struct {
	Connection string     `json:"connection"`
	Session    string     `json:"session,omitempty"`
	Action     txn.Action `json:"action"`
	Name       string     `json:"name,omitempty"`
}

// RegisterTxn serves txn.run, txn.control and txn.list from m. Call it before Run.
func RegisterTxn(s *Server, m *txn.Manager) {
	s.Handle("txn.run", method(func(ctx context.Context, p txnRunParams) (any, error) {
		p.Request.Caller = guard.Caller{Type: guard.CallerCLI} // a socket client is the CLI, as for query.run
		res, st, err := m.Run(ctx, p.Request, txn.RunOptions{Session: p.Session, Begin: p.Begin})
		return txnRunResult{Result: toWireRun(res), Status: st}, err
	}))
	s.Handle("txn.control", method(func(ctx context.Context, p txnControlParams) (any, error) {
		return m.Control(ctx, p.Connection, p.Session, p.Action, p.Name)
	}))
	s.Handle("txn.list", method(func(context.Context, none) (any, error) { return m.List(), nil }))
}

// TxnRun runs SQL on the runtime's pinned session of a connection; with begin, a transaction opens first and stays open.
func (c *Client) TxnRun(ctx context.Context, req query.RunRequest, session string, begin bool) (query.RunResult, txn.Status, error) {
	var out txnRunResult
	err := c.call(ctx, "txn.run", txnRunParams{Request: req, Session: session, Begin: begin}, &out)
	return out.Result.result(), out.Status, err
}

// TxnControl commits, rolls back or sets a savepoint on the runtime's session of a connection.
func (c *Client) TxnControl(ctx context.Context, connection, session string, act txn.Action, name string) (txn.Status, error) {
	var out txn.Status
	err := c.call(ctx, "txn.control", txnControlParams{Connection: connection, Session: session, Action: act, Name: name}, &out)
	return out, err
}

// TxnList lists the open transaction sessions.
func (c *Client) TxnList(ctx context.Context) ([]txn.Info, error) {
	var out []txn.Info
	return out, c.call(ctx, "txn.list", nil, &out)
}
