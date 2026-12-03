// Package mcp is the MCP server: DBView's read-oriented tools for external AI
// agents, over stdio or streamable HTTP. It is an adapter over the core. Every
// statement goes through the Guard with the MCP caller and the connection's
// agent policy, and a write needs an approval that only a person can give.
package mcp

import (
	"context"
	"strconv"
	"time"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
)

// Backend is what the tools read and run. runtime.Core satisfies it.
type Backend interface {
	Types(ctx context.Context) ([]driver.DatabaseType, error)
	ListConnections(ctx context.Context) ([]domain.Connection, error)
	ResolveConnection(ctx context.Context, ref string) (domain.Connection, error)
	Databases(ctx context.Context, ref string) ([]domain.Catalog, error)
	Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error)
	Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error)
	Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error)
	DDL(ctx context.Context, ref, database string, obj domain.ObjectRef) (schema.DDL, error)
	Run(ctx context.Context, req query.RunRequest) (query.RunResult, error)
}

// Policies says what agents may do on each connection.
type Policies interface {
	Policy(ctx context.Context, id domain.ConnectionID) (guard.AgentPolicy, error)
}

// Approvals holds the pending actions. There is deliberately no approve method
// here: a tool cannot approve anything.
type Approvals interface {
	Request(ctx context.Context, r approval.NewRequest) (approval.Approval, error)
	Consume(ctx context.Context, id string, connection domain.ConnectionID, database, schema, sql string) error
	Get(ctx context.Context, id string) (approval.Approval, error)
}

// Deps is everything a Server needs.
type Deps struct {
	Backend   Backend
	Policies  Policies
	Approvals Approvals
	Version   string
	Now       func() time.Time // defaults to time.Now
}

// Limits the tools enforce, also reported by describe_capabilities.
const (
	MaxRows        = 1000
	MaxResultBytes = 256 << 10
	MaxSQLBytes    = 5 << 20
	MaxListItems   = 2000
	DefaultTimeout = 30 * time.Second
	MaxTimeout     = 2 * time.Minute
	callsPerWindow = 60
	rateWindow     = 10 * time.Second
	callerForGuard = guard.CallerMCP
)

func itoa(n int) string { return strconv.Itoa(n) }
