import type { DataApi, Task, TaskLogLine, TaskProgress } from './data'
import type { TxnRolledBack, TxnStatus, WorkApi } from './work'

// Domain types the UI works with. The only place that maps core payloads into
// these shapes is the Api implementation (api/http.ts, api/wails.ts, api/fake.ts).

import type { ExtApi } from './ext'
import type { NavApi } from './nav'

type Brand<TBase, TTag extends string> = TBase & { readonly __brand: TTag }
export type ConnectionId = Brand<string, 'ConnectionId'>
export type SessionId = Brand<string, 'SessionId'>
export type ExecutionId = Brand<string, 'ExecutionId'>
export type EditSessionId = Brand<string, 'EditSessionId'>
// The only places a brand is applied: values that came from the core.
export const asConnectionId = (v: string): ConnectionId => v as ConnectionId
export const asSessionId = (v: string): SessionId => v as SessionId
export const asExecutionId = (v: string): ExecutionId => v as ExecutionId
export const asEditSessionId = (v: string): EditSessionId => v as EditSessionId

export const AccessMode = { ReadOnly: 'read-only', Ask: 'ask', Full: 'full' } as const
export type AccessMode = (typeof AccessMode)[keyof typeof AccessMode]
export const Environment = { Dev: 'dev', Test: 'test', Prod: 'prod' } as const
export type Environment = (typeof Environment)[keyof typeof Environment]
export const SWATCHES = ['red', 'orange', 'amber', 'green', 'teal', 'blue', 'violet', 'pink'] as const
export type Swatch = (typeof SWATCHES)[number]

export const ErrorCode = {
  InvalidArgument: 'INVALID_ARGUMENT',
  NotFound: 'NOT_FOUND',
  Conflict: 'CONFLICT',
  Cancelled: 'CANCELLED',
  Timeout: 'TIMEOUT',
  ConnFailed: 'CONN_FAILED',
  SessionBusy: 'SESSION_BUSY',
  SessionClosed: 'SESSION_CLOSED',
  ReadonlyBlocked: 'READONLY_BLOCKED',
  NeedsApproval: 'NEEDS_APPROVAL',
  NotSupported: 'NOT_SUPPORTED',
  DatabaseError: 'DATABASE_ERROR',
  SyntaxError: 'SYNTAX_ERROR',
  NoPrimaryKey: 'NO_PRIMARY_KEY',
  Internal: 'INTERNAL',
} as const
export type ErrorCode = (typeof ErrorCode)[keyof typeof ErrorCode]

export class CoreError extends Error {
  override readonly name = 'CoreError'
  readonly code: string
  readonly detail: string | undefined
  readonly hint: string | undefined
  readonly retryable: boolean
  readonly nextAction: string | undefined
  constructor(init: { code: string; message: string; detail?: string; hint?: string; retryable?: boolean; nextAction?: string }) {
    super(init.message)
    this.code = init.code
    this.detail = init.detail
    this.hint = init.hint
    this.retryable = init.retryable ?? false
    this.nextAction = init.nextAction
  }
}
export const isCoreError = (v: unknown): v is CoreError => v instanceof CoreError

export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : 'Unknown error'
}

export type DatabaseType = {
  readonly id: string
  readonly name: string
  readonly defaultPort: number | null
  readonly dialect: string
  readonly fileBased: boolean
}

export type ConnectionState = 'closed' | 'opening' | 'open' | 'failed'
export type TlsMode = 'disable' | 'prefer' | 'require' | 'verify-full'
export type ConnectionSummary = {
  readonly id: ConnectionId
  readonly name: string
  readonly typeId: string
  readonly host: string
  readonly port: number | null
  readonly database: string
  readonly user: string
  readonly hasSecret: boolean
  readonly environment: Environment
  readonly mode: AccessMode
  readonly color: Swatch
  readonly tls: TlsMode
  /** Free-form connection options; the tunnel settings are `tunnel.*` keys (see features/connections/tunnel.ts). */
  readonly options: Readonly<Record<string, string>>
  /** The group folder this connection sits in; '' for none. */
  readonly groupId: string
  readonly position: number
}
export type ConnectionInput = Omit<ConnectionSummary, 'id' | 'hasSecret' | 'options' | 'groupId' | 'position'> & {
  readonly id?: ConnectionId
  readonly secret?: string
  readonly options?: Readonly<Record<string, string>>
  /** Applied on create only; moving later is `nav.moveItems`. */
  readonly groupId?: string
  /** The SSH password or key passphrase typed in the form and not saved yet (used by Test only). */
  readonly tunnelSecret?: string
}

/** An SSH server the core does not know yet: the fingerprint to show before the user trusts it. */
export type HostKey = { readonly host: string; readonly keyType: string; readonly fingerprint: string }
export type TunnelState = 'up' | 'degraded' | 'failed' | 'closed'

export type TestStep = { readonly name: string; readonly ok: boolean; readonly durationMs: number; readonly message?: string }
export type TestReport = { readonly ok: boolean; readonly steps: readonly TestStep[]; readonly server?: string; readonly error?: CoreError }

export type SessionInfo = {
  readonly sessionId: SessionId
  readonly connectionId: ConnectionId
  readonly serverVersion: string
  readonly schema: string
  /** The database the session is bound to ('' when the database has none). */
  readonly catalog: string
}

export type ObjectKind = 'table' | 'view' | 'materialized_view' | 'sequence' | 'function' | 'procedure' | 'trigger' | 'index' | 'type'
/** `catalog` is the database when it is not the session's own; `table` is the table of a trigger or an index; `args` tells overloaded routines apart. */
export type ObjectRef = { readonly schema: string; readonly name: string; readonly kind: ObjectKind; readonly catalog?: string; readonly table?: string; readonly args?: string }
export type TableColumn = { readonly name: string; readonly typeName: string; readonly nullable: boolean; readonly primaryKey: boolean }
export type TableDetail = { readonly ref: ObjectRef; readonly columns: readonly TableColumn[] }

export type CellKind = 'null' | 'bool' | 'int' | 'float' | 'decimal' | 'text' | 'bytes' | 'time' | 'json' | 'other'
/** A result column. `kind` says how to read a string cell. */
export type ColumnInfo = { readonly name: string; readonly typeName: string; readonly kind: CellKind; /** Source of the column for a plain single-table SELECT. */ readonly table?: string; readonly schema?: string; readonly sourceName?: string }

export type Cell =
  | { readonly kind: 'null' }
  | { readonly kind: 'bool'; readonly value: boolean }
  | { readonly kind: 'int'; readonly text: string }
  | { readonly kind: 'float'; readonly text: string }
  | { readonly kind: 'decimal'; readonly text: string }
  | { readonly kind: 'text'; readonly text: string; readonly truncated: boolean; readonly size: number }
  | { readonly kind: 'bytes'; readonly previewHex: string; readonly size: number }
  | { readonly kind: 'time'; readonly text: string }
  | { readonly kind: 'json'; readonly text: string }
  | { readonly kind: 'other'; readonly text: string; readonly typeName: string }
export type Row = readonly Cell[]

export type ExecuteMode = 'streamed' | 'paged'

export type ExecutionInfo = {
  readonly executionId: ExecutionId
  readonly sessionId: SessionId
  readonly statementIndex: number
  readonly statementCount: number
  readonly sql: string
  readonly mode: ExecuteMode
  readonly pageSize: number
}
export type Page = { readonly firstRow: number; readonly rows: readonly Row[]; readonly hasMore: boolean; readonly page?: number }

export type ExecutionState =
  | { readonly status: 'queued' }
  | { readonly status: 'running' }
  | { readonly status: 'done'; readonly rowCount: number | null; readonly rowsAffected: number | null; readonly durationMs: number }
  | { readonly status: 'failed'; readonly error: CoreError }
  | { readonly status: 'cancelled' }

export type CoreEvent =
  | { readonly type: 'query.started'; readonly executionId: ExecutionId }
  | { readonly type: 'query.columns'; readonly executionId: ExecutionId; readonly columns: readonly ColumnInfo[] }
  | { readonly type: 'query.rows'; readonly executionId: ExecutionId; readonly firstRow: number; readonly rows: readonly Row[]; readonly hasMore: boolean }
  | { readonly type: 'query.progress'; readonly executionId: ExecutionId; readonly rowsBuffered: number; readonly hasMore: boolean }
  | { readonly type: 'query.done'; readonly executionId: ExecutionId; readonly rowCount: number | null; readonly rowsAffected: number | null; readonly durationMs: number; readonly hasMore: boolean }
  | { readonly type: 'query.failed'; readonly executionId: ExecutionId; readonly error: CoreError }
  | { readonly type: 'connection.state'; readonly connectionId: ConnectionId; readonly state: ConnectionState; readonly message?: string }
  | { readonly type: 'tunnel.state'; readonly connectionId: ConnectionId; readonly kind: string; readonly state: TunnelState; readonly message?: string }
  | { readonly type: 'approval.waiting'; readonly approval: Approval; readonly pending: number }
  | { readonly type: 'approval.resolved'; readonly id: string; readonly status: ApprovalStatus; readonly pending: number }
  | { readonly type: 'ai.token'; readonly chatId: string; readonly messageId: string; readonly kind: 'text' | 'thinking'; readonly text: string }
  | { readonly type: 'ai.toolcall'; readonly chatId: string; readonly messageId: string; readonly callId: string; readonly tool: string; readonly input: string; readonly state: 'running' | 'done' | 'failed'; readonly resultPreview?: string }
  | { readonly type: 'ai.pending'; readonly chatId: string; readonly messageId: string; readonly actionId: string; readonly connectionId: string; readonly sql: string }
  | { readonly type: 'ai.done'; readonly chatId: string; readonly messageId: string; readonly stopReason: string; readonly text: string; readonly sql: readonly string[] }
  | { readonly type: 'ai.failed'; readonly chatId: string; readonly messageId: string; readonly error: CoreError }
  | { readonly type: 'txn.state'; readonly sessionId: SessionId; readonly status: TxnStatus }
  | ({ readonly type: 'txn.rolledback' } & TxnRolledBack)
  | { readonly type: 'task.state'; readonly task: Task }
  | { readonly type: 'task.progress'; readonly taskId: string; readonly progress: TaskProgress }
  | { readonly type: 'task.log'; readonly taskId: string; readonly line: TaskLogLine }

export type QueryEvent = Extract<CoreEvent, { type: `query.${string}` }>
export type AiEvent = Extract<CoreEvent, { type: `ai.${string}` }>
export const isQueryEvent = (e: CoreEvent): e is QueryEvent => e.type.startsWith('query.')
export type TaskEvent = Extract<CoreEvent, { type: `task.${string}` }>
export const isTaskEvent = (e: CoreEvent): e is TaskEvent => e.type.startsWith('task.')
export const isAiEvent = (e: CoreEvent): e is AiEvent => e.type.startsWith('ai.')

export const ProviderKind = { Anthropic: 'anthropic', OpenAiCompatible: 'openai-compatible', Gemini: 'gemini' } as const
export type ProviderKind = (typeof ProviderKind)[keyof typeof ProviderKind]
export type Provider = {
  readonly id: string
  readonly kind: ProviderKind
  readonly name: string
  readonly baseUrl: string
  readonly defaultModel: string
  readonly hasKey: boolean
  readonly isLocal: boolean
  /** Passed back untouched on save so settings the UI does not show (effort, retries) survive. */
  readonly options: Readonly<Record<string, unknown>>
}
/** `apiKey` is write-only: it goes to the core and is never read back. */
export type ProviderInput = { readonly id?: string; readonly kind: ProviderKind; readonly name: string; readonly baseUrl: string; readonly defaultModel: string; readonly options?: Readonly<Record<string, unknown>>; readonly apiKey?: string; readonly clearKey?: boolean }
export type ProviderTest = { readonly ok: boolean; readonly message: string; readonly models: readonly string[] }

export const Intent = { Chat: 'free_chat', TextToSql: 'text_to_sql', Explain: 'explain_sql', Optimize: 'optimize_sql', Fix: 'fix_error', Rewrite: 'rewrite_sql' } as const
export type Intent = (typeof Intent)[keyof typeof Intent]
export type AiMode = 'chat' | 'agent'
export type SendInput = {
  readonly chatId?: string
  readonly providerId: string
  readonly model?: string
  readonly connection?: string
  readonly intent: Intent
  readonly text: string
  readonly editorSql?: string
  readonly lastError?: string
  /** Tables the person pinned with @ (at most 8, the core's limit). */
  readonly tables?: readonly string[]
  readonly mode: AiMode
}
export type Chat = { readonly id: string; readonly title: string; readonly connectionId: string | null; readonly updatedAt: string }
export type StoredMessage = { readonly id: string; readonly role: 'user' | 'assistant' | 'tool'; readonly text: string }
export type ChatHit = { readonly chatId: string; readonly chatTitle: string; readonly messageId: string; readonly role: string; readonly excerpt: string }

export type ApprovalStatus = 'pending' | 'approved' | 'rejected' | 'expired' | 'used'
export type Approval = {
  readonly id: string
  readonly connectionId: string
  readonly connectionName: string
  readonly database?: string
  readonly schema?: string
  readonly sql: string
  readonly kind?: string
  readonly reason?: string
  readonly caller: string
  readonly status: ApprovalStatus
  readonly createdAt: string
  readonly expiresAt: string
}
export type HistoryItem = {
  readonly id: string
  readonly sql: string
  readonly connectionName: string
  readonly at: string
  readonly durationMs: number
  readonly status: string
  readonly rows: number | null
  readonly errorMessage?: string
}


export const ThemeChoice = { System: 'system', Light: 'light', Dark: 'dark' } as const
export type ThemeChoice = (typeof ThemeChoice)[keyof typeof ThemeChoice]
export type Settings = {
  readonly theme: ThemeChoice
  readonly editorFontSize: number
  readonly defaultPageSize: number
  readonly defaultRowLimit: number
  /** Page sizes the result toolbar offers (core `pageSizeOptions`). */
  readonly pageSizeOptions?: readonly number[]
}
export const DEFAULT_SETTINGS: Settings = { theme: 'system', editorFontSize: 13, defaultPageSize: 200, defaultRowLimit: 1000 }

/** What the UI saves in the workspace state (owned by the UI; validated with zod when read back). */
export type SavedTab =
  | { readonly kind: 'console'; readonly id: string; readonly title: string; readonly connectionId: string | null; readonly sql: string; readonly pinned?: boolean }
  | { readonly kind: 'table'; readonly id: string; readonly title: string; readonly connectionId: string; readonly ref: ObjectRef; readonly pinned?: boolean }
  | { readonly kind: 'view'; readonly id: string; readonly title: string; readonly connectionId: string | null; readonly view: string; readonly params: Readonly<Record<string, string>>; readonly pinned?: boolean }
export type WorkspaceState = {
  readonly schemaVersion: 1
  readonly tabs: readonly SavedTab[]
  readonly activeTabId: string | null
  readonly resultMode: ExecuteMode
  readonly explorerWidth: number
  readonly resultsHeight: number
  /** Navigation preferences (state/navPrefs.ts); validated there, so an older or newer shape never drops the tabs. */
  readonly nav?: unknown
}

export type Api = {
  readonly name: string
  /** Navigation calls: catalogs, table detail, DDL text, search, groups, saved queries, history filters, shortcuts. */
  readonly nav: NavApi
  /** Schema changes, imports, exports and tasks (contract 3.10, 3.12, 3.13). */
  readonly data: DataApi
  readonly listDatabaseTypes: () => Promise<readonly DatabaseType[]>
  readonly listConnections: () => Promise<readonly ConnectionSummary[]>
  readonly saveConnection: (input: ConnectionInput) => Promise<ConnectionSummary>
  readonly deleteConnection: (id: ConnectionId) => Promise<void>
  readonly testConnection: (input: ConnectionInput) => Promise<TestReport>
  readonly openConnection: (id: ConnectionId) => Promise<SessionInfo>
  readonly closeConnection: (id: ConnectionId) => Promise<void>
  readonly openSession: (id: ConnectionId) => Promise<SessionInfo>
  readonly closeSession: (id: SessionId) => Promise<void>
  /** Names of the user schemas (system schemas are left out). */
  readonly listSchemas: (s: SessionId) => Promise<readonly string[]>
  readonly listObjects: (s: SessionId, schema: string, kind: ObjectKind) => Promise<readonly ObjectRef[]>
  readonly getTable: (s: SessionId, ref: ObjectRef) => Promise<TableDetail>
  /** Rejects NEEDS_APPROVAL when the guard wants a confirm; call again with approved: true. */
  readonly execute: (req: { sessionId: SessionId; sql: string; mode: ExecuteMode; pageSize: number; approved?: boolean }) => Promise<readonly ExecutionInfo[]>
  readonly fetchPage: (e: ExecutionId, from: number, count: number) => Promise<Page>
  readonly getPage: (e: ExecutionId, page: number) => Promise<Page>
  readonly cancel: (e: ExecutionId) => Promise<void>
  readonly closeExecution: (e: ExecutionId) => Promise<void>
  readonly listHistory: () => Promise<readonly HistoryItem[]>
  /** Results, data editing, transactions and editor tools (api/work.ts). */
  readonly work: WorkApi
  /** Temporary clients for backend services that are still being added (api/ext.ts). Absent on the fake adapter. */
  readonly ext?: ExtApi
  readonly getSettings: () => Promise<Settings>
  readonly updateSettings: (patch: Partial<Settings>) => Promise<Settings>
  readonly getWorkspaceState: () => Promise<unknown>
  readonly saveWorkspaceState: (s: WorkspaceState) => Promise<void>
  readonly uiReady: (label: string, text: string) => Promise<void>
  readonly listProviders: () => Promise<readonly Provider[]>
  readonly saveProvider: (input: ProviderInput) => Promise<Provider>
  readonly testProvider: (id: string) => Promise<ProviderTest>
  readonly deleteProvider: (id: string) => Promise<void>
  readonly listModels: (id: string) => Promise<readonly string[]>
  /** Returns at once; the answer streams as ai.* events. */
  readonly sendMessage: (input: SendInput) => Promise<{ readonly chatId: string; readonly messageId: string }>
  readonly cancelGeneration: (messageId: string) => Promise<void>
  readonly listChats: () => Promise<readonly Chat[]>
  readonly getMessages: (chatId: string) => Promise<readonly StoredMessage[]>
  readonly deleteChat: (chatId: string) => Promise<void>
  readonly searchChats: (query: string) => Promise<readonly ChatHit[]>
  /** The exact text that went to the model for this answer. */
  readonly getSentContext: (messageId: string) => Promise<string>
  readonly listApprovals: (status?: ApprovalStatus) => Promise<readonly Approval[]>
  readonly decideApproval: (id: string, decision: 'approve' | 'reject') => Promise<Approval>
  /** Write-only SSH password or key passphrase of the connection's tunnel; empty removes it. */
  readonly setTunnelSecret: (id: ConnectionId, secret: string) => Promise<void>
  readonly trustHostKey: (req: { connectionId?: ConnectionId; host: string; fingerprint: string }) => Promise<void>
  readonly onEvent: (handler: (e: CoreEvent) => void) => () => void
}
