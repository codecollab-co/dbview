package app

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/store"
)

// agentPolicies lets the AI agent read the per-connection agent policy that MCP also uses.
type agentPolicies struct{ agent *store.Agent }

func (p agentPolicies) AgentPolicy(ctx context.Context, id domain.ConnectionID) (guard.AgentPolicy, error) {
	return p.agent.Policy(ctx, id)
}

// newAI builds the AI service over the same connections, query service, approvals and policies as every other surface.
func newAI(connections *conn.Service, secrets conn.Secrets, db *store.DB, approvals *approval.Service, ids domain.IDGenerator, proxy func(*http.Request) (*url.URL, error)) *ai.Service {
	return ai.New(ai.Deps{
		Repo: db.AI(), Secrets: secrets,
		Schema: schema.New(connections), Runner: query.New(connections, db.History(), ids, time.Now),
		Conns: connections, Policies: agentPolicies{db.Agent()}, Approver: ai.NewApprover(approvals, 0),
		IDs: ids, Now: time.Now,
		Factory: func(c ai.ProviderConfig, key domain.Secret) (ai.Provider, error) {
			return ai.NewProviderVia(c, key, proxy)
		},
	})
}
