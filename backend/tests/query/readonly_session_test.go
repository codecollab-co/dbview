package query_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
)

// F3 of the security review: an agent must get a read-only session on every connection mode, except for a
// statement a person approved. The guard is only the first layer.
func TestAgentSessionsAreReadOnlyOnAskAndFullConnections(t *testing.T) {
	agent := func(p guard.AgentPolicy) guard.Caller { return guard.Caller{Type: guard.CallerMCP, Policy: p} }
	cases := []struct {
		name     string
		mode     domain.AccessMode
		caller   guard.Caller
		sql      string
		approved bool
		readOnly bool
	}{
		{"mcp read on ask", domain.ModeAsk, agent(guard.PolicyRead), "SELECT n", false, true},
		{"mcp read on full", domain.ModeFull, agent(guard.PolicyRead), "SELECT n", false, true},
		{"ai agent read on ask", domain.ModeAsk, guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}, "SELECT n", false, true},
		{"write policy, a read statement", domain.ModeAsk, agent(guard.PolicyWriteWithApproval), "SELECT n", false, true},
		{"write policy, approved write", domain.ModeAsk, agent(guard.PolicyWriteWithApproval), "INSERT INTO t", true, false},
		{"ui on ask stays writable", domain.ModeAsk, guard.Caller{Type: guard.CallerUI}, "SELECT n", false, false},
		{"cli on full stays writable", domain.ModeFull, guard.Caller{Type: guard.CallerCLI}, "SELECT n", false, false},
		{"read-only connection stays read-only for ui", domain.ModeReadOnly, guard.Caller{Type: guard.CallerUI}, "SELECT n", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, c.mode)
			r := req(c.sql)
			r.Caller, r.Approved = c.caller, c.approved
			if _, err := w.svc.Run(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			opened := w.drv.Opened()
			if len(opened) != 1 || opened[0].ReadOnly != c.readOnly {
				t.Fatalf("opened %+v, want ReadOnly=%v", opened, c.readOnly)
			}
		})
	}
}
