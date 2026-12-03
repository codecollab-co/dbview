// Package driver defines the ports between the core and database adapters, and
// the registry of known database types. Implementations live in sub-packages
// (driver/pg, ...); the core imports only this package.
package driver

import (
	"context"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// OpenConfig is everything a driver needs to open one session. The session is
// bound to Database; to look at another database, open another session.
type OpenConfig struct {
	Host     string
	Port     int
	User     string
	Secret   domain.Secret
	Database string
	Schema   string // default schema for unqualified names; empty keeps the server's default
	Options  map[string]string
	TLS      domain.TLSMode
	ReadOnly bool
}

// ServerInfo identifies the server.
type ServerInfo struct {
	Product string `json:"product"`
	Version string `json:"version"`
}

// Driver opens sessions for one family of databases.
type Driver interface {
	Open(ctx context.Context, cfg OpenConfig) (Session, error)
}

// Session is one open connection to a database. Close every cursor before closing the session.
type Session interface {
	Ping(ctx context.Context) error
	ServerInfo(ctx context.Context) (ServerInfo, error)
	Meta() MetadataReader
	// Query starts one statement. A session runs one statement at a time: until
	// the returned cursor is closed, another Query fails with SESSION_BUSY.
	// Cancelling ctx cancels the statement on the server and ends the cursor;
	// ctx must stay valid for as long as the cursor is used.
	Query(ctx context.Context, st Statement) (Cursor, error)
	Close() error
}

// Statement is one SQL statement to run. The Guard has already approved it.
type Statement struct {
	SQL string
	// Args are the values of the statement's placeholders ($1.. on PostgreSQL, ? elsewhere), in order. A driver
	// that cannot bind values returns NOT_SUPPORTED when Args is not empty; it never runs the text without them.
	Args []domain.Cell
}

// Cursor reads the result of one statement. Always Close it.
type Cursor interface {
	// Columns lists the result columns; it is empty for statements that return no rows.
	Columns() []domain.Column
	// Next returns up to max rows. done is true when no rows remain; the call
	// that finds the end may return rows and done together.
	Next(max int) (rows []domain.Row, done bool, err error)
	// RowsAffected returns the row count of an INSERT, UPDATE, DELETE or similar
	// once the cursor is done; ok is false for statements without a count.
	RowsAffected() (n int64, ok bool)
	// Close stops the statement if rows remain (without reading them) and frees the session.
	Close() error
}

// Pager is an optional capability of a Session: it wraps a SELECT so only one page is returned.
type Pager interface {
	// WrapPage returns sql limited to limit rows after skipping offset rows.
	WrapPage(sql string, limit, offset int) string
}

// MetadataReader reads structure from the database the session is bound to.
type MetadataReader interface {
	// Catalogs lists the databases on the server.
	Catalogs(ctx context.Context) ([]domain.Catalog, error)
	// Schemas lists schemas in the session's database.
	Schemas(ctx context.Context) ([]domain.Schema, error)
	// Objects lists objects of one kind. An empty schema means the session's default schema.
	Objects(ctx context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error)
	// Table describes a table or view. An empty ref.Schema means the default schema.
	Table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error)
	// DDL returns the statements that create one object, as the server writes them (PostgreSQL: rebuilt from
	// the catalogs). NOT_FOUND when the object does not exist, NOT_SUPPORTED with a hint when the database
	// cannot produce DDL for that kind.
	DDL(ctx context.Context, ref domain.ObjectRef) (string, error)
	// SearchColumns finds columns whose name contains text (ignoring case) in tables and views. An empty
	// schema means every non-system schema. It returns at most limit matches.
	SearchColumns(ctx context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error)
}

// DatabaseType is one entry of the registry.
type DatabaseType struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DefaultPort int    `json:"defaultPort"`
	// Dialect selects the Guard's SQL rules for this type.
	Dialect domain.Dialect `json:"dialect"`
	// FileBased types (SQLite) have no host, port or user: the database is a file, and
	// Connection.Database holds its absolute path.
	FileBased bool `json:"fileBased"`
	// OptionKeys are the driver properties a connection of this type may set in Connection.Options (compared
	// without case). Keys under "tunnel." and "credential." belong to the core and are not listed. Every other
	// key is refused at save and import and ignored when the session opens, because a property such as
	// trustServerCertificate or a socket factory class would switch off the TLS check or load code.
	// nil means the driver reads no options at all, so nothing is checked.
	OptionKeys []string `json:"-"`
}

// AllowsOption reports whether key may be set in Connection.Options for this type.
func (t DatabaseType) AllowsOption(key string) bool {
	for _, k := range t.OptionKeys {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

type entry struct {
	typ DatabaseType
	drv Driver
}

// Registry maps database type ids to drivers.
type Registry struct {
	entries map[string]entry
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{entries: make(map[string]entry)} }

// Register adds a type. A duplicate id is a programming error, so it panics at start-up.
func (r *Registry) Register(t DatabaseType, d Driver) {
	if !t.Dialect.Valid() {
		panic("driver: database type " + t.ID + " has no valid dialect")
	}
	if _, dup := r.entries[t.ID]; dup {
		panic("driver: duplicate database type " + t.ID)
	}
	r.entries[t.ID] = entry{typ: t, drv: d}
}

// Lookup returns the type and its driver.
func (r *Registry) Lookup(id string) (DatabaseType, Driver, error) {
	e, ok := r.entries[id]
	if !ok {
		return DatabaseType{}, nil, errs.Newf(errs.InvalidArgument, "Unknown database type %q.", id).
			WithHint("Run `dbview types` to see the supported types.")
	}
	return e.typ, e.drv, nil
}

// Types lists the registered types in id order.
func (r *Registry) Types() []DatabaseType {
	out := make([]DatabaseType, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e.typ)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
