package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/errs"
)

// approver names this surface in the audit trail.
const approver = "cli"

func (a *app) approvalsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approvals",
		Short: "Review the statements agents asked to run",
		Long: "An agent that may write with approval gets NEEDS_APPROVAL and an id. Only a person decides: approve lets that exact\n" +
			"statement run once within 5 minutes; reject refuses it. There is no way to approve over MCP.",
	}
	cmd.AddCommand(a.approvalsListCmd(), a.approvalsDecideCmd(true), a.approvalsDecideCmd(false))
	return cmd
}

func (a *app) approvalsListCmd() *cobra.Command {
	var status string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List approval requests, newest first (pending only by default)",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.agentServices(ctx)
			if err != nil {
				return Result{}, err
			}
			list, err := s.Approvals.List(ctx, approval.Filter{Status: approval.Status(status), Limit: limit})
			if err != nil {
				return Result{}, err
			}
			human := "No approval requests."
			if len(list) > 0 {
				rows := [][]string{{"ID", "STATUS", "CONNECTION", "DATABASE", "SCHEMA", "KIND", "EXPIRES (UTC)", "SQL"}}
				for _, p := range list {
					// The SQL comes from an agent: control and direction characters are written out, never printed.
					rows = append(rows, []string{p.ID, string(p.Status), approval.Escape(p.ConnectionName), dash(p.Database), dash(p.Schema), p.Kind,
						p.ExpiresAt.Format("15:04:05"), oneLine(approval.Escape(p.SQL), 60)})
				}
				human = table(rows)
			}
			return Result{Data: list, Human: human}, nil
		}),
	}
	cmd.Flags().StringVar(&status, "status", string(approval.Pending), "pending, approved, rejected, expired, used or all")
	cmd.Flags().IntVar(&limit, "limit", 50, "most requests to show")
	cmd.PreRunE = func(*cobra.Command, []string) error {
		if status == "all" {
			status = ""
		}
		return nil
	}
	return cmd
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return approval.Escape(s)
}

// hiddenNote warns when the statement held characters that Escape wrote out.
func hiddenNote(sql string) string {
	if !approval.HasHidden(sql) {
		return ""
	}
	return "\nNote: the statement holds control or direction characters, shown above as \\xNN or \\u{NNNN}. Check them before you approve."
}

func (a *app) approvalsDecideCmd(approve bool) *cobra.Command {
	use, short := "reject <id>", "Refuse a statement an agent asked to run"
	if approve {
		use, short = "approve <id> --yes", "Let a statement an agent asked to run, run once"
	}
	var yes bool
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(func(ctx context.Context) (Result, error) {
				s, err := a.agentServices(ctx)
				if err != nil {
					return Result{}, err
				}
				p, err := s.Approvals.Get(ctx, args[0])
				if err != nil {
					return Result{}, err
				}
				if approve && !yes {
					return Result{}, withData{
						err: errs.Newf(errs.NeedsApproval, "Approving lets an agent run this %s statement on %q (database %s, schema %s):\n%s%s",
							p.Kind, approval.Escape(p.ConnectionName), dash(p.Database), dash(p.Schema), approval.Escape(p.SQL), hiddenNote(p.SQL)).
							WithRisk(p.Kind).WithNextAction("confirm").WithHint("Read the statement, then run the command again with --yes."),
						data: p,
					}
				}
				var done approval.Approval
				if approve {
					done, err = s.Approvals.Approve(ctx, args[0], approver)
				} else {
					done, err = s.Approvals.Reject(ctx, args[0], approver)
				}
				if err != nil {
					return Result{}, err
				}
				human := fmt.Sprintf("%s %s", done.ID, done.Status)
				if approve {
					human += " (valid until " + done.ExpiresAt.Format(time.TimeOnly) + " UTC, one use)"
				}
				return Result{Data: done, Human: human}, nil
			})(cmd, args)
		},
	}
	if approve {
		cmd.Flags().BoolVar(&yes, "yes", false, "confirm after reading the statement")
	}
	return cmd
}
