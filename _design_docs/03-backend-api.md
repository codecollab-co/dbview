# Backend API

The contract between the core and every caller (UI, CLI, MCP). Contract version: **1** (a number in `System.GetAppInfo`; bumped on any breaking change).

## 1. Conventions

| Topic | Rule |
|---|---|
| Style | Remote procedure calls, named `Service.Method`. The UI uses generated Wails bindings; MCP and CLI use the same methods through adapters. |
| Inputs | One request object per call (`{...}`), never positional lists. Unknown fields are rejected by MCP and CLI adapters. |
| Outputs | One response object. No bare arrays at top level, so fields can be added later. |
| Errors | `{code, message, detail?, retryable, risk?, hint?, nextAction?, requestId}`. Codes are listed in the backend architecture doc and are stable. Callers branch on `code`, never on message text. |
| IDs | UUIDv7 strings. Typed per entity. |
| Time | ISO 8601 UTC strings; durations in milliseconds as integers. |
| Pagination | `{pageSize, cursor?}` in, `{items, nextCursor?}` out. Cursors are opaque. Page size 1 to 5,000, default 200. |
| Long work | Calls that may take long return a handle immediately (`executionId`, `taskId`) and report through events. |
| Cancellation | Every handle has a `Cancel` call; closing a session cancels its executions. |
| Idempotency | `Save*` carry `updatedAt` (stale → `CONFLICT`). `Apply*` and `Approve*` are idempotent by id. |
| Secrets | Never in responses. A secret field in a request is write-only; responses return `hasSecret: true`. |
| Versioning | Additive changes (new optional fields, new methods) keep the version. Removals or meaning changes bump it. MCP tool schemas follow the same rule. |
| Limits | SQL text 5 MB; names 200 characters; page size 5,000; chat message 200 KB. |

## 2. Services and methods

`R` = read-only call, safe to repeat. `W` = changes something.

### 2.1 ConnectionService

| Method | Input | Output | Notes |
|---|---|---|---|
| ListConnections R | `{}` | `{items: ConnectionSummary[]}` | includes group, color, environment, mode, state |
| GetConnection R | `{id}` | `Connection` | secrets as `hasSecret` |
| SaveConnection W | `{connection, secret?, updatedAt?}` | `Connection` | create when no id |
| DeleteConnection W | `{id}` | `{}` | closes sessions, removes secrets |
| TestConnection R | `{connection, secret?}` | `TestReport{steps[]}` | no session left open |
| OpenConnection W | `{id}` | `ConnectionInfo{serverVersion, hierarchy, caps}` | emits `connection.state` |
| CloseConnection W | `{id}` | `{}` | |
| OpenSession W | `{connectionId, catalog?, schema?}` | `SessionInfo` | one per console |
| CloseSession W | `{sessionId}` | `{}` | |
| SetSessionScope W | `{sessionId, catalog?, schema?}` | `SessionInfo` | like USE |
| ListGroups R / SaveGroup W / DeleteGroup W | | | tree groups |
| MoveItems W | `{ids[], groupId?, beforeId?}` | `{}` | reorder and regroup |
| SetConnectionColor W | `{id, color}` | `{}` | |
| ListDatabaseTypes R | `{}` | `{items: DatabaseTypeInfo[]}` | the 68 types with defaults and caps |
| ImportConnections W | `{source: "dbeaver"\|"navicat"\|"datagrip"\|"dbview", path}` | `ImportReport{created, skipped, needsSecret}` | |
| ExportConnections W | `{ids[], path, includeSecrets}` | `{}` | |
| ListDriverFiles R | `{typeId?}` | `{items}` | jar name, hash, source |
| UploadDriver W | `{typeId, path}` | `DriverFile` | |
| DownloadDriver W | `{typeId, versionId?}` | `{taskId}` | where licence allows |
| DeleteDriverFile W | `{id}` | `{}` | |
| CheckJava R | `{}` | `{found, version?, path?}` | |

### 2.2 SchemaService

| Method | Input | Output | Notes |
|---|---|---|---|
| ListCatalogs R | `{sessionId}` | `{items}` | |
| ListSchemas R | `{sessionId, catalog?}` | `{items}` | |
| ListObjects R | `{sessionId, scope, kind, search?, pageSize, cursor?}` | `{items, nextCursor?}` | lazy tree |
| GetTable R | `{sessionId, ref}` | `TableDetail{columns, primaryKey, indexes, foreignKeys, uniques, checks, comment, owner, engine, charset, collation, stats}` | built; shapes in `09-e2e-adapter-contract.md` 3.3 |
| GetViewDefinition R | `{sessionId, ref}` | `{sql, columns}` | |
| GetRoutine R / GetTrigger R | `{sessionId, ref}` | detail | |
| GetDDL R | `{sessionId, ref}` | `{ref, sql, source}` | built; any object kind; `source` is `server` or `catalog` |
| SearchObjects R | `{sessionId, text, kinds?, columns?, limit}` | `{matches, truncated}` | built; across the database, optionally by column name |
| RefreshMetadata W | `{sessionId, ref?}` | `{version}` | bumps cache version |
| ListColumnTypes R | `{sessionId}` | `{items}` | for the designer |
| PlanCreateTable / PlanAlterTable W | `{sessionId, design, baseRef?}` | `DdlPlan` | plan, not apply |
| PlanCreateDatabase / PlanCreateSchema | `{sessionId, name, options}` | `DdlPlan` | |
| PlanDrop | `{sessionId, ref, cascade?}` | `DdlPlan` | destructive |
| PlanRename / PlanTruncate / PlanCopyTable | `{sessionId, ref, ...}` | `DdlPlan` | copy: structure, or structure and data |
| PlanCreateView / PlanAlterView | `{sessionId, ref, sql}` | `DdlPlan` | |
| ApplyDdlPlan W | `{planId, confirmText?}` | `{results[]}` | destructive plans need the object name in `confirmText` |
| PinTable W / UnpinTable W / ListPins R | `{connectionId, ref}` | | |
| GenerateCode R | `{sessionId, ref, kind}` | `{text, language}` | kinds: `java-class`, `select`, `insert`, `update`, `crud`, `ddl-copy` |

### 2.3 QueryService

| Method | Input | Output | Notes |
|---|---|---|---|
| Execute W | `{sessionId, sql, params?, selection?, mode: "streamed"\|"paged", pageSize?, continueOnError?}` | `{executions: ExecutionInfo[]}` | one per statement; events follow |
| FetchPage R | `{executionId, from, count}` | `Page{rows, firstRow, hasMore, forwardOnly}` | served from buffer or cursor |
| GetPage R | `{executionId, page}` | `Page` | paged mode |
| Cancel W | `{executionId}` | `{}` | |
| CloseExecution W | `{executionId}` | `{}` | frees buffer |
| CountRows R | `{sessionId, sql \| ref, filter?}` | `{count}` | separate statement |
| Explain R | `{sessionId, sql}` | `PlanView` | |
| SetTransactionMode W | `{sessionId, mode: "auto"\|"manual"}` | `{state}` | needs `Transactions` capability |
| Commit W / Rollback W | `{sessionId}` | `{state}` | manual mode only |
| GetTransactionState R | `{sessionId}` | `{mode, inTransaction, ageMs?}` | |
| FormatSQL R | `{sql, typeId}` | `{sql}` | |
| SplitStatements R | `{sql, typeId}` | `{ranges[]}` | for "run current statement" |
| GetHover R | `{sessionId, sql, offset}` | `{markdown?}` | |
| GetCellValue R | `{executionId, row, col, sink: "memory"\|"file", path?}` | `{value \| path}` | full value |
| ExportResult W | `{executionId, format, path, options}` | `{taskId}` | |
| TableData R | `{sessionId, ref, filter?, sort?, pageSize}` | `ExecutionInfo` | table viewer; paged mode, keyset when keyed |
| ListHistory R | `{filter, pageSize, cursor?}` | `{items, nextCursor?}` | full-text search |
| DeleteHistory W / ClearHistory W | `{ids[]}` / `{olderThan?}` | `{}` | |
| ListSavedQueries R / SaveQuery W / DeleteQuery W | | | |
| GetWorkspaceState R / SaveWorkspaceState W | `{state}` | `{}` | tabs, layout |
| ListTextFolders R / AddTextFolder W / RemoveTextFolder W | `{path}` | | text-file workspace |
| ListTextFiles R / ReadTextFile R / WriteTextFile W | `{folderId, relPath, text?}` | | path must be inside a listed folder |

### 2.4 DataEditService

| Method | Input | Output | Notes |
|---|---|---|---|
| OpenEditSession W | `{executionId}` | `EditSessionInfo{editable, reason?, keyColumns}` | `NO_PRIMARY_KEY` as reason |
| StageInsert / StageUpdate / StageDelete W | `{editSessionId, ...}` | `{pendingCount}` | values typed as cells |
| Revert W | `{editSessionId, changeId?}` | `{pendingCount}` | one or all |
| ListPending R | `{editSessionId}` | `{items}` | |
| PreviewPending R | `{editSessionId}` | `{statements[]}` | exact SQL |
| Commit W | `{editSessionId, approvalId?}` | `{applied, results[]}` | single transaction |
| Discard W | `{editSessionId}` | `{}` | |
| CopyAs R | `{executionId, rows[], kind}` | `{text}` | kinds: `insert`, `update`, `in-list`, `csv`, `json`, `markdown` |

### 2.5 TransferService (tasks)

| Method | Input | Output | Notes |
|---|---|---|---|
| PreviewImport R | `{path, format, options}` | `ImportPreview{sheets, columns, sample}` | |
| StartImport W | `{sessionId, target, mapping, formats, policy, mode, templateId?}` | `{taskId}` | |
| StartExport W | `{sessionId, sources[], format, path, options}` | `{taskId}` | sources: tables or a query |
| RunSqlFile W | `{sessionId, path, policy}` | `{taskId}` | |
| ListTasks R / GetTask R | | `Task` | state, counters |
| GetTaskLog R | `{taskId, cursor?}` | `{lines, nextCursor?}` | |
| CancelTask W / ResumeTask W / DeleteTask W | `{taskId}` | `{}` | |
| OpenArtifact W | `{taskId, which}` | `{}` | opens the file in the OS |
| ListImportTemplates R / SaveImportTemplate W / DeleteImportTemplate W | | | |

### 2.6 AdminService, DiffService, ErService, KeyValueService

| Method | Input | Output |
|---|---|---|
| Admin.ListAccounts R | `{sessionId}` | `{items}` |
| Admin.GetAccountGrants R | `{sessionId, account}` | `{grants}` |
| Admin.PlanAccountChange W | `{sessionId, change}` | `DdlPlan` (apply with `ApplyDdlPlan`) |
| Admin.ListActiveTransactions R | `{sessionId}` | `{items}` |
| Admin.PlanKillTransaction W | `{sessionId, id}` | `DdlPlan` |
| Admin.PreviewRoutineCall R / RunRoutine W | `{sessionId, ref, args}` | `{sql}` / `ExecutionInfo` |
| Admin.PlanRoutineMigration W | `{fromSessionId, toSessionId, refs[]}` | `DdlPlan` |
| Diff.Compare R | `{left, right, options}` | `DiffResult{items}` |
| Diff.BuildSyncPlan W | `{diffId, selection[]}` | `DdlPlan` |
| Er.GetModel R | `{sessionId, scope}` | `ErModel{tables, relations, layout?}` |
| Er.SaveLayout W | `{connectionId, scope, layout}` | `{}` |
| Kv.Scan R | `{sessionId, pattern, cursor?, type?}` | `{keys, nextCursor?}` |
| Kv.Get R / Set W / Delete W / SetTTL W / Rename W | `{sessionId, key, ...}` | value or `{}` |

### 2.7 DashboardService

| Method | Input | Output |
|---|---|---|
| ListDashboards R / SaveDashboard W / DeleteDashboard W | | |
| ListCharts R / SaveChart W / DeleteChart W | | |
| RunChart R | `{chartId, rowLimit?}` | `{columns, rows}` |
| PinResultAsChart W | `{executionId, chart, dashboardId}` | `Chart` |

### 2.8 AIService

| Method | Input | Output | Notes |
|---|---|---|---|
| ListProviders R / SaveProvider W / DeleteProvider W | | | key write-only |
| TestProvider R | `{providerId}` | `{ok, message}` | |
| ListModels R | `{providerId}` | `{items}` | |
| ListPresets R / SavePreset W / DeletePreset W | | | |
| SendMessage W | `{chatId?, providerId, model, connectionId?, intent, text, tables?, attachments?, mode: "chat"\|"agent", presetId?}` | `{chatId, messageId}` | tokens stream as events |
| CancelGeneration W | `{messageId}` | `{}` | |
| ApproveAction W | `{actionId, decision: "approve"\|"reject", sql?}` | `{}` | `sql` only if edited (creates a new action) |
| ListChats R / GetMessages R / RenameChat W / DeleteChat W / SearchChats R | | | |
| ParseAttachment R | `{path}` | `{attachmentId, preview}` | |
| GetSentContext R | `{messageId}` | `{text}` | what was sent |
| GetUsage R | `{chatId}` | `{inputTokens, outputTokens, estimate?}` | |

### 2.9 Agent access (MCP and CLI)

| Method | Input | Output |
|---|---|---|
| Mcp.GetStatus R | `{}` | `{running, address?, tokenSet}` |
| Mcp.Start W / Stop W | `{}` | `{}` |
| Mcp.ResetToken W | `{}` | `{token}` shown once |
| Mcp.GetClientConfig R | `{connectionId?}` | `{json}` copy-ready |
| Agent.SetPolicy W | `{connectionId, policy}` | `{}` |
| Agent.ListPending R / Approve W / Reject W | | |

### 2.10 TerminalService

| Method | Input | Output |
|---|---|---|
| Open W | `{cwd?, shell?, cols, rows}` | `{terminalId}` |
| Write W | `{terminalId, data}` | `{}` |
| Resize W | `{terminalId, cols, rows}` | `{}` |
| Close W | `{terminalId}` | `{}` |

### 2.11 SettingsService and System

| Method | Input | Output |
|---|---|---|
| Settings.Get R / Update W | `{patch}` | `Settings` |
| Settings.ListShortcuts R / SetShortcut W / ResetShortcuts W | | |
| Settings.TestProxy R | `{proxy}` | `{ok, message}` |
| System.GetAppInfo R | `{}` | `{version, contractVersion, os}` |
| System.PickFile / PickFolder / PickSavePath | `{filters}` | `{path?}` |
| System.OpenPath / RevealPath | `{path}` | `{}` |
| System.ExportDiagnostics W | `{path}` | `{}` |
| Cloud.ListProfiles R | `{provider}` | `{items}` |
| Cloud.CheckCli R | `{provider}` | `{installed, loggedIn, message}` |

## 3. Events (core to UI)

| Event | Payload |
|---|---|
| `connection.state` | `{connectionId, state: opening\|open\|degraded\|closed\|failed, message?}` |
| `tunnel.state` | `{connectionId, kind, state, message?}` |
| `query.started` | `{executionId, sessionId, statementIndex}` |
| `query.columns` | `{executionId, columns[]}` |
| `query.rows` | `{executionId, firstRow, rows[], hasMore}` (first page only; later pages are pulled) |
| `query.done` | `{executionId, rowCount?, rowsAffected?, durationMs}` |
| `query.failed` | `{executionId, error}` |
| `task.state` / `task.progress` | `{taskId, state, done, total?, message?}` |
| `ai.token` | `{messageId, kind: text\|thinking, text}` |
| `ai.toolcall` | `{messageId, callId, tool, input, state: running\|done\|failed, resultPreview?}` |
| `ai.pending` | `{actionId, connectionId, sql, caller}` |
| `ai.done` | `{messageId, stopReason, usage}` |
| `terminal.data` / `terminal.exit` | `{terminalId, data}` / `{terminalId, code}` |

Delivery: at most once, in order per entity. A missed event is never fatal: after reconnect the UI re-reads state with `Get*` calls.

## 4. MCP tools (subset exposed to external agents)

Names are lower snake case. Inputs are JSON Schema with `additionalProperties: false`.

| Tool | Maps to | Default policy |
|---|---|---|
| `list_connections` | ListConnections (names, ids, type, environment, mode; only those with policy not `none`) | read |
| `get_connection` | GetConnection, no secrets | read |
| `list_databases`, `list_schemas`, `list_tables` | SchemaService | read |
| `describe_table` | GetTable | read |
| `get_ddl` | GetDDL | read |
| `run_query` | Execute with Guard (caller `mcp`), one statement, row cap 1,000 | read; writes need approval |
| `explain_query` | Explain (no ANALYZE) | read |
| `describe_capabilities` | contract version, database types, limits | read |

Creating, updating and deleting connections is not available over MCP (see `08-cli-and-agent-skill-design.md`).

Results are text plus a JSON block, truncated to a byte limit with a note.

## 5. CLI

Full design: `08-cli-and-agent-skill-design.md`. The CLI is a second adapter over the same core and exposes the same methods as `connections`, `meta` and `sql` commands, with `--json` output in the envelope below.

## 6. Mapping to the feature list

Each API method is tied to a feature in `_plan_docs/00-feature-list.md` by the parity matrix (`_plan_docs/04-parity-matrix.md`). A feature without a method, or a method without a feature, is a design bug.
