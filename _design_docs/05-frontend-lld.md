# Frontend low-level design

TypeScript and React, written to the house TypeScript rules. Code shown here is the shape we will write, not final files. Structure rules are in `_architecture_docs/08-frontend-architecture.md`.

## 1. Project setup

```
frontend/
  package.json  pnpm-lock.yaml  vite.config.ts  tsconfig.json  oxlint config
  src/
    gen/  api/  features/  components/  state/  lib/  app/  styles/  i18n/
  tests/           all frontend tests and helpers (fake core)
  e2e/             Playwright specs
```

`tsconfig.json` (bundler build, type-check only):

```json
{
  "compilerOptions": {
    "strict": true, "noUncheckedIndexedAccess": true, "skipLibCheck": true,
    "esModuleInterop": true, "isolatedModules": true, "verbatimModuleSyntax": true,
    "moduleDetection": "force", "resolveJsonModule": true, "allowJs": true,
    "target": "es2022", "lib": ["es2022", "dom", "dom.iterable"],
    "module": "Preserve", "noEmit": true, "jsx": "react-jsx", "noImplicitOverride": true,
    "paths": { "@/*": ["./src/*"] }
  },
  "include": ["src", "test", "e2e"]
}
```

Linter: oxlint (the Vite template default) with the rules below; switch to ESLint with typescript-eslint only if a rule such as the hex-colour ban cannot be expressed in oxlint. Rules: `no-explicit-any`, `method-signature-style: property`, `no-redeclare`, `consistent-type-imports`, `no-non-null-assertion`, `no-restricted-imports` (layer rules), and a custom rule banning hex colours in component files.

## 2. Branded ids and value sets

```ts
// api/ids.ts
type Brand<TBase, TTag extends string> = TBase & { readonly __brand: TTag }

export type ConnectionId = Brand<string, "ConnectionId">
export type SessionId = Brand<string, "SessionId">
export type ExecutionId = Brand<string, "ExecutionId">
export type EditSessionId = Brand<string, "EditSessionId">
export type TaskId = Brand<string, "TaskId">
export type PlanId = Brand<string, "PlanId">

// The only place a brand is applied: values that came from the core.
export const asConnectionId = (value: string): ConnectionId => value as ConnectionId
```

```ts
// api/values.ts  (const objects instead of enums)
export const AccessMode = { ReadOnly: "read-only", Ask: "ask", Full: "full" } as const
export type AccessMode = (typeof AccessMode)[keyof typeof AccessMode]

export const Environment = { Dev: "dev", Test: "test", Prod: "prod" } as const
export type EnvironmentKind = (typeof Environment)[keyof typeof Environment]
```

## 3. Discriminated unions at the boundary

Generated Go types carry a `kind` string and optional fields. `api/` converts them once.

```ts
// api/cell.ts
export type Cell =
  | { readonly kind: "null" }
  | { readonly kind: "bool"; readonly value: boolean }
  | { readonly kind: "int"; readonly value: number | string } // string when beyond 2^53
  | { readonly kind: "float"; readonly value: number }
  | { readonly kind: "decimal"; readonly text: string }
  | { readonly kind: "text"; readonly text: string; readonly truncated: boolean; readonly size: number }
  | { readonly kind: "bytes"; readonly previewHex: string; readonly size: number }
  | { readonly kind: "time"; readonly text: string }
  | { readonly kind: "json"; readonly text: string }
  | { readonly kind: "other"; readonly text: string; readonly typeName: string }

export type ExecutionState =
  | { readonly status: "queued" }
  | { readonly status: "running"; readonly startedAt: string }
  | { readonly status: "streaming"; readonly rowsBuffered: number; readonly forwardOnly: boolean }
  | { readonly status: "done"; readonly rowCount: number | null; readonly rowsAffected: number | null; readonly durationMs: number }
  | { readonly status: "failed"; readonly error: CoreError }
  | { readonly status: "cancelled" }

export type TunnelState =
  | { readonly state: "none" }
  | { readonly state: "starting" }
  | { readonly state: "up" }
  | { readonly state: "degraded"; readonly message: string }
  | { readonly state: "failed"; readonly message: string }
```

Narrowing is done on the tag before reading fields:

```ts
export function describeExecution(state: ExecutionState): string {
  switch (state.status) {
    case "done": return `${state.rowCount ?? state.rowsAffected ?? 0} rows in ${state.durationMs} ms`
    case "failed": return state.error.message
    case "streaming": return `${state.rowsBuffered} rows loaded`
    default: return state.status
  }
}
```

## 4. Errors

```ts
// api/errors.ts
export const ErrorCode = { ConnFailed: "CONN_FAILED", ReadonlyBlocked: "READONLY_BLOCKED", /* ... all codes */ } as const
export type ErrorCode = (typeof ErrorCode)[keyof typeof ErrorCode]

export class CoreError extends Error {
  override readonly name = "CoreError"
  constructor(
    readonly code: ErrorCode,
    message: string,
    readonly detail: string | undefined,
    readonly retryable: boolean,
    readonly requestId: string,
  ) { super(message) }
}

export function isCoreError(value: unknown): value is CoreError {
  return value instanceof CoreError
}
```

Generated calls reject with plain objects; `api/call.ts` converts the first thing that arrives into a `CoreError` (checking every field it claims) and rethrows anything unexpected unchanged. Components never use `catch (e: any)`; they receive `unknown` and use `isCoreError`.

## 5. The api layer

One file per service, each function typed and with its return type annotated.

```ts
// api/connections.ts
import { Call } from "./call"

export interface ConnectionSummary { /* fields */ }

export function listConnections(signal?: AbortSignal): Promise<readonly ConnectionSummary[]> {
  return Call.ConnectionService.ListConnections({}, signal).then((r) => r.items.map(toSummary))
}
```

`toSummary` brands ids and converts tagged structs into unions. The function bodies are thin; mapping functions are unit-tested with fixtures.

## 6. Core events

```ts
// api/events.ts
export type EventMap = {
  "connection.state": { connectionId: ConnectionId; state: "opening" | "open" | "degraded" | "closed" | "failed"; message?: string }
  "tunnel.state": { connectionId: ConnectionId; kind: string; state: TunnelState }
  "query.columns": { executionId: ExecutionId; columns: readonly ColumnInfo[] }
  "query.rows": { executionId: ExecutionId; firstRow: number; rows: readonly (readonly Cell[])[]; hasMore: boolean }
  "query.done": { executionId: ExecutionId; state: Extract<ExecutionState, { status: "done" }> }
  "task.progress": { taskId: TaskId; done: number; total: number | null; message?: string }
  "ai.token": { messageId: string; kind: "text" | "thinking"; text: string }
  "terminal.data": { terminalId: string; data: string }
  // ...
}

export function onCoreEvent<TName extends keyof EventMap>(
  name: TName,
  handler: (payload: EventMap[TName]) => void,
): () => void
```

React hook:

```ts
export function useCoreEvent<TName extends keyof EventMap>(name: TName, handler: (payload: EventMap[TName]) => void) {
  const latest = useRef(handler)
  latest.current = handler
  useEffect(() => onCoreEvent(name, (payload) => latest.current(payload)), [name])
}
```

## 7. Data fetching with TanStack Query

Query keys come from one factory per feature (`as const` tuples) so invalidation is exact.

```ts
export const connectionKeys = {
  all: ["connections"] as const,
  list: () => [...connectionKeys.all, "list"] as const,
  detail: (id: ConnectionId) => [...connectionKeys.all, "detail", id] as const,
}
export const schemaKeys = {
  objects: (sessionId: SessionId, scope: Scope, kind: ObjectKind, search: string) =>
    ["schema", sessionId, scope, kind, search] as const,
}
```

Rules: every `queryFn` forwards `signal` to the call so navigating away cancels it; mutations invalidate by key; results that stream (rows, tokens) bypass Query and use the stores below.

## 8. UI state stores (Zustand)

| Store | Holds | Notes |
|---|---|---|
| `workspaceStore` | open tabs, active tab id, tab order, preview tab | tab is a union |
| `layoutStore` | panel sizes and visibility | synced to core settings, debounced |
| `explorerStore` | expanded nodes, selection, filter text | |
| `resultStore` | per execution: columns, page cache, selection, edit overlay | cleared on `CloseExecution` |
| `aiStore` | active chat id, streaming buffers, pending approvals | tokens appended via ref and flushed every 50 ms |
| `paletteStore` | open flag, prefix, recent items | |

```ts
export type Tab =
  | { readonly kind: "console"; readonly id: TabId; readonly sessionId: SessionId; readonly title: string; readonly dirty: boolean }
  | { readonly kind: "table"; readonly id: TabId; readonly sessionId: SessionId; readonly ref: ObjectRef; readonly preview: boolean }
  | { readonly kind: "designer"; readonly id: TabId; readonly sessionId: SessionId; readonly ref: ObjectRef | null }
  | { readonly kind: "ddl"; readonly id: TabId; readonly sessionId: SessionId; readonly ref: ObjectRef }
  | { readonly kind: "er"; readonly id: TabId; readonly sessionId: SessionId; readonly scope: Scope }
  | { readonly kind: "diff"; readonly id: TabId; readonly left: DiffSide; readonly right: DiffSide }
  | { readonly kind: "keyvalue"; readonly id: TabId; readonly sessionId: SessionId }
  | { readonly kind: "text-file"; readonly id: TabId; readonly folderId: string; readonly relPath: string }
```

Stores expose small selectors; components subscribe to the slice they use (`useWorkspaceStore((s) => s.activeTabId)`).

## 9. Features and main components

| Feature | Key components | Notes |
|---|---|---|
| `connections` | `ConnectionDialog`, `TypePicker`, `TunnelForm`, `TestReportList`, `ImportConnectionsDialog` | form with react-hook-form and a Zod schema per database type's required fields |
| `explorer` | `ExplorerTree` (virtual), `TreeNodeRow`, `NodeContextMenu`, `ExplorerSearch` | nodes loaded per level; keys from `schemaKeys` |
| `editor` | `ConsoleTab`, `SqlEditor`, `EditorToolbar`, `ScopePicker`, `ParamsDialog` | `SqlEditor` wraps Monaco; completion in `completion/` |
| `results` | `ResultPanel`, `ResultTabs`, `DataGrid`, `FilterBar`, `CellViewer`, `CopyAsMenu`, `ChipsRow` | `DataGrid` adapts the canvas grid |
| `data-edit` | `EditBar`, `PendingList`, `PreviewDialog` | edit overlay lives in `resultStore` |
| `table-designer` | `ColumnGrid`, `IndexList`, `KeyList`, `SqlPreview`, `PlanDialog` | |
| `ai` | `AiPanel`, `AskWorkspace`, `MessageList`, `SqlBlock`, `ApprovalCard`, `ProviderSettings` | |
| `dashboards` | `DashboardGrid`, `ChartCard`, `ChartEditor`, `PresentationMode` | ECharts loaded lazily |
| `tasks` | `TaskList`, `TaskDrawer`, `ImportWizard`, `ExportDialog` | |
| `terminal` | `TerminalPanel`, `TerminalTabs` | xterm.js lazy |
| `er`, `diff`, `keyvalue`, `admin` | one screen each | |
| `settings` | `SettingsDialog` sections, `ShortcutEditor` | |

## 10. SQL editor internals

- `createEditor` creates a Monaco model and editor with: the SQL language registered per dialect (Monarch tokenizer), theme from tokens (`defineTheme`), keybindings from `commands`, a completion item provider, a hover provider, markers (statement split markers and guard hints), and a run glyph in the margin. Models are disposed when a tab closes; the editor and its workers load with a dynamic `import()`.
- **Completion engine** (`features/editor/completion/`):
  1. A worker receives a **metadata snapshot** (tables, columns, functions for the active session and scope) and the document text.
  2. It parses a light context at the cursor: current statement, clause (`SELECT`, `FROM`, `JOIN ... ON`, `WHERE`), aliases, qualifier before the dot.
  3. It returns ranked items: columns for the aliased tables first, tables, functions, keywords, snippets; join conditions from foreign keys after `ON`.
  4. Results are cached per (snapshot version, clause, prefix).
- The snapshot is built from `ListObjects` and `GetTable` calls the explorer already made, plus a background prefetch of column lists for the most-used tables.
- Hover uses `GetHover` with a 300 ms delay.

## 11. Result grid adapter

```ts
export interface GridDataSource {
  readonly columns: readonly ColumnInfo[]
  readonly rowCount: number | null            // null while unknown
  getRow: (index: number) => readonly Cell[] | undefined   // undefined = not loaded yet
  ensureRange: (from: number, count: number) => void       // triggers FetchPage
}
```

- The grid asks `getRow` per visible cell; missing rows draw a skeleton and `ensureRange` is called with a debounce of 30 ms.
- Page cache: a `Map<number, readonly Cell[][]>` keyed by page index (size 500), at most 40 pages kept; older pages evicted (the core can serve them again).
- Selection and copy work on the cache; copying a range wider than the cache asks the core (`CopyAs`).
- Edit overlay: `Map<RowKey, Map<ColumnIndex, Cell>>`; drawn over cache values.
- A "view as table" fallback renders the visible window as a real `<table>` for screen readers.

## 12. AI streaming

`ai.token` events append to a per-message buffer in a ref; a 50 ms timer copies the buffer to state. Markdown renders with raw HTML disabled; code blocks use `SqlBlock`. A tool-call row shows state from `ai.toolcall`. `ai.pending` adds an `ApprovalCard`; approving calls `ApproveAction` with the action id.

## 13. Commands and shortcuts

```ts
export type Command = {
  readonly id: CommandId
  readonly title: string                 // from the message catalog
  readonly defaultBinding: Binding | null
  readonly when: (ctx: AppContext) => boolean
  readonly run: (ctx: AppContext) => void | Promise<void>
}
export const commands = [ /* ... */ ] as const satisfies readonly Command[]
```

One registry feeds the palette, menus, tooltips and the shortcut editor. User rebinding is stored through `Settings.SetShortcut`.

## 14. Forms and validation

User input is validated with Zod at the form edge:

```ts
const sshSchema = z.object({
  host: z.string().min(1), port: z.coerce.number().int().min(1).max(65535),
  user: z.string().min(1), auth: z.discriminatedUnion("kind", [
    z.object({ kind: z.literal("password") }),
    z.object({ kind: z.literal("key"), keyPath: z.string().min(1) }),
    z.object({ kind: z.literal("agent") }),
  ]),
})
export type SshForm = z.infer<typeof sshSchema>
```

The core validates again; the form shows the core's field-level error if it disagrees.

## 15. Component rules (from the TypeScript rules)

- Props are exported `type`s; wrappers over HTML elements use `interface Props extends React.ComponentProps<"button">`.
- Renderable props and `children` are `React.ReactNode`; no `JSX.Element`.
- No return-type annotation on components; return types on exported functions and hooks.
- Variants with different props use a discriminated union of props.
- No `React.FC`, no `as` prop polymorphism, no enums, no `any`, no `!`.
- Accept only the data a component uses (a row component takes a `NodeRow`, not the whole tree).

## 16. Testing

| Target | How |
|---|---|
| mapping functions in `api/` | Vitest with generated-type fixtures; exhaustive switch checks via `never` |
| stores | Vitest, no React |
| completion engine | table-driven cases (text, cursor, snapshot, expected top items) |
| grid adapter | simulated `FetchPage` with delays; check eviction and skeleton calls |
| components | Testing Library with the fake core; keyboard paths included |
| flows | Playwright against the test HTTP adapter and Docker databases (see test plan) |
| types | `tsc` in CI; library-style type tests only for `api/` helpers that carry generics |

## 17. Build and performance checks

- `pnpm typecheck` (`tsc`), `pnpm lint`, `pnpm test`, `pnpm build` in CI order.
- Bundle report on each build; CI fails if the initial chunk grows past the budget in the architecture doc.
- A dev-only performance overlay shows frame time, rows loaded and event rates.
