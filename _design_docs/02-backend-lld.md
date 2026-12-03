# Backend low-level design

Go packages, types and interfaces. Names here are the names the code will use. Module path is a placeholder: `dbview`; `go.mod` is in `backend/`, so `backend/` is the module root and imports are `dbview/core/...`. Tests are in `backend/tests/`, one folder per package, black-box (they import the public API only).

## 1. Directory layout

```
backend/
cmd/
  dbview-app/        composition root: Wails app
  dbview/            composition root: CLI and MCP server
core/
  domain/            ids, Connection, ObjectRef, Cell, Column, errors (no logic)
  errs/              Error, Code, helpers
  events/            Bus, event types
  guard/             tokenizer use, classify, decide
  conn/              ConnectionService, runtime, sessions
  query/             QueryService, executions, history
  schema/            SchemaService, DDL plans
  dataedit/          DataEditService
  transfer/          TransferService, pipeline, task runner
  admin/  diff/  er/  dashboard/  kv/  settings/
  agent/             AgentGateway, pending actions
driver/
  registry/          Registry, DatabaseType
  contract/          shared driver test suite
  pg/ mysql/ mssql/ sqlite/ oracle/ clickhouse/ mongo/ redis/ ...   one folder per family or native driver
  jdbc/              driver backed by bridge/
dialect/
  postgres/ mysql/ mssql/ oracle/ sqlite/ ...   plus tokenizer per dialect
bridge/              Go client; bridge/java/ Maven project
tunnel/
  ssh/ awsssm/ azbastion/ gcpcloudsql/ gcpiap/ ocibastion/ cred/
store/               SQLite, migrations (embed), repositories
secret/              keychain and encrypted-file stores
ai/
  provider/{anthropic,openaicompat,gemini}/  prompts/  context/  tools/  agentloop/
mcp/                 MCP server adapter
term/                pty
app/                 Wails binding adapter
devhttp/             test-only HTTP adapter
internal/            small shared helpers (ids, clock, bytesize); the CLI adapter and build info live here
tests/               one folder per package under test; golden files in tests/cli/testdata
testdata/            compose files for test databases
```

Everything above is under `backend/`, next to `go.mod`, `go.sum`, `.golangci.yml` and `bin/`.

### 1a. Built so far (Phase 1, two slices)

`core/{errs,domain,events,contract,conn,schema,guard,query}`, `driver/` (ports and registry), `driver/pg`, `driver/mysql`, `driver/sqlite`, `store/` (SQLite, migrations 0001 and 0002), `secret/` (keychain, memory), `internal/{app,cli,buildinfo,testkit}`.

Differences from the sketches below, decided while building:
- **Ports live with their consumer.** `conn` declares `Repository` and `Secrets`; `store` and `secret` implement them. Core imports `dbview/driver` (interfaces and registry only), never `dbview/driver/pg`; the linter enforces it.
- **A session is bound to one database.** `MetadataReader` has no catalog arguments: `Catalogs()` lists databases, and to look inside another database the service opens another session with a database override (`conn.Service.Open(ctx, c, database)`). Postgres cannot query across databases anyway.
- **`Objects` takes a schema and a kind**; an empty schema means the session's default. Paging tokens and search come with the explorer.
- **`Connection` has no group, position, tunnel or credential fields yet.** The store columns exist; the fields arrive with the features that use them. `TLS` is a mode string for now.
- **`Save` takes `SaveInput`** (connection, optional password pointer, optional `ExpectedUpdatedAt`). A nil password keeps the stored one, `""` removes it.
- **Secrets are `domain.Secret`**, which prints and marshals as `[redacted]`; only `Reveal()` returns the value.
- **`conn.Service.Open(ctx, c, database, schema)`** takes both overrides; the schema becomes the session's `search_path`.
- **Guard** (`core/guard`): a tokenizer that understands comments (nested), strings (`''`, `E'\'`), quoted identifiers and dollar quotes splits the text into statements; a classifier sorts each into read, write, ddl, admin or unknown from its tokens only; `Check(caller, mode, sql)` returns one verdict per statement (allow, needs-approval, block) and the code to report. Default deny: unknown counts as a write. Only ASCII whitespace is whitespace (as in PostgreSQL), so look-alike Unicode characters make a statement `unknown`, which is blocked on read-only connections.
- **Query service** (`core/query`): the whole call is gated before anything runs, so a blocked statement never leaves earlier ones half done. Streamed mode keeps at most `--limit` rows (default 1,000, max 100,000) and reads one row past the limit to say whether more exist. Paged mode wraps a single SELECT through the optional `driver.Pager` and reads `size+1` rows to set `hasNext`. Each statement gets a history entry (`ok`, `failed`, `cancelled`, `blocked`); a history failure becomes a warning, never a failed query. A failed statement returns the results that completed plus the failed one.
- **Error codes added:** `DATABASE_ERROR` (the server rejected the statement; SQLSTATE in the detail) replaces INTERNAL for server errors that are not otherwise mapped.
- **Session rule:** one statement at a time (`SESSION_BUSY` otherwise); close every cursor before the session, or `Close` waits for it.
- **Known limits of the query slice:**
  - The Guard reads statement text. It cannot see a write done inside a user-defined function or a `BEGIN ATOMIC` body, which also splits wrongly at its inner semicolons. The read-only server session (`default_transaction_read_only=on`, SQLSTATE 25006 mapped to `READONLY_BLOCKED`) is the second layer, and a database account without write rights is the third.
  - Postgres user-defined and extension types show as `oid:N` in the column type name; their values still display as the server's own text.
  - Streamed results keep the first N rows only; there is no total row count yet (`R25` stays designed).
  - The Guard has three dialects, PostgreSQL, MySQL and SQLite. Another dialect needs its own tokenizer and classifier rules before the Guard may be used for it (MariaDB is not covered by the MySQL rules).
  - MySQL metadata reads through `information_schema` with the library's own context handling: cancelling a metadata call closes that session (sessions for metadata are short-lived, so this has no effect yet).
- **File-based types.** `DatabaseType.FileBased` marks a type whose database is a file (SQLite). Its connection has no host, port or user; `Connection.Database` holds the absolute path, which `conn.Service.Save` makes absolute and which `Validate(fileBased)` requires. `domain.Connection.Validate` therefore takes the flag; the CLI shows such a connection's address as `(file)` and `connections create` no longer marks `--host` as required (validation reports a missing host for server types).
- **`DatabaseType` carries a `Dialect`**; the registry refuses a type without one, and `guard.Check` takes the dialect explicitly (no default), because reading a statement with the wrong rules can hide a write.
- **Test reports** are data (`TestReport` with steps and a `Failure`), not errors; the CLI returns the report in the JSON envelope and exits with the failure's code.

## 2. Identifiers and value types

```go
package domain

type ConnectionID string  // UUIDv7 string; same pattern for the rest
type GroupID string
type SessionID string
type ExecutionID string
type EditSessionID string
type PlanID string
type TaskID string
type ChatID string
type PendingActionID string

type ObjectKind string
const (
    KindDatabase ObjectKind = "database"; KindSchema = "schema"; KindTable = "table"
    KindView = "view"; KindRoutine = "routine"; KindTrigger = "trigger"; KindSequence = "sequence"
)

type ObjectRef struct {
    Catalog string
    Schema  string
    Name    string
    Kind    ObjectKind
}
```

Defined string types prevent mixing ids in Go as the branded types do in TypeScript. Constructors (`NewConnectionID()`) are the only way to make one; parse functions validate the format.

## 3. Connection types

```go
type AccessMode string // "read-only" | "ask" | "full"

type Connection struct {
    ID          ConnectionID
    Name        string
    TypeID      string          // registry id, e.g. "postgres"
    GroupID     *GroupID
    Position    int
    Color       string          // token name or #RRGGBB
    Environment string          // "dev" | "test" | "prod" | custom label
    Mode        AccessMode
    Host        string
    Port        int
    Database    string
    User        string
    SecretRef   string          // keychain id for password
    Options     map[string]string
    TLS         TLSConfig
    Tunnel      TunnelSpec      // sealed: see below
    Credential  CredentialSpec  // sealed
    AgentPolicy AgentPolicy     // none | read | write-with-approval
    UpdatedAt   time.Time
}

// Sealed unions: one struct per kind; the interface has an unexported method.
type TunnelSpec interface{ tunnelSpec() }
type NoTunnel struct{}
type SSHTunnel struct{ Host string; Port int; User string; Auth SSHAuth; Jumps []SSHHop; KeepAlive time.Duration }
type AWSSSMTunnel struct{ Profile, Region, TargetInstance string; RemoteHost string; RemotePort int }
type AzureBastionTunnel struct{ Subscription, ResourceGroup, BastionName, TargetResourceID string; RemotePort int }
type GCPIAPTunnel struct{ Project, Zone, Instance string; RemotePort int }
type GCPCloudSQL struct{ InstanceConnectionName string; PrivateIP bool }
type OCIBastionTunnel struct{ Profile, BastionID, TargetID string; RemoteHost string; RemotePort int }
```

## 4. Driver ports

```go
package driver

type Driver interface {
    ID() string
    Open(ctx context.Context, cfg OpenConfig) (Session, error)
}

type OpenConfig struct {
    Type     registry.DatabaseType
    Endpoint Endpoint           // from tunnel, or direct
    User     string
    Secret   Secret             // password or token, redacts in String()
    Database string
    Options  map[string]string
    TLS      TLSConfig
    ReadOnly bool
}

type Session interface {
    Ping(ctx context.Context) error
    ServerInfo(ctx context.Context) (ServerInfo, error)
    Query(ctx context.Context, q Statement) (Cursor, error)  // returns columns, rows or update count
    Begin(ctx context.Context) (Tx, error)
    Meta() MetadataReader
    CancelRunning() error
    Close() error
}

type Statement struct { SQL string; Args []any; FetchSize int; Timeout time.Duration }

type Cursor interface {
    Columns() []Column
    Next(ctx context.Context, max int) ([]Row, error)  // io.EOF when done
    RowsAffected() (int64, bool)
    Close() error
}

type Tx interface { Query(...) ; Commit(ctx) error; Rollback(ctx) error }

type MetadataReader interface {
    Catalogs(ctx) ([]Catalog, error)
    Schemas(ctx, catalog string) ([]Schema, error)
    Objects(ctx, scope Scope, kind ObjectKind, page PageToken, search string) (ObjectPage, error)
    Table(ctx, ref ObjectRef) (TableDetail, error)
    DDL(ctx, ref ObjectRef) (string, error)
    Routine(ctx, ref ObjectRef) (RoutineDetail, error)
    Trigger(ctx, ref ObjectRef) (TriggerDetail, error)
}
```

Optional capabilities use small extra interfaces checked with a type assertion, not a bigger base interface:

```go
type Bulkwriter interface { BulkInsert(ctx, table ObjectRef, cols []string, rows RowSource) (int64, error) }
type KeyValue interface { Scan(...); Get(...); Set(...); Del(...); TTL(...) }
type Explainer interface { Explain(ctx, sql string) (Plan, error) }
```

## 5. Cells and columns

```go
type CellKind uint8
const (CellNull CellKind = iota; CellBool; CellInt; CellFloat; CellDecimal; CellText; CellBytes; CellTime; CellJSON; CellOther)

type Cell struct {
    Kind      CellKind
    Text      string   // canonical text for everything except bool, int, float
    Int       int64
    Float     float64
    Bool      bool
    Truncated bool
    Size      int64    // full size when truncated or bytes
}

type Column struct {
    Name, TypeName string
    Kind     CellKind
    Nullable *bool
    Table    *ObjectRef   // source table when known
    Position int
}
type Row []Cell
```

## 6. Services (public surface, summarised)

```go
type ConnectionService interface {
    List(ctx) ([]ConnectionSummary, error)
    Get(ctx, ConnectionID) (Connection, error)
    Save(ctx, SaveConnection) (Connection, error)      // create or update, stale stamp -> CONFLICT
    Delete(ctx, ConnectionID) error
    Test(ctx, Connection, TestOptions) (TestReport, error)
    Open(ctx, ConnectionID) (ConnectionInfo, error)
    Close(ctx, ConnectionID) error
    OpenSession(ctx, ConnectionID, SessionScope) (SessionInfo, error)
    CloseSession(ctx, SessionID) error
    // groups, import, export, driver files: see API doc
}

type QueryService interface {
    Execute(ctx, ExecuteRequest) (ExecutionInfo, error)
    FetchPage(ctx, ExecutionID, RowRange) (Page, error)
    Cancel(ctx, ExecutionID) error
    CountRows(ctx, CountRequest) (int64, error)
    Explain(ctx, ExplainRequest) (PlanView, error)
    CellValue(ctx, CellRef, Sink) error
}
```

All service methods take `ctx` first, return typed errors from `errs`, and are safe for concurrent use.

## 7. Guard

```go
package guard

type Kind uint8
const (KindRead Kind = iota; KindWrite; KindDDL; KindAdmin; KindUnknown)

type Caller struct{ Type CallerType; Policy AgentPolicy } // ui | mcp | cli | ai-agent | task
type Decision struct { Allow bool; NeedsApproval bool; Reason string; Statements []Classified }

func (g *Guard) Check(ctx context.Context, c Caller, conn domain.Connection, d dialect.Dialect, sql string) (Decision, error)
```

Implementation notes:
- Tokenizer per dialect returns tokens with positions; comments and strings are skipped before keyword checks.
- Classification table maps first keyword and special forms (`WITH`, `EXPLAIN`, `CALL`, `COPY`, `SET`, `USE`, `BEGIN`, `MERGE`, `SELECT ... INTO`, `SELECT ... FOR UPDATE`) to a kind. `SELECT INTO` and `FOR UPDATE` count as `write`.
- Unknown or unparseable input is `KindUnknown`.
- Table-driven tests: 300+ cases at launch, plus a fuzz test that no input makes it panic or return `Allow` for a text containing a write keyword outside a string or comment on a `read-only` connection.

## 8. Events

```go
type Event interface{ EventName() string }
// ConnectionState, TunnelState, QueryStarted, QueryColumns, QueryRows, QueryDone, QueryFailed,
// TaskProgress, TaskState, AIToken, AIToolCall, AIDone, PendingAction, TerminalData, TerminalExit

type Bus interface {
    Publish(Event)                          // never blocks
    Subscribe(names ...string) (<-chan Event, cancel func())
}
```

## 9. Task runner

```go
type TaskRunner struct { workers int; store TaskStore; handlers map[TaskKind]Handler }
type Handler interface { Run(ctx context.Context, t *Task, report func(Progress)) error }
```

Workers read from a queue. A handler must be resumable: it reads its checkpoint from `Task.Checkpoint` (JSON). The runner persists progress every second.

## 10. Store interfaces

Repositories are small interfaces declared in the service that uses them (`conn.Store`, `query.HistoryStore`, ...) and implemented once in `store/`. All SQL is parameterised and lives in `store/sql/*.sql` files embedded in the binary. Schema is in `07-app-store-schema.md`.

## 11. Testing seams

- Fake driver (`driver/fake`) that returns scripted results, errors and delays; used by core tests so no database is needed for most logic.
- Fake clock and id generator injected into services.
- `driver/contract` is the shared suite (14 checks: ping and version, wrong password, metadata walk, value types, 100k-row stream, abandoning a huge result, cancel mid-stream, timeout, one statement at a time, paging, rows affected, error mapping, transactions, read-only session). A driver's test package builds a `contract.Harness` (a session factory and a few dialect statements) and calls `contract.Run`; it runs against real servers in Docker (PostgreSQL, MySQL) and against a temp file (SQLite). Checked to fail on a driver whose read-only mode is broken. Still to add to the suite: type round trip across more types, and a second connection reading uncommitted data.
- `go test -race ./...` is the default test command.
- Fuzz targets: tokenizer, guard, import parsers, bridge frame decoder.

## 12. Build and lint

- Go version pinned in `go.mod` and `toolchain`.
- `golangci-lint` with `govet, staticcheck, errcheck, gosec, revive, depguard, ineffassign, unused`; `depguard` enforces the layer rules in the architecture doc.
- CI command order: `go vet`, lint, `go test -race`, `govulncheck`.
