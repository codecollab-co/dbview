# Backend design

How each service behaves. Types and signatures are in `02-backend-lld.md`; the call list is in `03-backend-api.md`. Structure rules are in `_architecture_docs/02-backend-architecture.md`.

## 1. Services at a glance

| Service | Responsibility | Depends on |
|---|---|---|
| ConnectionService | connection records, groups, test, open and close, driver files | Store, SecretStore, Registry, Tunnels |
| SchemaService | metadata reads, DDL read and plan, object actions, search, pins | ConnectionService (sessions), Registry |
| QueryService | execute, page, cancel, count, explain, history, saved queries, workspace state | ConnectionService, Guard, Store |
| DataEditService | pending row changes, SQL preview, commit | QueryService, SchemaService |
| TransferService | import, export, run SQL file as tasks | QueryService, TaskRunner |
| AdminService | accounts and grants, active transactions, routine run and migration | SchemaService, QueryService |
| DiffService | compare schemas, build sync SQL | SchemaService |
| ErService | ER model and saved layout | SchemaService, Store |
| DashboardService | dashboards, charts, chart runs | QueryService, Store |
| AIService | providers, chat, intents, agent loop | Context builder, Guard, services above |
| AgentGateway | MCP and CLI entry with policy | Guard, services above |
| KeyValueService | Redis keys | ConnectionService |
| TerminalService | pty sessions | OS |
| SettingsService | settings, shortcuts, proxy, version info | Store |
| TaskRunner | bounded workers, persisted task state | Store |

## 2. Connections

**Rules**
- Name is unique within a group (case-insensitive). Host, port and database follow the type's defaults and are validated per type (port 1 to 65535; file path must exist for SQLite and DuckDB).
- `Mode` is `read-only | ask | full`. A new connection always starts as `read-only`, whatever its environment label. The user moves it to `ask` or `full` on purpose; the form explains the difference. Environment `prod` adds the red bar and a warning if `Mode` is `full`.
- Passwords and keys are written to the SecretStore at save time; the record keeps a `secretRef`. Editing without typing a new password keeps the old one.
- Deleting a connection closes its sessions, removes its secrets, keeps history rows (marked orphan) for 30 days.

**Test connection** returns steps: `secret → tunnel → network → login → ping → version`, each `ok | failed | skipped` with a message and the time taken. It never leaves a session open.

**Open**
1. Read the record and secrets.
2. Start tunnel and credential provider if configured.
3. Ask the driver to open the **metadata connection** and read the server version.
4. Apply session settings (read-only session, timezone, encoding) from capabilities.
5. Emit `connection.state = open`.
Failure at any step returns one coded error naming the step.

**Sessions** are created by `OpenSession(connectionId, {catalog, schema})` when a console tab opens. Closing the tab closes the session. A session remembers the current catalog and schema, which the UI shows in the tab header.

## 3. Execution and paging

**Execute** accepts one editor selection or full text. The text is split into statements (dialect tokenizer). Each statement runs in order; the run stops at the first error unless "continue on error" is chosen.

For each statement:
1. Guard check. Blocked or needs approval returns immediately for that statement.
2. Create `Execution{id, session, sql, state=queued}`; register it; emit `query.started`.
3. If it returns rows: read the column list, emit `query.columns`, read the first page, state `streaming`, emit `query.rows`. If it returns a count: state `done` with rows affected and duration.
4. History row is written when the execution ends.

**Two paging modes**

| Mode | Used for | How |
|---|---|---|
| Streamed | ad hoc SQL in a console | server cursor held open; forward fetch; buffer kept to the cap; scroll back is served from the buffer; past the cap the result is marked forward-only |
| Paged | table data viewer and "page" mode in a console | the core wraps a single SELECT with the dialect's paging syntax (offset or keyset when a primary key exists); page size 200 by default; jump to any page |

The setting `defaultResultMode` chooses. If the dialect cannot wrap the statement, it falls back to streamed and the UI says so.

**Row count** is a separate call and runs in its own statement, cancellable, never automatic for large tables (the UI offers "count rows").

**Cancel**: sets the execution to cancelling, calls the driver cancel; if the driver does not stop within 5 s, the session is closed and re-opened, and the tab is told.

**Large values**: text over 64 KB and any bytes are cut in the page; `GetCellValue(executionId, row, col)` streams the full value to the UI viewer or to a file.

**Execution limits**: statement timeout from settings (default none for console, 60 s for agent callers), max buffered rows (default 100,000), max buffered bytes (default 256 MB).

**Transactions**: a session is in `auto` mode by default (each statement commits). In `manual` mode the first statement opens a transaction that stays open on the pinned connection until `Commit` or `Rollback`; closing the session or tab with an open transaction asks the user (commit, roll back, or cancel). The state (`idle`, `in-transaction`, with age) is shown in the status bar. Manual mode needs `Capabilities.Transactions`; DDL inside a transaction follows `SupportsDDLInTransaction`.

**Explain**: runs the dialect's explain statement (plain text plan, structured when available). `EXPLAIN ANALYZE` executes the statement, so it goes through the Guard as the statement it explains.

## 4. Data editing

1. The UI opens an edit session on a result that came from a single table (`OpenEditSession(executionId)` or from a table viewer). The core checks: one source table, columns map to real columns, and a key exists (primary key, else a unique non-null index). No key means `NO_PRIMARY_KEY` and the grid is read-only with that reason shown.
2. Changes are staged as `insert row`, `update cell(s)`, `delete row`. Nothing touches the database yet.
3. `Preview` returns the exact statements. Updates and deletes carry the key and, when the database supports it, the original values of changed columns in the WHERE clause so a concurrent change is detected.
4. `Commit` runs everything in one transaction (when the database has transactions). Each statement must affect exactly the rows expected; a mismatch rolls back and reports which row.
5. After commit the pages are refreshed.

Values typed in the grid are converted using the column type (numbers, booleans, dates, JSON); invalid input is rejected in the edit session with the column name in the message.

Connection mode applies: `read-only` blocks `Commit`; `ask` shows the preview as an approval step.

## 5. Schema changes as plans

Every DDL action (create, alter, rename, copy, truncate, drop) is two steps:
1. `Plan*` builds a **DdlPlan**: ordered statements, warnings (data loss, locks, not reversible), and an id valid for 10 minutes.
2. `ApplyDdlPlan(planId)` runs the statements. Where the database supports transactional DDL they run in one transaction; otherwise the result lists what ran before a failure.

Destructive plans (`drop`, `truncate`) require the user to type the object name in the UI before the apply button enables. The core also stores the confirmation text in the apply call and checks it.

Table design is a full object (columns, indexes, keys, comment, engine, charset) compared with the current design to build `ALTER` statements; the dialect decides what can be altered in place and what needs a rebuild, and says so in warnings.

## 6. Transfer tasks

A task has `kind (import | export | run-file | copy-table)`, a spec, state, counters and a log.

**State machine**: `queued → running → (completed | failed | cancelled)`; `failed` and `cancelled` can go to `queued` with `Resume`.

**Import pipeline**: reader (CSV, XLSX, JSON, JSON Lines) → mapper (column mapping, type parsing with the chosen date and number formats) → batcher (default 1,000 rows, or bulk mode where the driver offers it) → writer inside transactions per batch.
- Error policy: `stop`, `skip-and-log`. Duplicate key policy: `fail`, `skip`, `replace` (only where the dialect has a safe form).
- Checkpoint after each committed batch: file hash and next row offset. Resume checks the hash.
- Rejected rows go to an error artifact file (CSV with reason column).
- A template stores mapping and formats under a name for reuse.

**Export**: streams from a fresh execution into the writer; formats CSV, XLSX, JSON, JSON Lines, SQL INSERT, structure only, structure and data. Output goes to a user-picked path; the task keeps the path as the artifact. XLSX writing is streamed and capped at the sheet limit with a warning.

**Run SQL file**: statements are read one at a time with the tokenizer; errors follow the policy; progress is bytes read over file size.

**Concurrency**: `maxConcurrentTasks` workers (default 4). Tasks that use the same session are serialised. A task cannot start on a connection in `read-only` mode unless it only reads (export).

**Quit**: when the user quits with running tasks or open transactions, the app lists them and asks: wait, cancel them, or quit anyway. **App restart**: tasks that were `running` become `failed` with the reason "app closed" and can be resumed.

## 7. Diff, ER, dashboards

- **Diff**: both sides are read through SchemaService into the normalised model, compared by name, then by column details. Output items: `added | removed | changed` with object, detail and the statements to apply to the target. Statements come from the dialect of the target and are applied only through a DDL plan.
- **ER**: model = tables in scope plus foreign keys. Layout positions are saved per connection and scope. Auto layout runs in the UI.
- **Dashboards**: a chart is `{sql, connection, chartType, mapping, options}`. Running a chart executes its SQL with a row cap and returns rows; the UI draws it. A dashboard is an ordered grid of chart cards with a refresh rule (`never | every N minutes | daily at HH:MM` while the app is open).

## 8. Key-value stores

`KeyValueService` serves Redis: scan with pattern and cursor, get by type (string, list, hash, set, zset, stream, JSON), set, delete, set TTL, rename. Values are size-limited with "load more". Destructive calls follow the same connection modes.

## 9. History, saved queries, workspace state

- **History**: every execution, admin action and task start. Fields: time, connection, session catalog and schema, SQL, duration, rows, status, error. Retention 90 days or 50,000 rows, whichever is less (settings). Search is full-text.
- **Saved queries** belong to a connection (or none) and a folder; they are the "consoles" the tree shows.
- **Workspace state** (open tabs, active tab, panel sizes, tree expansion) is saved on change with a 1 s debounce and restored on start; tabs reconnect lazily.
- **Text-file workspace**: a list of local folders; the core lists `.sql` and `.txt` files and reads and writes them on request. Paths must come from a dialog or the saved list.

## 10. Admin features

- Accounts and grants: list accounts, show grants, build create, alter and drop statements, preview, apply through the plan mechanism. Supported for databases with `UserAdmin`.
- Active transactions: list (database-specific query) with age, user, statement; "kill" is a plan.
- Routines: run a function or procedure with a parameter form; migrate routines between connections by reading the definition, converting names, and producing a plan for the target.

## 11. Validation and limits at the boundary

Each adapter validates before calling core: required fields, string lengths (names 200, SQL 5 MB), enum values, id formats (UUIDv7), counts (page size 1 to 5,000), paths. The core re-checks business rules. Errors name the field.

## 12. Idempotency and conflicts

- Save calls carry an `updatedAt` stamp; a stale stamp returns `CONFLICT` (protects two windows or an agent editing the same record).
- Commit, apply and approve calls are idempotent by id: repeating a finished call returns the stored result.
- Delete calls on missing ids succeed quietly.

## 13. Non-functional targets

| Item | Target |
|---|---|
| Open connection to usable tree | under 1 s on a local database |
| First page of a simple query | driver time plus under 20 ms of our overhead |
| Cancel to stop | under 1 s for drivers with native cancel |
| Memory per open console | under 20 MB plus buffered rows |
| App database writes | batched, never on the UI call path for history |
