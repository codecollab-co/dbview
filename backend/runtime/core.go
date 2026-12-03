// Package runtime is the background DBView process and its control socket.
//
// The runtime holds the core (and so the tunnels and sessions it opens) between
// CLI commands. The CLI in attached mode sends each call over the socket with
// a token; headless mode calls the same Core in its own process. Both sides use
// the Core interface, so the two modes can be tested against each other.
package runtime

import (
	"context"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
)

// Core is the part of the core services the CLI and the MCP server call.
// Local runs it in this process; Client runs it in the runtime.
type Core interface {
	Types(ctx context.Context) ([]driver.DatabaseType, error)
	ListConnections(ctx context.Context) ([]domain.Connection, error)
	ResolveConnection(ctx context.Context, ref string) (domain.Connection, error)
	SaveConnection(ctx context.Context, in conn.SaveInput) (domain.Connection, error)
	DeleteConnection(ctx context.Context, id domain.ConnectionID) error
	TestConnection(ctx context.Context, c domain.Connection) (conn.TestReport, error)

	Databases(ctx context.Context, ref string) ([]domain.Catalog, error)
	Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error)
	Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error)
	Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error)
	DDL(ctx context.Context, ref, database string, obj domain.ObjectRef) (schema.DDL, error)
	Search(ctx context.Context, ref string, q schema.SearchQuery) (schema.SearchResult, error)

	Run(ctx context.Context, req query.RunRequest) (query.RunResult, error)
	History(ctx context.Context, connection string, limit int) ([]query.HistoryEntry, error)
}

// Local is the Core backed by services in this process.
type Local struct {
	Conns   *conn.Service
	Meta    *schema.Service
	Queries *query.Service
}

var _ Core = Local{}

// Types lists the supported database types.
func (l Local) Types(context.Context) ([]driver.DatabaseType, error) { return l.Conns.Types(), nil }

// ListConnections lists the saved connections.
func (l Local) ListConnections(ctx context.Context) ([]domain.Connection, error) {
	return l.Conns.List(ctx)
}

// ResolveConnection finds a connection by id or name.
func (l Local) ResolveConnection(ctx context.Context, ref string) (domain.Connection, error) {
	return l.Conns.Resolve(ctx, ref)
}

// SaveConnection creates or updates a connection.
func (l Local) SaveConnection(ctx context.Context, in conn.SaveInput) (domain.Connection, error) {
	return l.Conns.Save(ctx, in)
}

// DeleteConnection removes a connection.
func (l Local) DeleteConnection(ctx context.Context, id domain.ConnectionID) error {
	return l.Conns.Delete(ctx, id)
}

// TestConnection connects and reports each step.
func (l Local) TestConnection(ctx context.Context, c domain.Connection) (conn.TestReport, error) {
	return l.Conns.Test(ctx, c), nil
}

// Databases lists the databases of a connection.
func (l Local) Databases(ctx context.Context, ref string) ([]domain.Catalog, error) {
	return l.Meta.Databases(ctx, ref)
}

// Schemas lists the schemas of a database.
func (l Local) Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error) {
	return l.Meta.Schemas(ctx, ref, database)
}

// Objects lists tables, views or sequences.
func (l Local) Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	return l.Meta.Objects(ctx, ref, database, schema, kind)
}

// Table describes one table or view.
func (l Local) Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error) {
	return l.Meta.Table(ctx, ref, database, schema, name)
}

// DDL returns the CREATE statements of one object.
func (l Local) DDL(ctx context.Context, ref, database string, obj domain.ObjectRef) (schema.DDL, error) {
	return l.Meta.DDLOf(ctx, ref, database, obj)
}

// Search finds objects (and columns) by name.
func (l Local) Search(ctx context.Context, ref string, q schema.SearchQuery) (schema.SearchResult, error) {
	return l.Meta.SearchObjects(ctx, ref, q)
}

// Run runs SQL through the Guard.
func (l Local) Run(ctx context.Context, req query.RunRequest) (query.RunResult, error) {
	return l.Queries.Run(ctx, req)
}

// History lists recent statements.
func (l Local) History(ctx context.Context, connection string, limit int) ([]query.HistoryEntry, error) {
	return l.Queries.History(ctx, connection, limit)
}
