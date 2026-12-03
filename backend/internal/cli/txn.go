package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/runtime"
)

// Manual transactions need a process that outlives one command, so they live in the runtime. `sql query --manual`
// opens or continues one; `txn` ends it.

// txnClient returns the runtime client, or tells how to start one. Manual transactions never run headless.
func (a *app) txnClient(ctx context.Context) (*runtime.Client, error) {
	need := errs.New(errs.NotSupported, "Manual transactions need the runtime, which keeps the session open between commands.").
		WithHint("Run `dbview runtime start`, then repeat the command (without --headless).")
	if a.headless || a.env.Agent == nil {
		return nil, need
	}
	c, err := a.env.Agent.dialRuntime(ctx)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, need
	}
	prev := a.release
	a.release = func() error { c.Close(); return callIf(prev) }
	return c, nil
}

// txnData is what the txn commands and `sql query --manual` report about the transaction.
type txnData struct {
	Connection  string     `json:"connection"`
	Session     string     `json:"session"`
	Transaction txn.Status `json:"transaction"`
}

func (d txnData) human() string {
	st := d.Transaction
	if st.Note != "" {
		return st.Note + " No transaction is open on " + d.Connection + "."
	}
	if !st.Open {
		return "No transaction is open on " + d.Connection + "."
	}
	s := fmt.Sprintf("A transaction is open on %s (session %s): %d statement(s) since %s", d.Connection, d.Session, st.Statements, st.Since.UTC().Format(time.RFC3339))
	if st.Aborted {
		s += ".\nA statement failed, so only `txn rollback` or `txn rollback-to` works now"
	}
	if len(st.Savepoints) > 0 {
		s += ".\nSavepoints: " + strings.Join(st.Savepoints, ", ")
	}
	return s + fmt.Sprintf(".\nIt is rolled back after %s without a statement.", time.Duration(st.IdleTimeoutMs)*time.Millisecond)
}

func (a *app) txnCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "txn",
		Short: "End or inspect a manual transaction started with `sql query --manual`",
		Long: "A manual transaction keeps its statements uncommitted until you commit them. Start one with\n" +
			"`dbview sql query <connection> --manual --sql ...` (it needs the runtime), run more statements the same way,\n" +
			"then `dbview txn commit <connection>` or `dbview txn rollback <connection>`. An idle transaction is rolled\n" +
			"back after the setting txn.idleTimeout (15 minutes), and stopping the runtime rolls back what is open.",
	}
	for _, c := range []struct {
		use, short string
		act        txn.Action
		named      bool
	}{
		{"commit", "Keep the transaction's changes", txn.ActionCommit, false},
		{"rollback", "Drop the transaction's changes", txn.ActionRollback, false},
		{"status", "Show whether a transaction is open", txn.ActionStatus, false},
		{"savepoint", "Mark a point inside the transaction", txn.ActionSavepoint, true},
		{"rollback-to", "Undo everything since a savepoint (it stays); also repairs a PostgreSQL transaction a failed statement aborted", txn.ActionRollbackTo, true},
		{"release", "Forget a savepoint; its changes stay", txn.ActionRelease, true},
	} {
		cmd.AddCommand(a.txnActionCmd(c.use, c.short, c.act, c.named))
	}
	cmd.AddCommand(a.txnListCmd())
	return cmd
}

func (a *app) txnActionCmd(use, short string, act txn.Action, named bool) *cobra.Command {
	var session string
	args := cobra.ExactArgs(1)
	u := use + " <connection>"
	if named {
		args, u = cobra.ExactArgs(2), use+" <connection> <name>"
	}
	example := "  dbview txn " + use + " pg"
	if named {
		example = "  dbview txn " + use + " pg sp1"
	}
	cmd := &cobra.Command{
		Use: u, Short: short, Args: args, Example: example,
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			c, err := a.txnClient(ctx)
			if err != nil {
				return Result{}, err
			}
			name := ""
			if named {
				name = args[1]
			}
			st, err := c.TxnControl(ctx, args[0], session, act, name)
			if err != nil {
				return Result{}, err
			}
			d := txnData{Connection: args[0], Session: sessionLabel(session), Transaction: st}
			human := d.human()
			switch {
			case st.Note != "": // the connection died: nothing was committed or rolled back by us
			case act == txn.ActionCommit:
				human = "Committed. " + human
			case act == txn.ActionRollback:
				human = "Rolled back. " + human
			}
			return Result{Data: d, Human: human}, nil
		}),
	}
	cmd.Flags().StringVar(&session, "session", "", "the named session (default \"default\")")
	return cmd
}

func sessionLabel(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

func (a *app) txnListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List the open manual transactions", Args: cobra.NoArgs, Example: "  dbview txn list --json",
		RunE: a.run(func(ctx context.Context) (Result, error) {
			c, err := a.txnClient(ctx)
			if err != nil {
				return Result{}, err
			}
			list, err := c.TxnList(ctx)
			if err != nil {
				return Result{}, err
			}
			if list == nil {
				list = []txn.Info{}
			}
			if len(list) == 0 {
				return Result{Data: list, Human: "No manual transaction is open."}, nil
			}
			rows := [][]string{{"CONNECTION", "SESSION", "STATEMENTS", "SINCE (UTC)"}}
			for _, i := range list {
				since := ""
				if i.Status.Since != nil {
					since = i.Status.Since.UTC().Format("2006-01-02 15:04:05")
				}
				rows = append(rows, []string{i.Connection, i.Session, fmt.Sprint(i.Status.Statements), since})
			}
			return Result{Data: list, Human: table(rows)}, nil
		}),
	}
}

// runManual is `sql query --manual`: the statements run on the runtime's session for the connection, which stays
// in a transaction until `txn commit` or `txn rollback`.
func (a *app) runManual(ctx context.Context, req query.RunRequest, session, format string, rowNumbers bool, resultSet int) (Result, error) {
	c, err := a.txnClient(ctx)
	if err != nil {
		return Result{}, err
	}
	res, st, err := c.TxnRun(ctx, req, session, true)
	d := txnData{Connection: req.Connection, Session: sessionLabel(session), Transaction: st}
	if err != nil {
		if len(res.Statements) > 0 {
			return Result{}, withData{err: err, data: manualData{RunResult: res, txnData: d}}
		}
		return Result{}, err
	}
	if res, err = selectResultSet(res, resultSet); err != nil {
		return Result{}, err
	}
	human, err := renderRun(res, format, rowNumbers)
	if err != nil {
		return Result{}, err
	}
	if !req.DryRun {
		human += "\n\n" + d.human() + "\nEnd it with `dbview txn commit " + req.Connection + "` or `dbview txn rollback " + req.Connection + "`."
	}
	return Result{Data: manualData{RunResult: res, txnData: d}, Human: strings.TrimLeft(human, "\n")}, nil
}

// manualData is the run result with the transaction beside it.
type manualData struct {
	query.RunResult
	txnData
}

func init() { registerGroup((*app).txnCmd) }
