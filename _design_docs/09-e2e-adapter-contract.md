# UI to backend contract and the end-to-end adapter

Status: contract **v1** of the adapter, written before the code so the UI can build against it. Based on `03-backend-api.md` (conventions, error shape, event names) and narrowed to what exists now. Anything not listed here is not built yet; the UI must not call it. Methods are added, never renamed, so this file only grows.

## 1. One API, two transports

The UI calls typed methods through one client. The same Go service structs (package `dbview/internal/app/api`) serve both transports, so there is nothing to keep in step.

| | Desktop (Wails) | End-to-end test (adapter) |
|---|---|---|
| Binary | `backend/bin/dbview-app` (`make app`) | `backend/bin/dbview-e2e` (`make e2e-adapter`, build tag `e2e`) |
| Call | generated Wails binding | `POST /rpc/<Service>.<Method>`, JSON body, JSON response |
| Events | `Events.On(name)` | `GET /events` (server-sent events) |
| Data | `~/.dbview` (or `DBVIEW_HOME`) and the system keychain | a fresh temp folder and an in-memory secret store |
| Window | yes | none; the browser (Playwright) loads the frontend from the adapter |

What the UI imports (the UI agent already wrote `src/api/http.ts` and `src/api/core.ts` against this contract):

| File | Content | Written by |
|---|---|---|
| `frontend/src/bindings/dbview/internal/app/api/*.ts`, `.../app/models.ts`, `.../core/**/models.ts` | generated Wails bindings and **types of every request, response and event payload** (`make bindings`) | generator |
| `frontend/src/bindings/events/index.ts` | event name constants | generator |
| `frontend/src/api/wails.ts` | `createWailsTransport(toError)`: the desktop transport, same shape as `http.ts` (`call(method, request, signal?)`, `subscribe(names, handler)`) | app-api |

The UI's `createCoreApi(transport)` works over either transport; `selectApi()` in `src/api/index.ts` picks it: e2e mode (`vite --mode e2e`) uses `httpTransport`, the production bundle uses `createWailsTransport(toCoreError)`. `method` is always the contract name, `"QueryService.Execute"`.

- A call takes exactly one request object (send `{}` when there are no fields) and resolves to the response object. An `AbortSignal` cancels the call on the server (the Go `ctx` is cancelled).
- Every failed call is a `{code, message, ...}` body (section 4); over Wails it arrives as the `cause` of the rejection and `wireErrorOf` extracts it. Anything else that is thrown (lost bridge) is not a contract error; treat it as `INTERNAL`.
- `make bindings` also runs `scripts/bindings-post.mjs`, which turns generated TypeScript `enum`s into const objects plus union types (the UI's `erasableSyntaxOnly` rule). Generated models have `field | null` for Go slices and pointers: treat `null` as absent (the server never sends `null` for the lists in this contract, except where a type says `| null` in section 3).

## 2. Wire rules

| Topic | Rule |
|---|---|
| Names | JSON keys are camelCase exactly as written below. Unknown request fields are rejected with `INVALID_ARGUMENT` (so a typo cannot be silently ignored). Missing fields take the default stated. |
| Ids | UUIDv7 strings (`connectionId`, `sessionId`, `executionId`). |
| Time | ISO 8601 UTC strings; durations are integers in milliseconds. |
| Secrets | A password is only ever in a request (`secret`). Responses carry `hasSecret: true` and nothing else. |
| Cells | A row is an array of JSON scalars, one per column, in column order: `null`, `true/false`, number, or string. Integers beyond 2^53 and `NaN`/`Infinity` arrive as strings. Decimals, times, JSON, and bytes (`\x` plus hex) are strings. The column `kind` (`null bool int float decimal text bytes time json other`) says how to read a string. Cells longer than 64 KiB are cut; the page lists them in `truncated`. |
| Lists | `{items: [...]}`; never a bare array. Lists are complete (no paging) unless the method says so. |
| Empty | Empty lists are `[]`, never `null`. Absent optional fields are omitted. |

## 3. Services and methods

`R` read-only and repeatable, `W` changes something.

### 3.1 SystemService

| Method | Request | Response |
|---|---|---|
| GetAppInfo R | `{}` | `{version, commit, contractVersion, os, arch, dataDir}` |
| UIReady W | `{ui: string, text?: string}` | `{}`. The UI calls it once after first render with a short label (and optionally `document.body.innerText`); the backend writes it to the log. This is how the window check proves the page ran. |

### 3.2 ConnectionService

```ts
ConnectionInput = { id?: string, name: string, typeId: string, color?: string, environment?: string,
  mode?: "read-only"|"ask"|"full", host?: string, port?: number, database?: string, user?: string,
  options?: Record<string,string>, tls?: "disable"|"prefer"|"require"|"verify-full" }
ConnectionView  = { id, name, typeId, color, environment, mode, host, port, database, user, options, tls,
  hasSecret: boolean, state: "closed"|"open", createdAt, updatedAt }
SessionInfo     = { sessionId, connectionId, catalog, schema, product, serverVersion, openedAt }
```

Defaults when omitted on save: `environment` "dev", `mode` "read-only", `tls` "prefer", `port` the type's default. For file-based types (`sqlite`) `database` is the file path and host/port/user are empty.

| Method | Request | Response | Notes |
|---|---|---|---|
| ListConnections R | `{}` | `{items: ConnectionView[]}` | ordered by name |
| GetConnection R | `{id}` | `ConnectionView` | `NOT_FOUND` |
| SaveConnection W | `{connection: ConnectionInput, secret?: string, clearSecret?: boolean, updatedAt?: string}` | `ConnectionView` | create when `connection.id` is empty; `secret` absent keeps the stored password, `clearSecret` removes it; `updatedAt` set and stale gives `CONFLICT`; a duplicate name gives `CONFLICT` |
| DeleteConnection W | `{id}` | `{}` | closes its sessions, removes the stored password |
| TestConnection R | `{connection: ConnectionInput, secret?: string}` | `{ok, steps: [{name, ok, durationMs, message?}], server?: {product, version}, error?: ErrorBody}` | a failed test is a normal response with `ok: false`, not a rejected call; with `connection.id` set and no `secret` the stored password is used |
| OpenConnection W | `{id}` | `{connectionId, state: "open", product, serverVersion, sessionId}` | opens the connection's **metadata session** (use its `sessionId` for every SchemaService call of the explorer; never run queries on it). Idempotent. Emits `connection.state`. |
| CloseConnection W | `{id}` | `{}` | closes the metadata session and every console session of the connection |
| OpenSession W | `{connectionId, catalog?: string, schema?: string}` | `SessionInfo` | one per SQL console tab. A session is bound to one database (`catalog`); to look into another database open another session. |
| CloseSession W | `{sessionId}` | `{}` | cancels and releases its executions first |
| SetSessionScope W | `{sessionId, catalog?: string, schema?: string}` | `SessionInfo` | like USE; same `sessionId`; `SESSION_BUSY` while a statement is running |
| ListDatabaseTypes R | `{}` | `{items: [{id, name, defaultPort, dialect, fileBased}]}` | what the New Connection form offers |
| SetTunnelSecret W | `{connectionId, secret}` | `{}` | write-only SSH password or key passphrase of the connection's tunnel (`tunnel.*` options, see `_architecture_docs/07-tunnel-architecture.md`); an empty `secret` removes it. Call it after `SaveConnection`. |
| GetAgentPolicy R | `{connectionId}` | `{connectionId, policy}` | what AI agent mode and MCP clients may do on the connection: `none` (default), `read` or `write-with-approval`. `NOT_FOUND`. Stored on the connection, so deleting it or `/e2e/reset` removes it. |
| SetAgentPolicy W | `{connectionId, policy}` | `{connectionId, policy}` | an unknown `policy` is `INVALID_ARGUMENT`. Allowing writes approves nothing: each write still waits in `ApprovalService`. Without `read` or higher, `SendMessage` in agent mode is refused by the core. |
| TrustHostKey W | `{connectionId?, host, fingerprint}` | `{host, fingerprint, connection?: {connectionId, state, product, serverVersion, sessionId}}` | the "trust this SSH server" answer, see below |
| ListGroups R | `{}` | `{items: GroupView[]}` | `GroupView = {id, name, color, collapsed, position, connections}`; in tree order. Groups are flat (no nesting). |
| SaveGroup W | `{id?, name, color?, collapsed?}` | `GroupView` | create (no `id`) or change; names are unique ignoring case (`CONFLICT`); `color` is a swatch name or `#rrggbb` (`INVALID_ARGUMENT`) |
| DeleteGroup W | `{id}` | `{}` | its connections stay and become ungrouped |
| SetGroupCollapsed W | `{id, collapsed}` | `GroupView` | the folded state of the tree; survives a restart |
| MoveItems W | `{ids: string[], groupId?, beforeId?}` | `{}` | `ids` are all connections (put into `groupId`, empty for none) or all groups (reordered); `beforeId` is the item to put them before, empty for the end. The order is stored (drag and drop). Mixed ids are `INVALID_ARGUMENT`. |
| SetConnectionColor W | `{id, color}` | `ConnectionView` | |
| DuplicateConnection W | `{id, name?}` | `ConnectionView` | copies the settings, the password and the tunnel password into the same group; an empty `name` is "Copy of <name>" (numbered when taken); a taken name is `CONFLICT` |

Add-only fields (round 2): `ConnectionInput.groupId` (applied on create; an unknown group is `NOT_FOUND` before anything is saved; use `MoveItems` to change it later), `ConnectionView.groupId` and `position`, `TestConnection` request `tunnelSecret?: string` (the SSH password or passphrase typed in the form and not saved). `ListConnections` is ordered by `position`, then name. **F8 rule for the tunnel:** a `TestConnection` for a saved connection whose tunnel settings changed, with a saved tunnel password and no typed `tunnelSecret`, is `INVALID_ARGUMENT` (`detail: "field: tunnelSecret"`); saving a changed tunnel drops the saved tunnel password, like the database password.

**Unknown SSH server.** A host that is not in `<home>/known_hosts` is refused (by `OpenConnection`, `OpenSession`, `TestConnection`) with `TUNNEL_FAILED` and `nextAction: "trust_host_key"`. `detail` is exactly `"<host:port> <key type> <fingerprint>"`, for example `127.0.0.1:55438 ssh-ed25519 SHA256:abc...`. In `TestConnection` the same body is `error`. The UI shows the fingerprint and asks. On "trust" it calls `TrustHostKey` with the `host` and `fingerprint` it showed. With `connectionId` the connection is opened again (like `OpenConnection`) and the answer carries `connection`; without it the agreement waits 2 minutes for the caller's next attempt (the form's "Test"). The agreement is for exactly that fingerprint and is used once: the key is then written to `known_hosts`. A server that presents another key is refused again with `trust_host_key` and the new fingerprint; a changed key of a known host is refused with `TUNNEL_FAILED` and no `nextAction` (never trustable from the UI). `fingerprint` must start with `SHA256:` (`INVALID_ARGUMENT`).

### 3.3 SchemaService

All methods take a `sessionId` (normally the metadata session from `OpenConnection`). If that session is busy streaming a result the call fails fast with `SESSION_BUSY`; that cannot happen on the metadata session.

| Method | Request | Response |
|---|---|---|
| ListCatalogs R | `{sessionId}` | `{items: [{name}]}` (databases on the server) |
| ListSchemas R | `{sessionId, catalog?}` | `{items: [{name, system}]}`; `catalog`, when set, must equal the session's, else `INVALID_ARGUMENT` with `nextAction: "open_session"` |
| ListCatalogSchemas R | `{sessionId, catalog}` | `{items: [{name, system}]}`; the schemas of any database of the server, so the explorer lists every database with its schemas (opens a short read-only session on that database; a missing database is `CONN_FAILED`) |
| ListObjects R | `{sessionId, catalog?, schema?: string, kind: ObjectKind, search?: string}` | `{items: ObjectRef[]}`; empty `schema` means the session's default; `catalog` looks into another database; `search` is a case-insensitive substring; a kind the database does not have is an empty list |
| GetTable R | `{sessionId, ref: ObjectRef}` | `TableDetail` (below); `ref.catalog` looks into another database |
| GetDDL R | `{sessionId, ref: ObjectRef}` | `{ref, sql, source: "server"\|"catalog"}`; any kind; `NOT_FOUND` for a missing object, `NOT_SUPPORTED` with a hint where the database cannot write it |
| SearchObjects R | `{sessionId, catalog?, schema?, text, kinds?: ObjectKind[], columns?: bool, limit?: int}` | `{matches: [ObjectRef + column?], truncated}`; `text` is a case-insensitive substring of the name; with `columns` also tables and views that have such a column; default kinds are table, view, materialized_view, sequence, function and procedure |

`ObjectKind = table | view | materialized_view | sequence | function | procedure | trigger | index | type`.
`ObjectRef = {catalog?, schema?, name, kind, table?, args?}`: `table` names the table of a trigger or an index, `args` tells overloaded routines apart (PostgreSQL identity arguments).

`TableDetail = {ref, columns, primaryKey, indexes, foreignKeys, uniques, checks, comment?, owner?, engine?, charset?, collation?, stats?}`. The lists are always arrays (empty when none). A value the database does not have is absent, never invented.

- column: `{position, name, typeName, nullable, default?, comment?, autoIncrement?, identity?: "always"\|"by default", generated?: {expression, stored}}`
- index: `{name, columns[], unique, primary, method?, where?, include[], visible?}`; an expression column is its text; the primary key is listed as an index (SQLite lists none for an `INTEGER PRIMARY KEY`, which is the rowid)
- foreign key: `{name, columns[], refSchema, refTable, refColumns[], onUpdate?, onDelete?, deferrable, initiallyDeferred}`
- unique `{name, columns[]}`, check `{name, expression}`
- stats: `{rowEstimate?, dataBytes?, indexBytes?, created?, updated?}`

### 3.4 QueryService

```ts
Column = { position: number, name: string, typeName: string, kind: CellKind,
  schema?: string, table?: string, sourceName?: string }   // source of the column, set for a plain single-table SELECT (add-only)
ExecutionInfo = {
  executionId, sessionId, statementIndex: number /* 1-based */, statementCount: number,
  sql: string, kind: string /* select|insert|update|delete|ddl|admin|... from the Guard */,
  mode: "streamed"|"paged", pageSize: number,
  status: "queued"|"running"|"streaming"|"done"|"failed"|"cancelled",
  columns: Column[],              // empty until the result header arrives
  rowsBuffered: number,           // rows held on the server so far (absolute: includes evicted rows)
  hasMore: boolean,               // more rows exist than rowsBuffered (cursor open, or a cap was hit)
  forwardOnly: boolean,           // old rows were dropped; FetchPage before `firstAvailableRow` fails
  firstAvailableRow: number,
  rowCount?: number, rowsAffected?: number, durationMs?: number,   // set when status is done
  error?: ErrorBody                                                // set when status is failed or cancelled
}
Page = { executionId, firstRow: number /* 0-based */, rows: Cell[][], truncated: {row, col, size}[],
  hasMore: boolean, forwardOnly: boolean, rowsBuffered: number, page?: number /* paged mode, 1-based */ }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| Execute W | `{sessionId, sql, mode?: "streamed"\|"paged", pageSize?: number, approved?: boolean, continueOnError?: boolean}` | `{executions: ExecutionInfo[]}` | The Guard checks the whole script first. A blocked script rejects with `READONLY_BLOCKED`; one that needs confirmation rejects with `NEEDS_APPROVAL` (`risk`, `nextAction: "confirm"`): show a confirm dialog and send again with `approved: true`. On success one execution per statement is returned (status `queued`) and the work runs in the background; progress arrives as events. Any execution still held by the same session is released first. |
| GetExecution R | `{executionId}` | `ExecutionInfo` | the source of truth after a reconnect or a dropped event |
| FetchPage R | `{executionId, from: number, count: number}` | `Page` | streamed mode. `from` is a 0-based row; `count` 1 to 5000. Waits (up to the call's lifetime) until the rows exist or the result ends. Asking for rows is what makes the server read further (back-pressure, see below). |
| GetPage R | `{executionId, page: number}` | `Page` | paged mode only; `page` from 1; runs the statement again with limit and offset; `SESSION_BUSY` if the session is running something else |
| Cancel W | `{executionId}` | `{}` | idempotent; stops the statement on the server; the session stays usable |
| CloseExecution W | `{executionId}` | `{}` | frees the buffer and the cursor; idempotent |
| ListHistory R | `{connectionId?, limit?, search?, status?, kind?, caller?, since?, until?, cursor?}` | `{items: HistoryEntry[], nextCursor?}` | newest first; `limit` 1 to 1000, default 50. Filters combine (all must match): `search` matches the SQL, connection name or error message ignoring case (`%` and `_` are literal); `status` ok\|failed\|cancelled\|blocked; `kind` query\|admin\|task\|agent; `caller` ui\|cli\|mcp\|agent\|task; `since` inclusive and `until` exclusive (ISO 8601). `nextCursor` is set when more entries match; send it as `cursor` for the next page. `durationMs` is the time the server spent on the statement (open, run and reading rows the caller asked for), not the time the result sat open. `HistoryEntry` is the core type: `{id, at, connectionId, connectionName, catalog?, schema?, kind, sql, status, durationMs, rows?, errorCode?, errorMessage?, caller}` |
| CountRows R | `{executionId, mode?: "auto"\|"exact"\|"estimate", capRows?, countId?, timeoutMs?}` | `{count, precision: "exact"\|"estimate"\|"atLeast", durationMs, pageSize, lastPage}` | the total of a result's statement, on its own read-only session, so paging is never held up. `auto` (default) counts exactly up to `capRows` (default 100000), then returns the planner's estimate (PostgreSQL, MySQL, MariaDB) or `atLeast`. `estimate` is `NOT_SUPPORTED` on other databases. `lastPage` is the page to jump to. `countId` (any text up to 100 characters) lets `CancelCount` stop it; a cancelled count is `CANCELLED`. |
| CancelCount W | `{countId}` | `{}` | stops a running `CountRows` on the server; an unknown or finished id is not an error |
| GetCellValue R | `{executionId, row, col, sink?: "memory"\|"file", path?}` | `{kind, text?, size, path?, source, stale?}` | the whole value of one cell (`row` absolute as in `FetchPage`). A cell that was not cut comes from the result; a cut one is read again by primary key from its source table (`source: "primary-key"`; `stale: true` when the value now has another length than the grid's copy, so the row was edited; a deleted row is `NOT_FOUND`). It is `NOT_SUPPORTED` with the reason when the result has no single source table, the table has no primary key or the key is not in the result. `memory` (default) returns `text` (bytes as `\x` hex) up to 16 MiB, larger is `NOT_SUPPORTED`; `file` writes `path` (absolute, existing folder, must not exist, mode 0600, removed again on failure) and returns it. |
| FormatSQL R | `{sql, sessionId?, typeId?}` | `{sql}` | lays the SQL out with the rules of the session's database (or the type); never changes strings, quoted names or comments; fails rather than return SQL that might mean something else. One of `sessionId` and `typeId` is needed. |
| Explain R | `{sessionId, sql, analyze?, approved?}` | `{analyze, text, tree?, treeNote?}` | one statement. `text` is the plan as the server prints it; `tree` (`{name, detail, cost?, rows?, ..., children}`) is set for PostgreSQL, MySQL and MariaDB where the server gives JSON, else `treeNote` says why. `analyze` runs the statement, so a write needs `approved` like the write itself (`NEEDS_APPROVAL`); SQLite has no ANALYZE (`NOT_SUPPORTED`). The Guard sees the statement as a UI call. |
| ListSavedQueries R | `{connectionId?, scope?: "all"\|"connection"\|"global"\|"available"}` | `{items: SavedQuery[]}` | `SavedQuery = {id, connectionId?, connectionName?, folder?, name, sql, createdAt, updatedAt}`; ordered by folder, then name. `all` with a connection is that connection's; `connection` is queries tied to a connection; `global` is queries for every connection; `available` is the connection's own plus the global ones. |
| SaveQuery W | `{id?, connectionId?, folder?, name, sql, overwrite?}` | `SavedQuery` | an empty `connectionId` saves it for every connection; the same name in the same folder and scope is `CONFLICT` unless `overwrite`; `id` replaces that query. Kept in the app database (survives a restart). |
| RenameSavedQuery W | `{id, name}` | `SavedQuery` | `CONFLICT` for a taken name in the folder |
| MoveSavedQuery W | `{id, folder}` | `SavedQuery` | an empty `folder` is the top level |
| DeleteQuery W | `{id}` | `{}` | |

Statement rules the UI relies on:

- A script runs one statement at a time, in order. `executions[i]` is statement i+1.
- Only the **last** statement keeps a live cursor for scrolling. Earlier statements read up to 1,000 rows, then close (`hasMore: true`, `status: "done"`).
- If a statement fails and `continueOnError` is not set, the later ones finish as `cancelled` with `error.code = "CANCELLED"` and `error.detail = "skipped: statement N failed"`.
- A statement with no result columns (INSERT, DDL) is `done` with `rowsAffected` (when known) and no rows.
- Paged mode needs a single SELECT; otherwise `INVALID_ARGUMENT`. Page 1 comes by events like a streamed first page; the cursor is then closed. `hasMore` means a next page exists.

### 3.5 WorkspaceService

| Method | Request | Response |
|---|---|---|
| GetWorkspaceState R | `{}` | `{state: object \| null, revision: number, updatedAt?: string}` (`state: null` and `revision: 0` when nothing was saved) |
| SaveWorkspaceState W | `{state: object, baseRevision?: number}` | `{revision: number, updatedAt: string}` |

`state` is a JSON object the UI owns completely (open tabs, editor text, layout, last result positions; put a `schemaVersion` number inside it). The backend only checks that it is an object of at most 8 MiB. `baseRevision` set and not equal to the stored revision gives `CONFLICT`. The theme is **not** in here; it is a setting. Saves are meant to be debounced by the UI (about 500 ms); the store write is one row.

### 3.6 SettingsService

```ts
Settings = { theme: "system"|"light"|"dark", editorFontSize: number /* 8-40, default 13 */,
  defaultPageSize: number /* 1-5000, default 200 */ }
```

| Method | Request | Response |
|---|---|---|
| Get R | `{}` | `Settings` (defaults filled in) |
| Update W | `{patch: Partial<Settings>}` | `Settings` (after the change); out-of-range values give `INVALID_ARGUMENT` with `detail: "field: <name>"` |

`defaultPageSize` is used by `Execute` when `pageSize` is omitted.

Add-only (round 2): `Get` and `Update` also return `pageSizeOptions: number[]` (50, 100, 200, 500, 1000, 2000, 5000: what the result toolbar offers; `defaultPageSize` may be any size from 1 to 5000). `editorFontSize` and the editor option `editor.fontSize` are one value: either call changes both.

```ts
SettingEntry   = { key, kind: "int"|"float"|"bool"|"enum"|"text"|"duration"|"shortcut", default, value, source: "default"|"stored",
  group?, title?, description, choices?: string[] }
ShortcutEntry  = { id: "editor.run", title, scope: "global"|"workspace"|"editor"|"results", default, binding, custom: boolean }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| ListShortcuts R | `{}` | `{items: ShortcutEntry[]}` | the 42 rebindable commands in menu order. A binding is written `Mod+Shift+K` (Mod is Command on macOS and Control elsewhere; modifiers in the order Mod, Ctrl, Alt, Shift; a bare key only for F1 to F24, Enter, Backspace, Delete and Escape); `""` means none. |
| SetShortcut W | `{id, binding, force?}` | `{shortcut: ShortcutEntry, unbound: string[]}` | `binding` is normalised ("cmd+shift+k" gives `Mod+Shift+K`); a bad binding is `INVALID_ARGUMENT`, an unknown id `NOT_FOUND`. Two commands conflict when the binding is equal and their scopes are equal or either is global: `CONFLICT` naming the other command, unless `force`, which unbinds it and lists its id in `unbound`. An empty `binding` unassigns. |
| ResetShortcuts W | `{id?}` | `{items: ShortcutEntry[]}` | one shortcut, or all when `id` is empty |
| ListEditorSettings R | `{}` | `{items: SettingEntry[]}` | 17 options: `editor.theme`, `fontFamily`, `customFont`, `fontSize`, `lineHeight`, `tabSize`, `lineNumbers`, `minimap`, `wordWrap`, `folding`, `lineHighlight`, `keywordCase`, `qualifiedCompletion`, `continueOnError`, `tableDdl`, `acceptKey`, `stickyScroll` |
| SetEditorSetting W | `{key, value}` | `{items: SettingEntry[]}` | the value is text (`true`, `14`, `upper`); validated by kind, range and choices (`INVALID_ARGUMENT`, `detail: "field: <key>"`) |
| ResetEditorSettings W | `{key?}` | `{items: SettingEntry[]}` | one option, or all when `key` is empty |

The CLI reads and writes the same keys: `dbview settings get|set|unset editor.fontSize` and `shortcut.<id>`.

### 3.7 AIService

Bring-your-own-model chat and the agent (`backend/ai`). **API keys are write-only**: they go in through `SaveProvider` and no response contains one (`hasKey` says whether one is stored). A generation streams as `ai.*` events (section 5); the call that starts it returns at once.

```ts
ProviderConfig = { id, kind: "anthropic"|"openai-compatible"|"gemini", name, baseUrl?, defaultModel?, hasKey: boolean,
  options: { effort?, thinking?, maxTokens?, maxRetries? ... }, isLocal: boolean, updatedAt }
Chat = { id, title, connectionId?, providerId?, model, createdAt, updatedAt }
StoredMessage = { id, chatId, seq, role: "user"|"assistant"|"tool", text, usage, stopReason?, createdAt }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| ListProviders R | `{}` | `{items: ProviderConfig[]}` | |
| SaveProvider W | `{provider: ProviderConfig, apiKey?: string, clearKey?: boolean}` | `ProviderConfig` | empty `provider.id` creates; `apiKey` absent or empty keeps the stored key, `clearKey` removes it; `INVALID_ARGUMENT` names the field |
| TestProvider R | `{providerId}` | `{ok, message, models?}` | a failed test is a normal answer with `ok: false`; `NOT_FOUND`, `SECRET_UNAVAILABLE` are errors |
| DeleteProvider W | `{providerId}` | `{}` | also removes the key; a missing id is fine |
| ListModels R | `{providerId}` | `{items: [{id, name?}]}` | |
| SendMessage W | `{chatId?, providerId, model?, effort?, connection?, intent?, text, tables?, editorSql?, lastError?, mode?, presetId?}` | `{chatId, messageId}` | `intent`: `text_to_sql explain_sql optimize_sql fix_error rewrite_sql make_chart free_chat` (default). `connection` is a name or id; `mode` `chat` (default) or `agent` (needs a connection; tools run within the connection's agent policy, writes wait for approval). Empty `chatId` starts a chat. `ai.*` events carry `chatId` and `messageId`; none arrives before this call returns. |
| CancelGeneration W | `{messageId}` | `{}` | ends with `ai.failed` `CANCELLED`; a message that already ended is fine |
| ListChats R | `{limit?}` | `{items: Chat[]}` | newest first |
| GetMessages R | `{chatId}` | `{items: StoredMessage[]}` | |
| RenameChat W | `{chatId, title}` | `{}` | 1 to 200 characters |
| DeleteChat W | `{chatId}` | `{}` | |
| SearchChats R | `{query, limit?}` | `{items: [{chatId, chatTitle, messageId, role, excerpt}]}` | empty query is `INVALID_ARGUMENT` |
| GetSentContext R | `{messageId}` | `{text}` | the exact text sent to the model for that answer; `NOT_FOUND` when none is recorded |
| GetUsage R | `{chatId}` | `{inputTokens, outputTokens, cacheReadTokens?, cacheWriteTokens?}` | |

Not built: presets (`ListPresets` and friends; `presetId` works for presets that exist), per-connection context limits (`ai.Service.SetContextPolicy` has no binding), attachments, `ApproveAction` with edited SQL (approve or reject the exact statement shown instead).

### 3.8 ApprovalService

The queue of statements an agent wants to run and a person must allow. Requests come from the AI agent (`mode: "agent"`) and from MCP clients in another process; both appear here. An approval is for one statement on one connection, is used once, and expires 5 minutes after the request.

```ts
Approval = { id, connectionId, connectionName, database?, schema?, sql, kind?: "write"|"ddl"|"admin"|"unknown", reason?, caller,
  status: "pending"|"approved"|"rejected"|"expired"|"used", createdAt, expiresAt, decidedAt?, decidedBy?, usedAt? }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| List R | `{status?, limit?}` | `{items: Approval[]}` | newest first, default 50; stale ones are expired on the way |
| Get R | `{id}` | `{approval, trail: [{approvalId, at, event, actor, detail?}]}` | `NOT_FOUND` |
| Approve W | `{id}` | `Approval` | lets exactly the shown statement run once; recorded as decided by `ui`; `CONFLICT` when already decided or expired |
| Reject W | `{id}` | `Approval` | same errors |

### 3.10 DDLService

Schema changes as plans. Nothing runs from `Plan`; `Apply` runs the plan whose fingerprint was reviewed, through the Guard, as DDL. The AI agent and MCP have no access to this service. Types below are in `backend/core/ddl`.

```ts
Spec = { action: "create_database"|"drop_database"|"create_schema"|"drop_schema"|"create_table"|"alter_table"|"drop_table"|"truncate_table"|"rename_table"|"copy_table"
  |"create_view"|"replace_view"|"drop_view"|"create_routine"|"replace_routine"|"drop_routine",
  database?, schema?, name?, newName?, table?: Table, withData?, cascade?, ifNotExists?, charset?, collation?,
  definition?, routine?: "function"|"procedure"|"trigger", onTable?, arguments? }   // unknown JSON fields are INVALID_ARGUMENT
Table = { name, schema?, comment?, engine?, charset?, collation?, columns: Column[], primaryKey?: {name?, columns}, uniques?, checks?, foreignKeys?, indexes? }
Column = { name, from?, type, length?, precision?, scale?, native?, notNull?, default?, identity?, comment? }   // from renames the column
Step = { sql, purpose, kind, risks?: [{level: "info"|"warning"|"destructive", code, text}], check?, passthrough? }
Plan = { action, connection, database?, schema?, dialect, server: {product, version}, steps: Step[], transactional, empty, destructive,
  warnings?: string[], dependencies?: [{kind, name, detail}], approval: {verdict: "allow"|"needs-approval"|"block", reason?, code?}, fingerprint }
Applied = { plan: Plan, steps: [{index, sql, status: "ok"|"failed"|"rolled_back"|"skipped", durationMs, rowsAffected?, errorCode?, errorMessage?}], completed, failed, rolledBack }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| ListTypes R | `{connectionId, database?}` | `{items: [{id, label, takes?, native}]}` | the 17 portable types and what each becomes on this database; SQL Server and Oracle are `NOT_SUPPORTED` |
| GetTable R | `{connectionId, database?, schema?, name}` | `Table` | the current structure in the shape `Plan` takes; planning it unchanged gives an empty plan; `NOT_FOUND` |
| ListObjects R | `{connectionId, database?, schema?, kind}` | `{items: [{schema, name, kind, table?, arguments?}]}` | `kind` is view, function, procedure or trigger |
| GetDefinition R | `{connectionId, database?, schema?, kind, name, arguments?, onTable?}` | `{schema, name, kind, table?, arguments?, sql, select?}` | the CREATE text; `select` is the query of a view, for editing |
| Plan R | `{connectionId, spec}` | `Plan` | alter_table is a diff between the database and `spec.table`; SQLite rebuilds the table in one transaction; `INVALID_ARGUMENT` names the field |
| Apply W | `{connectionId, spec, fingerprint, approved?}` | `{result: Applied, error?}` | `fingerprint` is required (`INVALID_ARGUMENT`) and must equal the one `Plan` returned (`CONFLICT`: plan again). `READONLY_BLOCKED` on a read-only connection, `NEEDS_APPROVAL` on an ask connection without `approved: true`. A failing step is not a failed call: `result.steps` says which step failed and what ran, `rolledBack` says whether a transaction undid it, and `error` holds the failure. PostgreSQL and SQLite plans run in one transaction; MySQL and MariaDB commit each statement (the plan says so) |

### 3.9 Not built yet

Groups, import and export of connections, driver files, `CountRows`, `Explain`, transactions, `FormatSQL`, `SplitStatements`, `GetCellValue`, data editing, saved queries, text folders, MCP settings, terminal, file pickers. Calling one of them rejects with `NOT_FOUND` (unknown method). They will be added as new methods.

### 3.10 DataEditService

Edits rows of one table: changes are staged in memory, previewed as exact SQL, then written in one transaction (all or nothing). Everything is checked by the Guard as the `ui` caller; a `read-only` connection never writes, an `ask` connection needs `confirm: true`. A staged edit lives in the app process (at most 50 open, dropped after an hour idle, `Discard` frees it).

```ts
Change = { op: "update"|"insert"|"delete",
  key?: {[column]: json},   // update, delete: the values of the key columns that find the row
  old?: {[column]: json},   // update, delete: values last seen in other columns; they go into the WHERE, so a row changed meanwhile is refused (CONFLICT)
  set?: {[column]: json} }  // update: new values; insert: the row (omitted columns take their default)
// values: null = NULL, "" = empty string, numbers keep every digit (2^53+ as a string or number), bytes "\x"+hex,
// {"$default": true} = DEFAULT, JSON columns take any JSON, array columns (PostgreSQL) take a JSON array
EditInfo = { id, connectionId, table: {ref, columns: [{name,type,nullable,default?,identity,generated,always}], primaryKey, uniqueKeys},
  keyColumns, keySource?: "primary key"|"unique key"|"chosen columns", risk?, readOnlyReason?, mode, changes: Change[], warnings }
PreviewRow = { change, op, sql, args: Cell[], display, expect, matches?, status: "ok"|"missing"|"ambiguous", message? }
Preview = { editId, rows: PreviewRow[], verdict: "allow"|"needs-approval"|"block", reason?, ready, warnings? }
RowResult = { change, op, status: "ok"|"missing"|"ambiguous"|"failed"|"rolled-back"|"skipped", rowsAffected, error?: {code, message} }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| Open W | `{executionId}` or `{sessionId?, connectionId, catalog?, schema?, table}` or `{connectionId, sql}` | `EditInfo` | reads the table's keys; from an execution the source table is the result's own (`Column.table`), so an expression or join result is `NOT_SUPPORTED`; a view is `NOT_SUPPORTED`; `NOT_FOUND` for no table. Key: primary key, else the first unique key over NOT NULL columns, else `keyColumns` is empty, `readOnlyReason` says why, and update/delete are refused until `SetKey` |
| SetKey W | `{editId, columns, acceptRisk?}` | `EditInfo` | a key that is not primary or unique needs `acceptRisk: true` (else `NO_PRIMARY_KEY`); staged updates and deletes are dropped |
| Stage W | `{editId, changes}` | `EditInfo` | all or none: one bad change (`INVALID_ARGUMENT`, `NO_PRIMARY_KEY`) stages nothing; at most 10,000 changes per edit; an update that sets every column to its old value is dropped with a warning |
| Unstage W | `{editId, index}` | `EditInfo` | revert one staged change |
| Preview R | `{editId}` | `Preview` | writes nothing: each update/delete is counted with a read-only SELECT; `missing` = the row is gone or changed, `ambiguous` = more than one row matches |
| Commit W | `{editId, confirm?}` | `{result: {editId, committed, rows: RowResult[], durationMs}, error?}` | one transaction; per row a lock-and-count check (0 or 2+ rows is `CONFLICT`), then the statement, then the affected-rows check. A failure rolls everything back: the call still succeeds, `committed: false`, the failing row says why (`CONSTRAINT_VIOLATION`, `CONFLICT`, ...), earlier rows are `rolled-back`, later ones `skipped`. Refused before anything ran: `READONLY_BLOCKED`, `NEEDS_APPROVAL`, `NOT_FOUND`. A second Commit returns the first result. Sends `dataedit.progress` |
| Discard W | `{editId}` | `{}` | |
| CopyAs R | `{executionId, format, rows: number[], columns?, keyColumns?, table?, schema?, noHeader?}` | `{text}` | `format`: `insert update delete in csv tsv json markdown values`; `rows` are absolute row numbers (1 to 5,000, read from the buffered result; `INVALID_ARGUMENT` for one that is not available); dialect quoting, NULL kept apart from the empty string; a truncated cell is refused |

PostgreSQL, MySQL, MariaDB and SQLite edit rows; SQL Server and Oracle (JDBC bridge) answer `NOT_SUPPORTED` (the bridge cannot bind arguments yet).

### 3.11 TxnService

Manual transaction mode for a console session (`sessionId` from `OpenSession`). `Status` is `{manual, open, aborted, since?, statements, savepoints, idleMs, idleTimeoutMs}`; every method returns it and also sends `txn.state`. Statements the console runs (`QueryService.Execute`) are counted. A transaction with no statement for `txn.idleTimeout` (setting, default 15 minutes, `0s` never) is rolled back, and a session that closes with one open rolls it back; both send `txn.rolledback`. `SetScope` on a session with an open transaction is `CONFLICT`. Guard rules apply to every statement as before; a `read-only` connection can hold a transaction but never writes.

| Method | Request | Response | Notes |
|---|---|---|---|
| Status R | `{sessionId}` | `Status` | |
| SetManual W | `{sessionId, manual}` | `Status` | on: opens a transaction now and again after every commit or rollback; off: refused with `CONFLICT` while statements ran in the open transaction |
| Begin W | `{sessionId}` | `Status` | `CONFLICT` when one is open |
| Commit W / Rollback W | `{sessionId}` | `Status` | `CONFLICT` when none is open or (commit) PostgreSQL aborted it; `SESSION_BUSY` while a statement or an open result holds the session |
| Savepoint W / RollbackTo W / Release W | `{sessionId, name}` | `Status` | name is `[A-Za-z_][A-Za-z0-9_]*` (else `INVALID_ARGUMENT`); `NOT_FOUND` for an unknown savepoint; `RollbackTo` also repairs an aborted PostgreSQL transaction |

### 3.12 TransferService

Export, import and run-file. Each `Start*` checks the request, queues a task and returns it at once (state `queued`); progress arrives as `task.*` events and through `TaskService`. Types are in `backend/core/transfer` and `backend/core/task`. SQL Server and Oracle answer `NOT_SUPPORTED` for every method that writes SQL; the AI agent and MCP have no access to this service.

```ts
Task = { id, kind: "export"|"import"|"run-file", title, connectionId?, state: "queued"|"running"|"paused"|"succeeded"|"failed"|"cancelled",
  progress: {rows, bytes, totalRows?, totalBytes?, percent?}, error?: {code, message, hint?}, artifacts: [{kind: "output"|"rejects", path}],
  result?, createdAt, startedAt?, finishedAt?, resumable }
ExportOptions = { delimiter?, quote?, noHeader?, nullText?, dateFormat?, encoding?: "utf-8"|"utf-8-bom"|"utf-16le"|"utf-16be"|"windows-1252"|"iso-8859-1",
  columns?, limit?, gzip?, crlf?, quoteAll?, noSafePrefix?, batchSize?, includeDdl?, targetTable?, sqlDialect?, sheet?, overwrite?, allowTruncate? }
ReadOptions = { delimiter?, quote?, header?: "auto"|"yes"|"no", encoding?, nullText?, sheet?, dateFormat?, decimalSeparator?, thousandSeparator?, stripSafePrefix? }
ExportResult = { path, rows, bytes, sha256, truncated, warnings }     // task.result of an export
ImportResult = { rows, written, skipped, bad, dryRun?, created?, createSql?, mode: "insert"|"copy", casts: [{column, target, type, nulls, failed, example?}], rejectsPath?, warnings }
RunFileResult = { statements, failed, skipped, rowsAffected, errors: [{statement, line, code, message, sql}], warnings }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| StartExport W | `{connectionId, database?, schema?, table? \| sql?, format, path, options}` | `Task` | exactly one of `table` and `sql` (`INVALID_ARGUMENT`); `sql` must be one SELECT and passes the Guard here and when the task runs (read-only session). `CONFLICT` when `path` exists and `options.overwrite` is not set. The file is written to `path.part` and renamed at the end. Works on read-only connections. A cell cut at 64 KB fails the export unless `allowTruncate` |
| StartImport W | `{connectionId, database?, schema?, table, create?, newColumns?, path, format?, read, mapping?: [{source, target, skip?}], policy?: "error"\|"skip"\|"update"\|"replace", keys?, onError?: "stop"\|"skip", bulk?, batchSize?, dryRun?, rejectsPath?, approved?}` | `Task` | `format` defaults from the file name; a `.sql` file becomes a run-file task. Writes: `READONLY_BLOCKED` on a read-only connection, `NEEDS_APPROVAL` on an ask connection without `approved: true`; a dry run needs neither. `NOT_FOUND` for a missing file, `INVALID_ARGUMENT` names the field. Row and cast errors fail the task (`CONSTRAINT_VIOLATION`, `INVALID_ARGUMENT`) with the row number unless `onError` is `skip` |
| PreviewImport R | `{path, format?, read, rows?, connectionId?, database?, schema?, table?, mapping?}` | `{file: {format, size, encoding, delimiter, quote, hasHeader, sheets?, sheet?}, columns: [{index, name, type, sqlType, nulls, maxChars, samples}], rows: (string\|null)[][], sampled, target?: {exists, columns?, primaryKey?, mapping?: [{source, target, targetType, failed, example?}], unmappedFileColumns?, warnings?}}` | reads the first 1000 rows, writes nothing; `target` only with a connection and a table |
| StartRunFile W | `{connectionId, database?, schema?, path, onError?: "stop"\|"continue", transaction?, approved?}` | `Task` | every statement is checked by the Guard when reached; the task fails with the Guard's code at the first refused statement. `transaction` needs `onError` stop |

### 3.13 TaskService

| Method | Request | Response | Notes |
|---|---|---|---|
| List R | `{states?, kind?, connectionId?, limit?}` | `{items: Task[]}` | newest first; `limit` default 100, at most 1000; a bad state or limit is `INVALID_ARGUMENT` |
| Get R | `{id}` | `Task` | `INVALID_ARGUMENT` for a malformed id, `NOT_FOUND` |
| Log R | `{id, after?, limit?}` | `{items: [{seq, at, level: "info"\|"warn"\|"error", line}]}` | `after` is the last `seq` seen; limit default 200; the last 5000 lines are kept |
| Cancel W | `{id}` | `Task` | stops a queued or running task (also one run by another process: it sees the request within about 2 s); a paused task becomes cancelled; an ended task is returned as it is. A cancelled task keeps its checkpoint |
| Pause W | `{id}` | `Task` | like Cancel but leaves the task `paused` |
| Resume W | `{id}` | `Task` | failed, cancelled or paused only (`CONFLICT` otherwise, also after `Quit`); an import continues after its last recorded row, a SQL file at the next statement, an export from the start; `CONFLICT` when the import file changed |
| Delete W | `{id}` | `{}` | removes a task that is not live, with its log; deleting an unknown id succeeds; `CONFLICT` while queued or running |
| Active R | `{}` | `{items: Task[]}` | what this app is running or has queued: show it when the user quits |
| Quit W | `{action: "wait"\|"pause"\|"cancel"}` | `{}` | applies the action to every live task, waits until none runs, then refuses new tasks (`CONFLICT`). Closing the app does `pause` by itself. Tasks left running by a process that died become `failed` ("The app closed while the task was running") once their heartbeat is 15 s old, and can be resumed |

### 3.14 DashboardService (wave 2, `dashboards`)

```ts
Chart  = { id, name, connectionId, connectionName?, database?, schema?, sql, type: ChartType, mapping: Mapping, options: Options,
           params: ParamDef[], rowLimit?, timeoutSec?, createdAt, updatedAt }
ChartType = "bar"|"line"|"area"|"pie"|"donut"|"scatter"|"heatmap"|"number"|"table"
Mapping = { x?, y?: string[], y2?: string[], series? }    // bar/line/area: x + y (y2 = right axis); pie/donut: x label + one y; scatter: x + one y (+series);
                                                          // heatmap: x, series (second axis), one y; number: one y; table: y = columns to show (or none)
Options = { stacked?, legend?: "bottom"|"right"|"top"|"none", labels?, smooth?, palette?: "default"|"warm",
            aggregate?: "first"|"last"|"sum"|"avg"|"min"|"max"|"count", prefix?, suffix?, decimals?: 0..8, xTitle?, yTitle? }
ParamDef = { name, label?, type: "text"|"number"|"date"|"bool"|"daterange", default? }   // SQL uses {{name}}, or {{name.from}} and {{name.to}} for a daterange
Tile = { id, kind: "chart"|"text", chartId?, text?, x, y, w, h }                           // grid of 12 columns; x+w <= 12, h 1..40, at most 60 tiles
Dashboard = { id, name, description?, tiles: Tile[], refresh: {rule: "manual"|"on_open"|"interval", everySeconds?}, createdAt, updatedAt }
Result = { chartId?, columns: [{name, kind}], rows: scalar[][], rowCount, rowLimit, truncated, asOf, durationMs, cached, warnings: string[] }
```

Variables are bound as parameters, never pasted into the SQL. A `{{name}}` inside a quoted string or a comment is plain text. Every run is judged by the Guard as one read statement (whatever the connection's mode is), opens a read-only session, stops at `rowLimit` (default 5000, at most 50000, `truncated` says rows were dropped) and at `timeoutSec` (default 30, at most 300; `TIMEOUT`), and can be cancelled (`CANCELLED`). Runs are not written to the history.

| Method | Request | Response | Notes |
|---|---|---|---|
| ListCharts R | `{}` | `{items: Chart[]}` | by name |
| GetChart R | `{id}` | `Chart` | `id` is an id or a name; `NOT_FOUND` |
| SaveChart W | `{chart}` | `Chart` | empty `chart.id` creates; `chart.connectionId` may be an id or a name; names are unique ignoring case (`CONFLICT`); structure is checked (`INVALID_ARGUMENT`: type, mapping for the type, options, variables); an edit forgets the kept results |
| DeleteChart W | `{id}` | `{}` | also removes its tiles from every dashboard |
| ListDashboards R, GetDashboard R | `{}`, `{id}` | `{items}`, `Dashboard` | `id` is an id or a name |
| SaveDashboard W | `{dashboard}` | `Dashboard` | every chart tile must name an existing chart (`NOT_FOUND`); names unique (`CONFLICT`) |
| DeleteDashboard W | `{id}` | `{}` | its charts stay |
| RunChart R | `{chartId, params?, refresh?, rowLimit?, runId?}` | `Result` | `params` by variable name: string, number, bool, or `{from, to}` (YYYY-MM-DD) for a daterange; a missing value uses the default. Without `refresh` a kept result for the same values comes back with `cached: true` and its own `asOf`; with it the database is read and the result kept (the newest 20 value sets per chart). `READONLY_BLOCKED` when the SQL is not one read statement; `NOT_FOUND` when the connection was deleted. `warnings` lists mapped columns the result does not have |
| PreviewChart R | `{chart, params?, rowLimit?, runId?}` | `Result` | runs an unsaved chart (the builder's Run); never kept; same Guard, caps and cancel |
| CancelRun W | `{runId}` | `{}` | stops a RunChart or PreviewChart started with that `runId`; unknown ids are fine |
| ExportDashboard R | `{id}` | `Export` | `{format: "dbview-dashboard", version: 1, dashboard, charts}`; connections by name, no ids, no credentials |
| ImportDashboard W | `{json, connections?, name?, dryRun?}` | `{dashboard, charts, needsConnections, chartCount, tileCount, dashboardName}` | the file is checked as untrusted input (4 MiB, strict fields, every chart and tile validated) before anything is saved; `connections` maps a name in the file to a local connection; repeated names get " (2)"; `dryRun` saves nothing and lists `needsConnections`; without a dry run, a missing connection is `INVALID_ARGUMENT` |
| SuggestChart R | `{providerId, model?, connection, sql?, columns: [{name, kind}], rows?, hint?}` | `{name, type, mapping, options, sql?, notes}` | asks the AI (`make_chart`); the answer is checked against the chart schema and, when the query is the caller's own, against `columns`; a query the model proposes is kept only when it is one read statement (else dropped, with a note). Nothing is run; the caller runs the accepted chart through PreviewChart. Rows reach the model only when the connection's AI policy allows result samples. `AI_PROVIDER_ERROR` for an unusable answer |

### 3.15 ERService (wave 2, `er-compare`)

Reads structure only (a read-only session); saved diagrams live in the app store (migration `0480_er.sql`) and go with their connection.

| Method | Request | Response | Notes |
|---|---|---|---|
| GetModel R | `{connectionId, database?, schema?, tables?: string[], views?: boolean}` | `Model` | `tables` empty means every table of the schema (at most 1000; more is `INVALID_ARGUMENT`, ask in parts). `views: true` adds the views (columns only) |
| ListDiagrams R | `{connectionId?}` | `{items: Diagram[]}` | newest change first |
| GetDiagram R | `{id}` | `Diagram` | `NOT_FOUND` |
| SaveDiagram W | `{diagram: {id?, connectionId, name, database?, schema?, state}, updatedAt?}` | `Diagram` | empty `id` creates. `state` is the UI's own JSON object (at most 2 MB, kept as it is). A name used by another diagram of the connection (ignoring case) is `CONFLICT`; `updatedAt` set and not the stored one is `CONFLICT` |
| DeleteDiagram W | `{id}` | `{}` | `NOT_FOUND` |

```ts
Model = { connection, dialect, database?, schema, tables: Table[], relations: Relation[], outside: Outside[], missing: string[] }
Table = { name, kind: "table"|"view", comment?, rowEstimate?, columns: [{name, type, nullable, primaryKey?, foreignKey?, unique?}] }
Relation = { name?, child, childColumns, parent, parentSchema?, parentColumns, onDelete?, onUpdate?,
  parentOptional: boolean, childMany: boolean }   // crow's foot: parent end is "one" or "zero or one", child end "many" or "zero or one" (one-to-one)
Outside = { child, childColumns, parent, parentSchema? }   // a foreign key whose parent is not in the model
Diagram = { id, connectionId, name, database?, schema?, state, createdAt, updatedAt }
```

### 3.16 DiffService (wave 2, `er-compare`)

Compares two schemas of the same database family (two connections, two databases of one server, or two schemas): tables (columns, primary key, unique, check, foreign keys, indexes, comment, engine and charset), views, functions, procedures, triggers and sequences. Two different families (PostgreSQL and SQLite, MySQL and MariaDB, ...) are `NOT_SUPPORTED`. Tables are compared with the rules `DDLService` uses for `alter_table`, so a table that compares equal has an empty plan; views, routines, triggers and sequences are compared by definition text (schema qualifier, `DEFINER` and spacing ignored). Indexes DBView cannot model (expression, partial, prefix) are not compared. Items are seen from the source towards the target: `added` is only in the source.

| Method | Request | Response | Notes |
|---|---|---|---|
| Compare R | `{source: Side, target: Side}` | `Result` | `Side = {connectionId, database?, schema?}` (empty schema: the default; in MySQL and MariaDB the schema is the database) |
| Plan R | `{source, target, direction?, keys?}` | `Plan` | `direction` `to_target` (default: change the target to match the source) or `to_source`. `keys` are item keys from Compare; empty means every item that has a plan. An unknown key is `NOT_FOUND`; a table that points at a table the plan would not have is `INVALID_ARGUMENT` naming it |
| Apply W | `{source, target, direction?, keys?, fingerprint, approved?}` | `{result, error?}` | plans again and runs only when the fingerprint is the reviewed one (`CONFLICT` otherwise, `INVALID_ARGUMENT` when missing); then like `DDLService.Apply`: `READONLY_BLOCKED`, `NEEDS_APPROVAL` without `approved`, one transaction where the database has transactional DDL, a failed step comes back as `{result, error}` with the failed step and `rolledBack` |

```ts
Result = { source: SideInfo, target: SideInfo, items: Item[], counts: {added, removed, changed, same}, identical: boolean, notes: string[] }
SideInfo = { connection, dialect, server, database?, schema, tables }
Item = { key, kind: "table"|"view"|"function"|"procedure"|"trigger"|"sequence", name, table?, arguments?, status: "added"|"removed"|"changed",
  changes: [{part, name?, op: "added"|"removed"|"changed", cur?, want?, detail?}],   // tables only; cur = target side, want = source side
  source?, target?,                // CREATE text of a non-table ("" when that side has none)
  sourceTable?, targetTable?,      // the DDLService Table of each side
  plannable: boolean, note?: string }   // sequences are compared but have no plan
Plan = { plan: <DDLService Plan: steps[{sql, purpose, kind, risks[]}], transactional, empty, destructive, warnings, approval, fingerprint>,
  direction, applies: SideInfo, items: string[], skipped: [{key, reason}] }
```

Item keys: `table:<name>`, `view:<name>`, `function:<name>(<args>)`, `procedure:<name>(<args>)`, `trigger:<name>@<table>`, `sequence:<name>`. The plan's statements run in an order the server accepts: objects to drop first (PostgreSQL, MySQL, MariaDB; SQLite last), new tables with parents first (two tables that point at each other are created without the key and the key is added at the end), alters, drops of tables with children first, then routines, views and triggers.

### 3.17 QueryService, wave 3 additions (`fix-backend`): column values and table filters

Two read-only methods for the column header filter (a value list with counts) and the table tab (filter, then page). They sit on `QueryService`; add-only.

```ts
ColumnValue  = { value: scalar, count: number }          // value keeps its type: number, boolean or string (as in a Cell); never null
ColumnValues = { values: ColumnValue[], nullCount: number, hasMore: boolean, limit: number, durationMs: number }
TableFilter  = { column: string, values?: scalar[], includeNull?: boolean }   // column in (values) [or column is null]
TableSort    = { column: string, desc?: boolean }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| ColumnValues R | `{connectionId, database?, schema?, table? \| sql? \| executionId?, column, search?, limit?, valuesId?, timeoutMs?}` | `ColumnValues` | the distinct values of one column with how often each occurs, most frequent first (ties by value). Give exactly one of `table` (a table or view in `schema`; whole table), `sql` (one SELECT: the saved or running query, its result is the source) or `executionId` (the statement of that result, with its filter; `connectionId` is then ignored). `search` keeps values whose text contains it (ignoring case; `%` and `_` are literal). `limit` default 200, at most 1000 (`INVALID_ARGUMENT` above); `hasMore` says more distinct values exist. `nullCount` counts NULL separately and ignores `search`. It runs on its own read-only session (paging is never held up), through the Guard as one read statement built by the core: column and table names are quoted, `search` is a bound value. `timeoutMs` default 30000 (`TIMEOUT`); `CancelCount` with the same text in `valuesId` stops it on the server (`CANCELLED`). Values are cut at 64 KB like cells. PostgreSQL, MySQL, MariaDB, SQLite; SQL Server and Oracle answer `NOT_SUPPORTED` (their bridge cannot bind values yet). An unknown column is `INVALID_ARGUMENT`. A PostgreSQL column without an equality operator (json, xml) is grouped by its text form, so its values come back as strings |
| BuildTableQuery R | `{connectionId, database?, schema?, table, filters?: TableFilter[], orderBy?: TableSort[]}` | `{sql, where}` | turns the chosen values into the SQL of a paged table result: `SELECT * FROM <table> [WHERE ...] [ORDER BY ...]`. Filters are ANDed; one filter is `column IN (v1, v2)`, `column IS NULL`, or both joined by OR. Every column must exist in the table (`INVALID_ARGUMENT` names it); values are JSON scalars (`INVALID_ARGUMENT` for objects, arrays, a bad number or a value the dialect cannot hold); identifiers are quoted and text values escaped so they mean the same on every server setting. Run the returned `sql` with `Execute` in `mode: "paged"`. The filter is a list of escaped literals, not bind variables, because `Execute` takes SQL text; nothing is run here. Not for SQL Server and Oracle (`NOT_SUPPORTED`) |

### 3.18 TestDataService (wave 3, `fix-backend`)

Fills a table with made-up rows ("Generate Test Data"). Types are in `backend/core/testdata`. Rows are a pure function of the seed and the row number, so the same seed gives the same data on every run and a stopped run continues exactly where it stopped. Works on PostgreSQL, MySQL, MariaDB and SQLite; SQL Server and Oracle answer `NOT_SUPPORTED`. The AI agent and MCP have no access to this service. It is a write: a read-only connection refuses it (`READONLY_BLOCKED`), an "ask" connection needs `approved: true` (`NEEDS_APPROVAL`), and the Guard judges the INSERT (or COPY) it will run. Progress, cancel, pause and resume are the task engine's (`TaskService`, `task.*` events).

```ts
ColumnRule = { column: string, generator?: "auto"|"skip"|"const"|"sequence"|"int"|"decimal"|"float"|"bool"|"text"|"word"|"sentence"|"name"|"firstName"|"lastName"|"username"|"email"|"phone"|"city"|"country"|"address"|"url"|"ip"|"uuid"|"date"|"timestamp"|"time"|"json"|"bytes"|"enum"|"fk",
               min?: string, max?: string,   // numbers as text ("1", "0.5"), dates as YYYY-MM-DD or YYYY-MM-DD HH:MM:SS
               values?: string[],            // enum: the choices
               value?: string,               // const: the text written to every row
               nullRatio?: number }          // 0..1, this column only
GenerateRequest = { connectionId, database?, schema?, table, rows: number /* 1..1000000 */, seed?: number /* default 1 */,
                    nullRatio?: number /* default 0.1: share of NULL in nullable columns that are not keys */, columns?: ColumnRule[], approved?: boolean }
PreviewColumn = { name, type, generator, nullable, unique: boolean, note?: string }   // generator: what "auto" chose
Preview = { seed, rows: number, columns: PreviewColumn[], sample: (string|null)[][], skipped: {column, reason}[], warnings: string[] }
GenerateResult = { rows, written, seed, mode: "copy"|"insert", columns: string[], warnings: string[] }   // task.result
```

| Method | Request | Response | Notes |
|---|---|---|---|
| Preview R | `GenerateRequest` | `Preview` | the first 20 rows (fewer when `rows` is less) exactly as `Generate` would write them, and which generator each column got. Writes nothing; works on a read-only connection. Plans the whole run, so every error `Generate` would give comes here first: `INVALID_ARGUMENT` names the field or column (rows out of range, unknown column or generator, a range with fewer distinct values than a unique column needs, a NOT NULL foreign key whose parent table is empty, a type with no generator and no default), `NOT_FOUND` for the table, `NOT_SUPPORTED` for a view or SQL Server and Oracle |
| Generate W | `GenerateRequest` | `Task` (kind `testdata`) | checks like `Preview`, then the write rules above, then queues the task and returns it at once. The task writes in batches (COPY on PostgreSQL, multi-row INSERT elsewhere), saves a checkpoint after each batch, and can be cancelled, paused and resumed (`TaskService.Resume`); a batch that was in flight when a run died is sent again as "skip duplicates". Progress counts rows, `totalRows` is `rows`. A constraint the generator could not foresee fails the task with the server's error (`CONSTRAINT_VIOLATION`) and the row range |

What the generators do (`auto`): auto-increment, identity and generated columns are left out of the INSERT (the server fills them). A foreign-key column takes the key of a random existing parent row (all columns of a composite key from the same parent row; at most the first 100000 parent keys are read; a nullable one is NULL when the parent is empty). A column named in a unique constraint, unique index or the primary key never repeats: an integer key continues after the table's largest value; text and e-mail keys carry a short unique suffix; a composite key is made unique through its last free column, or, when every column is a foreign key or an enum, by walking the combinations (`INVALID_ARGUMENT` when there are fewer combinations than rows). Choices come from `CHECK (col IN (...))`, a MySQL `ENUM`, a PostgreSQL enum type or `rule.values`; simple numeric `CHECK` bounds narrow the range; other checks are listed in `warnings`. Types and names pick the rest (an `email` column gets e-mail addresses, `price` a decimal, `created_at` a timestamp, `is_active` a boolean). Dates default to 2020-01-01 to 2025-12-31 so a seed does not depend on the clock. Values are cut to `varchar(n)`.

### 3.19 DriverService (driver catalogue)

`List` (Empty) returns `{folder, items:[{id, name, category, defaultPort?, urlTemplate, kind, typeId?, maven?{group,artifact,version,url}, license, state, reason, canDownload, canUpload, files:[{name,size,sha256}]}]}`.
39 entries. `kind` is `native` (built in: PostgreSQL, MySQL, MariaDB, SQLite), `compatible` (speaks a native type's protocol; `typeId` says which; not tested against the product) or `jdbc`.
`state` is `ready`, `driver_missing` (SQL Server and Oracle without a jar) or `not_supported` (a JDBC database DBView has no connection type for; its coordinates are shown for information only). `urlTemplate` uses `{host}`, `{port}`, `{database}`.

`Download W` `{id, approved}` queues a task of kind `driver-download` (Maven Central, SHA-256 pinned in DBView; progress in bytes). `Upload W` `{id, path, overwrite?, approved}` returns the file. `Delete W` `{id, jar?, approved}` returns `{removed}`.
Without `approved: true` all three answer NEEDS_APPROVAL. A `not_supported` or built-in id answers NOT_SUPPORTED or INVALID_ARGUMENT.

### 3.20 Network proxy (`SettingsService`, wave 3, `fix-backend`)

The proxy is for DBView's own web traffic: driver downloads (`DriverService.Download`) and the AI providers (chat, model list, test, agent, chart suggestions). Database connections are not HTTP and never use it (SSH and cloud tunnels are set per connection). The settings are read at every request, with a 5 second cache, so a change applies to the next request without a restart; a change made by the CLI reaches a running app within 5 seconds. Types are in `backend/core/netproxy`.

Settings keys (also `dbview settings get|set|unset`; each is checked alone when set that way):

| Key | Kind | Default | Notes |
|---|---|---|---|
| `proxy.mode` | enum `off`, `system`, `manual` | `system` | `off` never uses a proxy; `system` follows `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` of the process (Go's own rules; the macOS network settings are not read, and an app started from the Dock does not see a shell's variables); `manual` uses the fields below |
| `proxy.host` | text | empty | a name or address only: `http://`, a path or `@` is refused |
| `proxy.port` | int 0..65535 | `0` | 0 means not set; a manual proxy needs 1..65535 |
| `proxy.user` | text | empty | |
| `proxy.bypass` | text, up to 2000 bytes | empty | separated by commas or spaces: `example.com` (that host and every subdomain), `*.example.com` or `.example.com` (subdomains only), an address, a CIDR range such as `10.0.0.0/8`, `*` (everything). `localhost`, `*.localhost` and loopback addresses never use the proxy, so a local Ollama keeps working |

The proxy is an HTTP proxy (`http://host:port`); HTTPS targets go through `CONNECT`. SOCKS and PAC files are not supported. The proxy password is not a setting: it is kept in the system keychain under `proxy/password` (the in-memory store in the end-to-end adapter), is never in the settings table, a response, a log or an error message, and is read only for a manual proxy that has a user. `proxy.password` is not a key of `SettingsService.Get` or `ListEditorSettings`.

```ts
ProxyView  = { mode: "off"|"system"|"manual", host, port, user, bypass: string, hasPassword: boolean,
               system: { http: string, https: string, noProxy: string } }   // system: the variables mode "system" would use, passwords hidden
ProxyInput = { mode?, host?, port?, user?, bypass?: string, password?: string, clearPassword?: boolean }   // a missing field keeps its saved value
TestResult = { ok: boolean, stage: "ok"|"proxy_unreachable"|"proxy_auth"|"proxy_refused"|"target_failed", message: string,
               mode, proxy?: string /* host:port used */, viaProxy: boolean, target: string, status?: number, durationMs: number }
```

| Method | Request | Response | Notes |
|---|---|---|---|
| GetProxy R | `Empty` | `ProxyView` | the saved setting; the password only as `hasPassword` |
| SetProxy W | `ProxyInput` | `ProxyView` | the merged result is checked as a whole before anything is stored, so a wrong value changes nothing: `INVALID_ARGUMENT` with `detail: "field: proxy.host"` (or `proxy.port`, `proxy.mode`, `proxy.user`, `password`). A manual proxy needs host and port; a password needs a user; `password` empty is refused (`clearPassword: true` removes it); `password` and `clearPassword` together are refused. Setting no user removes the stored password. `SECRET_UNAVAILABLE` when the keychain refuses |
| TestProxy R | `ProxyInput & { target?: string }` | `TestResult` | tests the saved setting with the given fields on top (nothing is saved, so the form can be tried first). Sends one `HEAD` to `target` (default `https://repo1.maven.org/maven2/`, http or https, no user name) and does not follow redirects. A failed test is a normal response with `ok: false`: `proxy_unreachable` (nothing listens at host:port; the message names the address and the reason, for example "Cannot reach the proxy at 10.0.0.5:3128 (connection refused)..."), `proxy_auth` (407: user missing, or the user or password was not accepted), `proxy_refused` (the proxy answered the tunnel with another error, for example Forbidden), `target_failed` (the proxy was reached but not the target: 5xx, timeout, an untrusted certificate). `viaProxy: false` says the request went direct (mode off, a bypassed host or no proxy in the environment). `INVALID_ARGUMENT` only for input that cannot be tested (an incomplete manual proxy, a bad target). Takes up to 15 s |

Failures where the proxy is used: a driver download ends as a failed task `CONN_FAILED` ("The driver download failed."); an AI call fails like any network error (`AI_PROVIDER_ERROR`); a manual proxy that is incomplete or whose password cannot be read fails the request with that reason instead of going direct. CLI: `dbview settings get|set|unset proxy.*`, the password only as `printf '%s' "$P" | dbview settings set proxy.password -` (never as an argument), and `dbview proxy test [--target URL] [--mode --host --port --user --bypass] [--password-stdin]` (exit 3 `CONN_FAILED` or `AUTH_FAILED` with the result in `data`).

## 4. Errors

Every failed call rejects with this body (`RpcError` in the client):

```json
{"code":"READONLY_BLOCKED","message":"Safe to show.","detail":"technical, no secrets","hint":"what to try","nextAction":"change_mode","risk":"write","retryable":false,"requestId":"01935f..."}
```

`code` is one of the stable `errs` codes (`INVALID_ARGUMENT NOT_FOUND CONFLICT CANCELLED TIMEOUT CONN_FAILED AUTH_FAILED TUNNEL_FAILED SESSION_BUSY SESSION_CLOSED READONLY_BLOCKED PERMISSION_DENIED DATABASE_ERROR NEEDS_APPROVAL NOT_SUPPORTED SYNTAX_ERROR CONSTRAINT_VIOLATION NO_PRIMARY_KEY DRIVER_MISSING JAVA_MISSING SECRET_UNAVAILABLE AI_PROVIDER_ERROR AI_RATE_LIMITED TASK_FAILED INTERNAL`). Branch on `code`, never on `message`. `requestId` is also in the app log. Optional fields are omitted when empty; `retryable` is always present. An id that is not a UUIDv7 gives `INVALID_ARGUMENT`; an unknown execution gives `NOT_FOUND`; a session that is closed or never existed gives `SESSION_CLOSED`; a request the server cannot parse gives `INVALID_ARGUMENT`; an unexpected failure gives `INTERNAL` with a generic message.

Over HTTP the response is `{"error": <body above>}` with a status for convenience (`INVALID_ARGUMENT` 400, `NOT_FOUND` 404, `CONFLICT` 409, `INTERNAL` 500, everything else 422); only `error.code` is part of the contract.

## 5. Events

Payloads are JSON objects. Delivery is at most once and in order **per execution**. A dropped event is never fatal: call `GetExecution` or the relevant `Get*` again. Row data is not pushed except the first page; everything else is pulled with `FetchPage`.

| Event | Payload | When |
|---|---|---|
| `connection.state` | `{connectionId, state: "opening"\|"open"\|"closed"\|"failed", message?}` | `OpenConnection`, `CloseConnection`, a failed open |
| `query.started` | `{executionId, sessionId, statementIndex, sql, kind}` | the statement starts |
| `query.columns` | `{executionId, columns: Column[]}` | result header arrived (not sent for statements without columns) |
| `query.rows` | `{executionId, firstRow: 0, rows: Cell[][], truncated, hasMore}` | once: the first page (up to `pageSize` rows), as soon as it is full or the result ended |
| `query.progress` | `{executionId, rowsBuffered, hasMore}` | at most every 100 ms while rows are read after the first page |
| `query.done` | `{executionId, rowCount?, rowsAffected?, durationMs, hasMore, forwardOnly}` | the statement finished (for a streamed cursor: the last row was read) |
| `query.failed` | `{executionId, error: ErrorBody}` | failed, or cancelled (`error.code` `CANCELLED`) |
| `system.heartbeat` | `{seq, time}` | every second; proves the event path is alive |
| `tunnel.state` | `{connectionId, kind, state: "up"\|"degraded"\|"failed"\|"closed", message?, restarts}` | a connection with a tunnel (`kind` `ssh`, `aws-ssm`, `azure-bastion`, `gcp-iap`, `gcp-cloudsql`, `oci-bastion`) opened a session: `up` at once, then on every change (checked every second); `degraded` means lost and restarting; `failed` and `closed` are final. `closed` is sent when the tunnel is released (its session closed). Not sent for `TestConnection`. |
| `approval.waiting` | `{approval: Approval, pending}` | a request started waiting for a decision (once per request; `pending` counts all waiting). Seen within about a second, also when another process made it. |
| `approval.resolved` | `{id, status, pending}` | a waiting request was approved, rejected or expired |
| `ai.token` | `{chatId, messageId, kind: "text"\|"thinking", text}` | a piece of the answer or of the model's reasoning |
| `ai.toolcall` | `{chatId, messageId, callId, tool, input, state: "running"\|"done"\|"failed", resultPreview?}` | the agent runs a tool: `running`, then `done` or `failed` |
| `ai.pending` | `{chatId, messageId, actionId, connectionId, sql}` | the agent waits for approval of `sql`; `actionId` is the `ApprovalService` id (`approval.waiting` arrives too) |
| `ai.done` | `{chatId, messageId, stopReason, stopDetail?, usage, text, sql: string[], chart?}` | the answer is complete. `sql` are the code blocks of the answer (proposals, never run by DBView); `chart` only for `make_chart`. A limit reached (turns, tokens) is a `stopReason`, not a failure. |
| `ai.failed` | `{chatId, messageId, error: ErrorBody}` | the generation failed or was cancelled (`CANCELLED`); the partly streamed text stays saved |
| `txn.state` | `{sessionId, status: Status}` | the transaction of a console session changed, or a statement ran in an open one |
| `txn.rolledback` | `{sessionId, reason: "idle"\|"closed", statements, message}` | DBView rolled a transaction back by itself; show `message` |
| `dataedit.progress` | `{editId, done, total}` | after each statement of a `DataEditService.Commit` |
| `task.state` | `{task: Task}` | a task was created or changed state (queued, running, paused, succeeded, failed, cancelled) |
| `task.progress` | `{taskId, progress}` | while a task runs, at most every 250 ms; also pull with `TaskService.Get` |
| `task.log` | `{taskId, at, level, line}` | each log line of a task |

Order for one generation: `ai.token`\*, `ai.toolcall`\*, `ai.pending`\*, then exactly one of `ai.done` or `ai.failed`; none comes before `SendMessage` has returned. Order for one execution: `query.started`, `query.columns`, `query.rows`, `query.progress`\*, then exactly one of `query.done` or `query.failed`. `query.rows` always comes before `query.done`. The `executions` of one `Execute` run one after another, so their events never interleave.

### Streaming and back-pressure

1. The server reads a first page, sends `query.rows`, then keeps reading only **2,000 rows beyond the highest row the UI has asked for** and waits. A result of a billion rows costs a few thousand rows of memory until someone scrolls.
2. `FetchPage({from, count})` raises that mark and waits for the rows. The UI asks for the visible window plus a margin; it never asks for the whole result.
3. The server keeps at most 100,000 rows per execution. Beyond that the oldest rows are dropped, `forwardOnly` becomes true and `firstAvailableRow` moves up; asking for a dropped row gives `NOT_SUPPORTED` ("re-run the query to go back").
4. A streamed cursor that nobody asks for during 5 minutes is closed (the database stops holding its snapshot): status becomes `failed` with `TIMEOUT`, buffered rows stay readable.
5. `Cancel` stops the statement on the server within about 100 ms; the execution ends with `query.failed` and `CANCELLED`, and the same session runs the next statement normally.
6. `CloseSession`, `CloseConnection`, `DeleteConnection` and quitting the app cancel and release every execution.

## 6. The adapter (`backend/cmd/dbview-e2e`)

```
make e2e-adapter                      # go build -tags e2e -o bin/dbview-e2e ./cmd/dbview-e2e
bin/dbview-e2e [-addr 127.0.0.1:55447] [-home DIR] [-web frontend/dist]
```

- It builds only with `-tags e2e`. The package has `//go:build e2e` on every file, so `go build ./...`, `make build` and `make app` neither compile nor link it, and no production binary contains the HTTP adapter. `backend/tests/app` proves this: it lists the dependencies of `./cmd/dbview` and `./cmd/dbview-app` (with and without `-tags desktop`) and fails if any `e2e` package is in them, and it checks that `go build ./cmd/dbview-e2e` without the tag is refused.
- Loopback only. The address must be a loopback IP (anything else exits with an error), every request must come from a loopback peer, and the `Host` header must be `127.0.0.1`, `localhost` or `[::1]` (blocks DNS rebinding). Default `127.0.0.1:55447`.
- Data: `-home` or a new temp folder (printed, removed on exit). Passwords go to an in-memory store, never the keychain. The first stdout line is `dbview-e2e ready http://127.0.0.1:55447 home=<dir>` so a test runner can wait for it; `GET /health` also answers once ready.
- Endpoints:

| Endpoint | Behaviour |
|---|---|
| `POST /rpc/<Service>.<Method>` | JSON body (empty body means `{}`), response `200` with the response object, or an error (section 4). Unknown method: `404` with `NOT_FOUND`. Cancelling the HTTP request cancels the call. |
| `GET /events[?names=a,b]` | `text/event-stream`. Each event is `event: <name>`, `data: <payload json>`, `id: <counter>`. A comment line `: ready` is sent first so a client knows it is subscribed. `names` filters. One stream per client; the stream ends when the client disconnects or the adapter stops. |
| `GET /health` | `{"ok":true,"version":"...","home":"...","pid":123}` |
| `POST /e2e/reset` | Test helper: closes every session and execution, deletes all connections (and their passwords), history, settings, workspace state, approvals with their audit trail, and AI providers (and their keys), presets and chats. Response `{}`. Between tests call this instead of restarting. |
| `GET /*` | when `-web` is given: the built frontend (single-page fallback to `index.html`) |

- CORS: only `http://127.0.0.1:*`, `http://localhost:*` origins are allowed, so a `vite dev` server on another port can call the adapter.
- Shutdown on `SIGINT`/`SIGTERM`: stops accepting, cancels executions, closes sessions, closes the database.
- Test databases: tests start their own PostgreSQL; the e2e port allocation is 55446 (ui-e2e's PostgreSQL) and 55447 (this adapter). Never the user's own containers.

## 7. Window check

The adapter cannot show whether the real window renders. `dbview-app` therefore logs to `<home>/logs/dbview.log` and stderr: every bound call that failed (method, code, requestId), `first heartbeat emitted to the window`, `window runtime ready`, and `ui ready` when the UI calls `SystemService.UIReady`. `DBVIEW_DEBUG=1` also logs every successful call with its duration.

With `DBVIEW_SELFTEST=1` the app additionally logs each file the page requests (`selftest asset`) and, 4 s after the runtime is ready, a `selftest report` with the page title, size and visible text (the page text is posted back through the asset handler), then quits after 22 s. Since round 2 the window is hidden and the app is an accessory (no Dock icon, no focus), so a check never shows anything on screen, and the page is loaded with a probe script first (injected into index.html) that reports every uncaught error, unhandled rejection, console error or warning and CSP violation as a `selftest page error` line, then walks through the settings dialog, the palette and a new console (editor and a blob worker) and reports the page text at each step (`selftest report`). `scripts/package-check.sh` reads these lines. If the runtime has not started after 8 s the app logs a warning: the UI bundle crashed or never imports `@wailsio/runtime`.

```
DBVIEW_HOME=$(mktemp -d) DBVIEW_SELFTEST=1 backend/bin/dbview-app 2>&1 | grep -E 'selftest|ui ready|WARN|ERR'
```

What logs cannot prove (layout, colours, focus rings, scrolling feel, window chrome) is for a person to look at; the list is in `_plan_docs/agents/app-api.md`.

## 8. Shipping the JDBC bridge

SQL Server and Oracle run through a Java sidecar, `dbview-bridge.jar` (Java 17 bytecode, 18 KB, no dependencies). `make bridge` builds it (`backend/bridge/build.sh`) and copies it to `backend/bin/dbview-bridge.jar`, next to `dbview-app`, the first place the driver looks (then `bridge/` next to the executable, `~/.dbview/bridge/`, and `DBVIEW_BRIDGE_JAR`). `make app` runs it. Building needs a **JDK 17 or newer** (`javac` and `jar`): set `JAVA_HOME`, for example `JAVA_HOME=/opt/homebrew/opt/openjdk@25 make app`; the macOS `/usr/bin/javac` stub is not a JDK. A machine that only runs DBView needs a Java 17+ runtime, and only when it opens a SQL Server or Oracle connection; without one the open fails with `JAVA_MISSING` (`nextAction: "install_java"`). The vendor JDBC jars are not shipped: a missing one is `DRIVER_MISSING` (`nextAction: "install_driver"`). An installer or `.app` bundle must put the jar next to the executable (`Contents/MacOS/`).
