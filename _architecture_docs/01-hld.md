# DBView: High-Level Design

Status: draft 1, 2026-12-02. Detail lives in `_architecture_docs/` (02 to 09), `_design_docs/` and `_plan_docs/`.

## 1. Purpose and constraints

DBView is a fast, light desktop database client with AI built in. It talks to many databases, has a terminal, and lets the user bring their own AI.

| Constraint | Decision |
|---|---|
| Users | One person, one machine. No accounts, teams or sync. |
| Distribution | Public source on GitHub. Not sold, not packaged for others. |
| Speed | Cold start under 1 s, first query result under 100 ms of driver time, scrolling 1M rows without lag. Targets, measured in Phase 1. |
| Weight | Installed app under 60 MB, idle memory under 250 MB, no Java unless a bridge database is open. |
| AI | Bring your own model. Never required. Never sees credentials. |
| Safety | Read-only by default. Writes need explicit approval. |
| Originality | All code, icons and text are written for this project. |

Non-goals: web or Docker mode, mobile, multi-user permissions, hosted AI, plugin marketplace.

## 2. Context

```
 you ──► DBView app ──► databases (68 kinds, local, remote, cloud)
            │  ▲
            │  └── Claude Code, other MCP clients (via MCP server)
            ├────► AI providers (your API keys, or local models)
            ├────► cloud CLIs for tunnels (aws, az, gcloud, oci)
            └────► OS keychain, local files
```

## 3. Process model

| Process | Language | Lifetime | Job |
|---|---|---|---|
| App | Go + web UI | while open | Core, window, terminal PTYs, MCP server |
| JDBC bridge | Java | per bridge database, started on first connect | Runs vendor JDBC drivers |
| Tunnel helpers | external CLIs | per tunnel | SSH, Session Manager, Bastion |
| CLI `dbview` | Go (same module) | per command | Scripts and agents, calls the same core |

Only one Go module. The app, the CLI and the MCP server are three adapters over one core, so a feature written once works in all three. They are **built together**: each feature ships on every surface where it makes sense (see `_plan_docs/07-surface-matrix.md`). A background `runtime` process (the core without a window) lets the CLI keep tunnels and sessions between commands.

## 4. Architecture

Hexagonal: the core knows nothing about windows, HTTP or the UI.

```
 Adapters (thin)                Core (pure Go)                 Ports out
┌──────────────┐        ┌───────────────────────────┐    ┌────────────────────┐
│ Wails binding│───────►│ ConnectionService         │───►│ Driver (native)    │
│ MCP server   │───────►│ QueryService              │───►│ Driver (jdbc bridge)│
│ CLI          │───────►│ SchemaService / DDL       │    │ Tunnel             │
└──────────────┘        │ DataEditService           │    │ SecretStore        │
   events ◄─────────────│ TransferService (tasks)   │    │ AppStore (SQLite)  │
                        │ AIService + ToolRegistry  │    │ AIProvider         │
                        │ DashboardService          │    │ Terminal (PTY)     │
                        │ DiffService, ERService    │    └────────────────────┘
                        └───────────────────────────┘
```

### Core services

| Service | Owns |
|---|---|
| Connection | saved connections, groups, colours, test, open/close, tunnel start, pooled sessions |
| Query | run, cancel, page, stream rows, explain, history, saved queries, read-only guard |
| Schema | normalised metadata (catalogs, schemas, tables, columns, indexes, keys, views, routines, triggers), DDL read and generate |
| DataEdit | pending row changes, SQL preview, apply in a transaction |
| Transfer | import, export, run SQL file, as background tasks with progress, cancel, resume |
| AI | provider configs, chat sessions, context builder, tool calls, approvals |
| Dashboard | charts and dashboards stored as queries plus options |
| Diff, ER | schema compare and sync SQL, diagram layout |
| Admin | users, grants, active transactions, routine migration |
| Settings | theme, fonts, shortcuts, proxy, terminal, MCP token |

## 5. Database access

One interface, three implementations.

```go
type Driver interface {            // sketch, final shape in LLD
    Open(ctx, cfg) (Session, error)
    Capabilities() Caps            // transactions, schemas, explain, cancel, paging style
    Dialect() Dialect              // quoting, limit syntax, type names, DDL
}
type Session interface {
    Exec(ctx, sql, args) (Rows, error)
    Metadata() MetadataReader
    Close() error
}
```

| Kind | Implementation | Databases |
|---|---|---|
| Wire-compatible family | one native driver plus a dialect per database | 15 PostgreSQL-family, 8 MySQL-family, 2 SQL Server |
| Own native | one adapter each | 18 (Oracle, SQLite, MongoDB, Redis, ClickHouse, ...) |
| JDBC bridge | Java sidecar, JSON-RPC over stdio | 25 (Db2, Hive, Teradata, DM, ...) |

Non-SQL stores (Redis, MongoDB, Elasticsearch) implement the same interface with a `Kind` flag, and the UI switches to a key browser or document view.

JDBC bridge rules:
- Needs Java 17 or newer. If missing, DBView offers to download a trimmed runtime on first use.
- Vendor driver JARs are downloaded on demand or uploaded by you into `~/.dbview/drivers/`. They are never in the repo.
- The bridge returns rows in batches. Large results never sit fully in memory.

## 6. Data and secrets

| Data | Where |
|---|---|
| Connections (without passwords), groups, history, saved queries, dashboards, chat sessions, settings | SQLite file `~/.dbview/app.db` |
| Passwords, SSH keys, API keys, MCP token | OS keychain; fallback is an encrypted file with a key you back up |
| Result sets | memory only, paged, released when the tab closes |
| Driver JARs, runtimes | `~/.dbview/drivers`, `~/.dbview/runtime` |

## 7. Frontend and the contract

- UI: React, TypeScript, Vite, Tailwind, shadcn/ui, lucide icons, own colour tokens.
- Editor: Monaco. Grid: canvas-based virtual grid. Terminal: xterm.js. Charts: ECharts (tree-shaken). ER: React Flow.
- Contract: request and response through Wails bindings; streaming through events (`query.rows`, `ai.token`, `task.progress`, `terminal.data`, `tunnel.state`).
- Types for the contract are generated from the Go structs, so the two sides cannot drift.
- All UI state that survives a restart is stored by the core, not the browser.

## 8. Key flows

**Open a connection.** UI asks Connection. It reads the secret, starts the tunnel if configured, opens the driver, runs a cheap health query, returns a session id.

**Run a query.** UI sends text plus session. Query checks the read-only guard, starts execution, streams the first page, keeps the cursor for scrolling. Cancel uses the driver's cancel, falling back to closing the session.

**Edit data.** The grid holds pending changes. DataEdit builds SQL from primary keys, shows the preview, applies it in one transaction. No key, no edit.

**Ask AI.** AI builds context (selected connection, only the tables relevant to the question, column types), sends it, streams the answer. A generated query goes into the editor as a proposal. The user accepts it. Running it goes through the same guard as any query.

**Agent and MCP.** Tools are `list_connections`, `list_tables`, `describe_table`, `run_query`, `explain`. Each is allowed or denied per connection and mode (read, write, full). Write calls pause for approval in the UI.

**Import or export.** Transfer creates a task, runs it in the background in batches, saves progress so it can resume, and reports through events.

## 9. Security model

1. **Read-only is enforced in layers**: connection flag, a read-only transaction or session where the database supports it, and a parser check that rejects multiple or non-select statements. The best protection is still a read-only database user, and the UI says so.
2. **AI privacy**: schema names and types by default. Sample rows only if you switch it on per connection. Passwords and keys never enter any prompt or log.
3. **Untrusted input**: AI output, imported files, connection files and database contents are never executed without going through the guard.
4. **MCP and CLI**: listen on localhost or a socket only, token required, per-connection allow list.
5. **Production marking**: connections have an environment label; production ones show a coloured bar and default to read-only.
6. **Supply chain**: pinned dependencies, lockfiles committed, drivers checked by hash where the vendor provides one.

## 10. Performance plan

- Metadata loads lazily, one level at a time, and is cached with a refresh button.
- Results stream in pages of about 500 rows. The grid draws only visible cells.
- Long values (BLOB, large text) are fetched on demand.
- Count, explain and metadata calls never block the editor.
- Each long action is cancellable.
- A benchmark script runs in Phase 1 and its numbers go into the README.

## 11. Technology decisions

| # | Decision | Why | Risk and exit |
|---|---|---|---|
| 1 | Go for the core | fast to build, strong database libraries, cloud SDKs | none significant |
| 2 | Wails v3 for the shell | Go-native, small, system webview | Young (stable since late Oct 2026). Core has no Wails imports; swap to Tauri or a local server if it fails |
| 3 | React + TypeScript | your stated frontend, large ecosystem | none |
| 4 | SQLite for app data | one file, no server | none |
| 5 | JDBC bridge in Java | only practical way to reach 25 niche databases | needs Java for those only |
| 6 | Cloud tunnels via official CLIs | least code, reuses your logins | user must have the CLI installed |
| 7 | Monaco over CodeMirror 6 | your decision: same editor as the reference app, and a rich built-in feature set (find, multi-cursor, minimap, diff); we still build SQL completion from metadata | about 5 MB, so it is lazy-loaded; the Spike B budget decides whether it stays |

This is the sign-off point for decisions 2 and 7.

## 12. Repository layout

```
dbview/
  backend/              backend (Go); the Go module `dbview` lives here with go.mod, lint config and bin/
    cmd/dbview-app/     Wails entry
    cmd/dbview/         CLI and MCP server
    core/               services, no UI imports
    driver/ dialect/    driver interface, per-database adapters and SQL dialects
    bridge/             Go client for the Java sidecar; bridge/java/ is the sidecar
    tunnel/             ssh, aws, azure, gcp, oci
    store/              SQLite migrations, secret store
    ai/                 providers, tools
    internal/           CLI adapter, build info, small helpers
    tests/              backend tests, one folder per package (black-box)
    testdata/           compose files for test databases
  frontend/             frontend (React + TypeScript)
    src/                app code; src/bindings is generated from Go
    (the desktop build copies frontend/dist into backend/cmd/dbview-app/web, because a Go module cannot embed files outside itself)
    tests/              frontend tests (Vitest; end-to-end later)
  _architecture_docs/   how the system is structured
  _design_docs/         detailed designs and API
  _plan_docs/           feature list, build, test and parity plans
```

## 13. Testing strategy

| Level | What | Tool |
|---|---|---|
| Unit | dialects, SQL builders, guard, context builder | `go test` |
| Driver contract | one shared suite every driver must pass: connect, metadata, query types, cancel, paging, edit | Go tests with Docker containers |
| Bridge | protocol tests with a fake driver, then real H2 and HSQLDB | Java 17 runtime |
| UI | components, then end-to-end flows in the real app window (`frontend/tests/`) | Vitest, Playwright |
| Parity | every line of `_plan_docs/00-feature-list.md` has a test or a manual check recorded | checklist |

Docker is running on this machine, so local containers cover most families. Cloud and commercial databases stay untested until you have access.

## 14. Build order

| Phase | Content | Doc stage |
|---|---|---|
| 0 | repo, tooling, Wails shell, contract generation | code |
| 1 | PostgreSQL and MySQL drivers, connections, tree, editor, grid, guard | code |
| 2 | JDBC bridge, terminal, MCP, CLI | code |
| 3 | AI | code |
| 4 to 6 | data editing, transfer, diff, ER, dashboards | code |
| 7 | cloud tunnels | code |

Design documents come first: backend design, backend LLD, API list, then frontend design and LLD.

## 15. Open points

- Java is not installed on this Mac. Bridge work needs a JDK 17 or newer (we can use the bundled-runtime approach).
- Rate and cost limits of your AI providers are your own.
- Final licence for the repo (MIT suggested) is yours to choose.
