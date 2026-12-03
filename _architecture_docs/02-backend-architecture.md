# Backend architecture

Refines `01-hld.md` sections 3 to 5. Language: Go 1.25 or newer.

## 1. Principles

| Principle | What it means here |
|---|---|
| Hexagonal | `core/` depends on interfaces only. Drivers, tunnels, stores, AI providers and the UI are adapters. |
| Interfaces live with the consumer | The query service declares the small `Session` interface it needs; drivers satisfy it. No giant shared interface package. |
| Constructor injection, no globals | Every service gets its dependencies in `New...`. One composition root per binary (`cmd/*`). |
| Context everywhere | Each call that can block takes `context.Context` first. Cancelling it stops the work. |
| One owner per goroutine | Whoever starts a goroutine owns its stop. Groups use `errgroup`. No fire-and-forget. |
| Errors are values with codes | `errs.Error` with a stable code, wrapped with `%w`. Adapters translate; core never prints. |
| Default deny | Unknown statement kind, unknown capability or missing policy means blocked. |
| Boring storage | SQLite file, SQL migrations embedded in the binary, parameterised statements only. |

## 2. Layers

```
adapters/        wails  |  mcp  |  cli  |  devhttp (tests only)
   │  validate input, map errors, enforce per-caller policy
core/            services + domain types (no I/O libraries imported)
   │  ports (interfaces declared in core)
infrastructure/  driver/*  bridge  tunnel/*  store  secret  ai/provider/*  term
```

Rules checked by a lint step (`depguard` in golangci-lint):
- `core/...` may not import `driver/`, `store/`, `tunnel/`, `ai/provider/`, `term/`, Wails or any UI package.
- Adapters may import `core` and domain types only.
- `driver/<x>` may not import another driver.

## 3. Runtime objects

```
App
 ├─ Registry            driver id → Driver (68 database types, built at startup)
 ├─ ConnectionManager   connection id → Runtime
 │     Runtime { tunnel, metaConn, sessions map[SessionID]Session }
 ├─ ExecutionTable      execution id → Execution (cursor, buffer, state)
 ├─ EditSessions        edit session id → pending changes
 ├─ TaskRunner          bounded worker pool, persisted task state
 ├─ AgentGateway        MCP + CLI policy enforcement
 ├─ Bus                 typed event bus to adapters
 └─ Store, SecretStore, Settings
```

**Connection runtime.** Opening a connection starts its tunnel (if any), then opens one **metadata connection** for the tree and completion, and creates **sessions** on demand. A session is one pinned database connection owned by a console tab. This keeps `USE db`, temp tables and open transactions working, and means a slow tree load never blocks the editor.

**Limits.** At most 8 sessions per connection and 4 running tasks by default, both in settings. Idle sessions are pinged every 60 s and closed after the configured idle time. Reconnect is attempted once, silently, and the user is told.

## 4. Concurrency rules

1. A session runs one statement at a time. A second `Execute` on a busy session returns `SESSION_BUSY`.
2. Execution state machine: `queued → running → streaming → (done | failed | cancelled)`. Only the execution's own goroutine moves it forward; `Cancel` sets a flag and calls the driver cancel.
3. Rows move pull-based. The first page is produced on `Execute`; later pages are requested by the UI (`FetchPage`). No unbounded channel between driver and UI.
4. Buffers are capped (rows and bytes, both configurable). Past the cap the execution stays open as forward-only and says so.
5. The event bus is non-blocking: each subscriber has a bounded queue; for slow subscribers the bus drops progress events (never row data, which is pulled) and counts the drops.
6. Shutdown: stop accepting calls, cancel executions, wait up to 5 s, close sessions, close tunnels, stop the bridge, flush the store.

## 5. Error model

```go
type Error struct {
    Code      Code   // stable, in the contract
    Message   string // safe to show
    Detail    string // technical, may contain the driver error, never secrets
    Retryable bool
    Cause     error  // not sent over the wire
}
```

Codes: `INVALID_ARGUMENT, NOT_FOUND, CONFLICT, CANCELLED, TIMEOUT, CONN_FAILED, AUTH_FAILED, TUNNEL_FAILED, SESSION_BUSY, SESSION_CLOSED, READONLY_BLOCKED, PERMISSION_DENIED, DATABASE_ERROR, NEEDS_APPROVAL, NOT_SUPPORTED, SYNTAX_ERROR, CONSTRAINT_VIOLATION, NO_PRIMARY_KEY, DRIVER_MISSING, JAVA_MISSING, SECRET_UNAVAILABLE, AI_PROVIDER_ERROR, AI_RATE_LIMITED, TASK_FAILED, INTERNAL`.

Rules: wrap with context at each layer; never compare error strings; map driver errors to codes inside the driver adapter; adapters recover panics and return `INTERNAL` with a correlation id.

## 6. Configuration

One `Config` struct loaded at startup from defaults, then `~/.dbview/config.toml`, then environment. It is validated once; an invalid config stops the app with a clear message. Runtime settings that the user edits live in the store, not in the file.

## 7. Observability

- `log/slog`, JSON to `~/.dbview/logs/dbview.log` (rotated, 10 MB × 5), text to the console in dev.
- Every call gets a request id; logs carry `service`, `method`, `connection`, `duration_ms`, `rows`.
- Redaction: a `slog` handler removes any attribute named `password`, `secret`, `token`, `apiKey` and masks values matching key patterns.
- SQL text is logged at debug level only and is off by default.
- Counters and timings are kept in memory and shown on a diagnostics screen. No telemetry leaves the machine.

## 8. Dependencies (chosen, to be pinned in Phase 0)

| Need | Choice | Note |
|---|---|---|
| App database | `modernc.org/sqlite` | pure Go, no cgo |
| PostgreSQL family | `jackc/pgx` | native protocol, cancel support |
| MySQL family | `go-sql-driver/mysql` | |
| SQL Server | `microsoft/go-mssqldb` | official |
| Oracle | `sijms/go-ora` | pure Go; check 23ai support in Phase 2 |
| Keychain | `zalando/go-keyring` | |
| SSH | `golang.org/x/crypto/ssh` | |
| PTY | `creack/pty` (Unix), ConPTY on Windows | |
| IDs | `google/uuid` (v7) | |
| Tests | `testing`, `testify`, `testcontainers-go` | |
| Lint | `golangci-lint` | `govet, staticcheck, errcheck, gosec, depguard, revive` |

Not verified yet: licence of each package and whether each still builds on the Go version we pin. Phase 0 checks both and records the result.

## 9. Surfaces and the runtime

One core, three entry points (adapters), plus the UI shell:

| Surface | Process | Talks to the core by |
|---|---|---|
| App | `dbview-app` (Wails window) | in-process calls; also serves the control socket when enabled |
| Runtime | `dbview runtime start` (no window) | in-process; serves the control socket |
| CLI command | `dbview <cmd>` | attached: control socket to a running app or runtime; headless: loads the core in its own process |
| MCP server | `dbview mcp serve` or the app's endpoint | in-process or through the socket |

**Control socket**: a Unix domain socket (named pipe on Windows) under `~/.dbview/run/`, mode 0600, with a bearer token stored in the keychain. Messages are the same contract as the UI (JSON, one request and one response, plus an event stream). The CLI picks attached mode if the socket answers.

**Why a runtime**: SSH and cloud tunnels, logins and the bridge JVM take seconds to start. A script or agent that runs fifty commands should pay that once. The runtime exits when stopped or after an idle timeout (default 30 minutes, setting).

**Surface rule**: a new core method must say, in `_plan_docs/07-surface-matrix.md`, which surfaces expose it and why any is missing. UI-only features (grid editing, ER layout, presentation mode) stay UI-only; destructive connection management stays off MCP.

**Test rule**: CLI commands are the first integration tests of any new core feature; the UI is added on top of a core that already passes them.
