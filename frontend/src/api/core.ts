// Maps the core's JSON contract (_design_docs/09-e2e-adapter-contract.md) onto the Api type.
// The core is our own code in the same release, so its payloads are not re-validated;
// each cast below is the single trusted boundary.
import { createDataApi, toProgress, toTask } from './data'
import { createExtApi } from './ext'
import { createNavApi } from './nav'
import { createWorkApi, toTxnStatus } from './work'
import {
  asConnectionId, asExecutionId, asSessionId, CoreError, DEFAULT_SETTINGS, ErrorCode,
  type Api, type Cell, type CellKind, type ColumnInfo, type ConnectionInput, type ConnectionSummary,
  type CoreEvent, type DatabaseType, type ExecutionId, type ExecutionInfo, type HistoryItem, type ObjectKind,
  type ObjectRef, type Page, type Row, type SessionInfo, type Settings, type Swatch, SWATCHES,
  type TableDetail, type TestReport, type TlsMode, type AccessMode, type Environment,
  type Approval, type Chat, type ChatHit, type Provider, type ProviderKind, type StoredMessage, type TunnelState,
} from './types'

export type Transport = {
  readonly name: string
  readonly call: (method: string, request: object, signal?: AbortSignal) => Promise<unknown>
  /** Subscribes to every core event by name; returns an unsubscribe function. */
  readonly subscribe: (names: readonly string[], handler: (name: string, payload: unknown) => void) => () => void
}

type ErrorBody = { code: string; message: string; detail?: string; hint?: string; nextAction?: string; retryable?: boolean }
export const toCoreError = (b: ErrorBody): CoreError =>
  new CoreError({ code: b.code, message: b.message, detail: b.detail, hint: b.hint, retryable: b.retryable, nextAction: b.nextAction })

type WireConn = {
  id: string; name: string; typeId: string; color?: string; environment?: string; mode?: string
  host?: string; port?: number; database?: string; user?: string; tls?: string; hasSecret?: boolean; options?: Record<string, string>; groupId?: string; position?: number
}
type WireProvider = { id: string; kind: ProviderKind; name: string; baseUrl?: string; defaultModel?: string; hasKey: boolean; options?: Record<string, unknown>; isLocal: boolean }
type WireColumn = { name: string; typeName: string; kind: CellKind; table?: string; schema?: string; sourceName?: string }
type WireTruncated = { row: number; col: number; size: number }
type WirePage = { firstRow: number; rows: unknown[][]; truncated?: WireTruncated[]; hasMore: boolean; page?: number }

const isSwatch = (v: string | undefined): v is Swatch => SWATCHES.some((s) => s === v)

function toConn(w: WireConn): ConnectionSummary {
  return {
    id: asConnectionId(w.id), name: w.name, typeId: w.typeId, host: w.host ?? '', port: w.port ?? null,
    database: w.database ?? '', user: w.user ?? '', hasSecret: Boolean(w.hasSecret),
    environment: (w.environment ?? 'dev') as Environment, mode: (w.mode ?? 'read-only') as AccessMode,
    color: isSwatch(w.color) ? w.color : 'blue', tls: (w.tls ?? 'prefer') as TlsMode, options: w.options ?? {},
    groupId: w.groupId ?? '', position: w.position ?? 0,
  }
}

function toWireConn(c: ConnectionInput): object {
  return {
    id: c.id ?? '', name: c.name, typeId: c.typeId, color: c.color, environment: c.environment, mode: c.mode,
    host: c.host || undefined, port: c.port ?? undefined, database: c.database || undefined, user: c.user || undefined, tls: c.tls,
    ...(c.options && Object.keys(c.options).length > 0 ? { options: c.options } : {}),
    ...(c.groupId ? { groupId: c.groupId } : {}),
  }
}

export function toCell(v: unknown, kind: CellKind, truncatedSize: number | undefined): Cell {
  if (v === null || v === undefined) return { kind: 'null' }
  if (typeof v === 'boolean') return { kind: 'bool', value: v }
  const s = String(v)
  switch (kind) {
    case 'int': case 'float': case 'decimal': case 'time': case 'json': return { kind, text: s }
    case 'bool': return { kind: 'bool', value: s === 'true' }
    case 'bytes': return { kind: 'bytes', previewHex: s.replace(/^\\x/, ''), size: truncatedSize ?? s.length / 2 }
    case 'text': return { kind: 'text', text: s, truncated: truncatedSize !== undefined, size: truncatedSize ?? s.length }
    case 'null': case 'other': return { kind: 'other', text: s, typeName: kind }
  }
}

const toProvider = (w: WireProvider): Provider => ({ id: w.id, kind: w.kind, name: w.name, baseUrl: w.baseUrl ?? '', defaultModel: w.defaultModel ?? '', hasKey: w.hasKey, isLocal: w.isLocal, options: w.options ?? {} })

export const EVENT_NAMES = [
  'query.started', 'query.columns', 'query.rows', 'query.progress', 'query.done', 'query.failed', 'connection.state', 'tunnel.state',
  'approval.waiting', 'approval.resolved', 'ai.token', 'ai.toolcall', 'ai.pending', 'ai.done', 'ai.failed',
  'task.state', 'task.progress', 'task.log', 'txn.state', 'txn.rolledback',
] as const

export function createCoreApi(t: Transport): Api {
  const columns = new Map<ExecutionId, readonly ColumnInfo[]>()

  const toRows = (e: ExecutionId, rows: unknown[][], truncated: readonly WireTruncated[] = []): readonly Row[] => {
    const cols = columns.get(e) ?? []
    return rows.map((r, ri) => r.map((v, ci) => toCell(v, cols[ci]?.kind ?? 'text', truncated.find((x) => x.row === ri && x.col === ci)?.size)))
  }
  const toPage = (e: ExecutionId, p: WirePage): Page => ({ firstRow: p.firstRow, rows: toRows(e, p.rows, p.truncated), hasMore: p.hasMore, page: p.page })
  const call = <T>(method: string, req: object): Promise<T> => t.call(method, req) as Promise<T>

  async function session(method: string, req: object): Promise<SessionInfo> {
    const r = await call<{ sessionId: string; connectionId: string; product?: string; serverVersion?: string; schema?: string; catalog?: string }>(method, req)
    return { sessionId: asSessionId(r.sessionId), connectionId: asConnectionId(r.connectionId), serverVersion: `${r.product ?? ''} ${r.serverVersion ?? ''}`.trim(), schema: r.schema ?? '', catalog: r.catalog ?? '' }
  }
  const execInfo = (w: { executionId: string; sessionId: string; statementIndex: number; statementCount: number; sql: string; mode: 'streamed' | 'paged'; pageSize: number }): ExecutionInfo => ({
    executionId: asExecutionId(w.executionId), sessionId: asSessionId(w.sessionId), statementIndex: w.statementIndex,
    statementCount: w.statementCount, sql: w.sql, mode: w.mode, pageSize: w.pageSize,
  })

  const api: Api = {
    name: t.name,
    data: createDataApi(t),
    work: createWorkApi(call, toCoreError),
    nav: createNavApi(call),
    ext: createExtApi(call),
    listDatabaseTypes: async () => (await call<{ items: (Omit<DatabaseType, 'defaultPort'> & { defaultPort?: number })[] }>('ConnectionService.ListDatabaseTypes', {})).items.map((x) => ({ ...x, defaultPort: x.defaultPort || null })),
    listConnections: async () => (await call<{ items: WireConn[] }>('ConnectionService.ListConnections', {})).items.map(toConn),
    saveConnection: async (c) => toConn(await call<WireConn>('ConnectionService.SaveConnection', { connection: toWireConn(c), ...(c.secret ? { secret: c.secret } : {}) })),
    deleteConnection: async (id) => { await call('ConnectionService.DeleteConnection', { id }) },
    testConnection: async (c): Promise<TestReport> => {
      const r = await call<{ ok: boolean; steps: { name: string; ok: boolean; durationMs: number; message?: string }[]; server?: { product: string; version: string }; error?: ErrorBody }>(
        'ConnectionService.TestConnection', { connection: toWireConn(c), ...(c.secret ? { secret: c.secret } : {}), ...(c.tunnelSecret ? { tunnelSecret: c.tunnelSecret } : {}) })
      return { ok: r.ok, steps: r.steps, server: r.server ? `${r.server.product} ${r.server.version}` : undefined, error: r.error ? toCoreError(r.error) : undefined }
    },
    openConnection: (id) => session('ConnectionService.OpenConnection', { id }),
    closeConnection: async (id) => { await call('ConnectionService.CloseConnection', { id }) },
    openSession: (id) => session('ConnectionService.OpenSession', { connectionId: id }),
    closeSession: async (id) => { await call('ConnectionService.CloseSession', { sessionId: id }) },
    listSchemas: async (s) => (await call<{ items: { name: string; system?: boolean }[] }>('SchemaService.ListSchemas', { sessionId: s })).items.filter((x) => !x.system).map((x) => x.name),
    listObjects: async (s, schema, kind: ObjectKind) =>
      (await call<{ items: { schema?: string; name: string; kind: ObjectKind; table?: string; args?: string }[] }>('SchemaService.ListObjects', { sessionId: s, schema, kind })).items.map((x): ObjectRef => ({ schema: x.schema ?? schema, name: x.name, kind: x.kind, ...(x.table ? { table: x.table } : {}), ...(x.args ? { args: x.args } : {}) })),
    getTable: async (s, ref): Promise<TableDetail> => {
      const r = await call<{ columns: { name: string; typeName: string; nullable: boolean }[]; primaryKey: string[] }>('SchemaService.GetTable', { sessionId: s, ref })
      return { ref, columns: r.columns.map((c) => ({ name: c.name, typeName: c.typeName, nullable: c.nullable, primaryKey: r.primaryKey.includes(c.name) })) }
    },
    execute: async (req) => (await call<{ executions: Parameters<typeof execInfo>[0][] }>('QueryService.Execute', req)).executions.map(execInfo),
    fetchPage: async (e, from, count) => toPage(e, await call<WirePage>('QueryService.FetchPage', { executionId: e, from, count })),
    getPage: async (e, page) => toPage(e, await call<WirePage>('QueryService.GetPage', { executionId: e, page })),
    cancel: async (e) => { await call('QueryService.Cancel', { executionId: e }) },
    closeExecution: async (e) => { columns.delete(e); await call('QueryService.CloseExecution', { executionId: e }) },
    listHistory: async () =>
      (await call<{ items: { id: string; at: string; connectionName: string; sql: string; status: string; durationMs: number; rows?: number; errorMessage?: string }[] }>('QueryService.ListHistory', { limit: 200 }))
        .items.map((h): HistoryItem => ({ ...h, rows: h.rows ?? null })),
    listProviders: async () => (await call<{ items: WireProvider[] }>('AIService.ListProviders', {})).items.map(toProvider),
    saveProvider: async (p) => toProvider(await call<WireProvider>('AIService.SaveProvider', {
      provider: { id: p.id ?? '', kind: p.kind, name: p.name, baseUrl: p.baseUrl || undefined, defaultModel: p.defaultModel || undefined, options: p.options ?? {} },
      ...(p.apiKey ? { apiKey: p.apiKey } : {}), ...(p.clearKey ? { clearKey: true } : {}),
    })),
    testProvider: async (id) => {
      const r = await call<{ ok: boolean; message: string }>('AIService.TestProvider', { providerId: id })
      // The test only counts the models; a passing test also lists them so the form can offer them.
      const models = r.ok ? await call<{ items: { id: string }[] }>('AIService.ListModels', { providerId: id }).then((m) => m.items.map((x) => x.id), () => []) : []
      return { ok: r.ok, message: r.message, models }
    },
    deleteProvider: async (id) => { await call('AIService.DeleteProvider', { providerId: id }) },
    listModels: async (id) => (await call<{ items: { id: string }[] }>('AIService.ListModels', { providerId: id })).items.map((m) => m.id),
    sendMessage: (i) => call('AIService.SendMessage', {
      providerId: i.providerId, intent: i.intent, text: i.text, mode: i.mode,
      ...(i.chatId ? { chatId: i.chatId } : {}), ...(i.model ? { model: i.model } : {}), ...(i.connection ? { connection: i.connection } : {}),
      ...(i.editorSql ? { editorSql: i.editorSql } : {}), ...(i.lastError ? { lastError: i.lastError } : {}), ...(i.tables?.length ? { tables: i.tables } : {}),
    }),
    cancelGeneration: async (messageId) => { await call('AIService.CancelGeneration', { messageId }) },
    listChats: async () => (await call<{ items: (Omit<Chat, 'connectionId'> & { connectionId?: string })[] }>('AIService.ListChats', { limit: 100 })).items.map((c): Chat => ({ id: c.id, title: c.title, connectionId: c.connectionId ?? null, updatedAt: c.updatedAt })),
    getMessages: async (chatId) => (await call<{ items: StoredMessage[] }>('AIService.GetMessages', { chatId })).items.map((m): StoredMessage => ({ id: m.id, role: m.role, text: m.text })),
    deleteChat: async (chatId) => { await call('AIService.DeleteChat', { chatId }) },
    searchChats: async (query) => (await call<{ items: ChatHit[] }>('AIService.SearchChats', { query, limit: 30 })).items,
    getSentContext: async (messageId) => (await call<{ text: string }>('AIService.GetSentContext', { messageId })).text,
    listApprovals: async (status) => (await call<{ items: Approval[] }>('ApprovalService.List', { ...(status ? { status } : {}), limit: 50 })).items,
    decideApproval: async (id, decision) => call<Approval>(decision === 'approve' ? 'ApprovalService.Approve' : 'ApprovalService.Reject', { id }),
    setTunnelSecret: async (id, secret) => { await call('ConnectionService.SetTunnelSecret', { connectionId: id, secret }) },
    trustHostKey: async (r) => { await call('ConnectionService.TrustHostKey', { host: r.host, fingerprint: r.fingerprint, ...(r.connectionId ? { connectionId: r.connectionId } : {}) }) },
    getSettings: async () => ({ ...DEFAULT_SETTINGS, ...(await call<Settings>('SettingsService.Get', {})) }),
    // defaultRowLimit is a UI preference (the core has no such setting and refuses unknown fields), so it is not sent.
    updateSettings: async (patch) => { const { defaultRowLimit, ...core } = patch; return { ...(await call<Settings>('SettingsService.Update', { patch: core })), defaultRowLimit: defaultRowLimit ?? DEFAULT_SETTINGS.defaultRowLimit } },
    getWorkspaceState: async () => {
      return (await call<{ state: unknown }>('WorkspaceService.GetWorkspaceState', {})).state
    },
    saveWorkspaceState: async (state) => { await call('WorkspaceService.SaveWorkspaceState', { state }) },
    uiReady: async (label, text) => { await call('SystemService.UIReady', { ui: label, text }) },
    onEvent: (handler) => t.subscribe(
      EVENT_NAMES,
      (name, p) => {
        const ev = mapEvent(name, p as Record<string, unknown>)
        if (ev) handler(ev)
      }),
  }

  function mapEvent(name: string, p: Record<string, unknown>): CoreEvent | null {
    const executionId = asExecutionId(String(p['executionId'] ?? ''))
    switch (name) {
      case 'query.started': return { type: name, executionId }
      case 'query.columns': {
        const cols = (p['columns'] as WireColumn[]).map((c): ColumnInfo => ({ name: c.name, typeName: c.typeName, kind: c.kind, table: c.table, schema: c.schema, sourceName: c.sourceName }))
        columns.set(executionId, cols)
        return { type: name, executionId, columns: cols }
      }
      case 'query.rows': return { type: name, executionId, firstRow: Number(p['firstRow'] ?? 0), rows: toRows(executionId, p['rows'] as unknown[][], p['truncated'] as WireTruncated[] | undefined), hasMore: Boolean(p['hasMore']) }
      case 'query.progress': return { type: name, executionId, rowsBuffered: Number(p['rowsBuffered']), hasMore: Boolean(p['hasMore']) }
      case 'query.done': return { type: name, executionId, rowCount: typeof p['rowCount'] === 'number' ? p['rowCount'] : null, rowsAffected: typeof p['rowsAffected'] === 'number' ? p['rowsAffected'] : null, durationMs: Number(p['durationMs'] ?? 0), hasMore: Boolean(p['hasMore']) }
      case 'query.failed': return { type: name, executionId, error: toCoreError(p['error'] as ErrorBody) }
      case 'connection.state': return { type: name, connectionId: asConnectionId(String(p['connectionId'])), state: p['state'] as 'closed' | 'opening' | 'open' | 'failed', message: p['message'] as string | undefined }
      case 'tunnel.state': return { type: name, connectionId: asConnectionId(String(p['connectionId'])), kind: String(p['kind'] ?? ''), state: p['state'] as TunnelState, message: p['message'] as string | undefined }
      case 'approval.waiting': return { type: name, approval: p['approval'] as Approval, pending: Number(p['pending'] ?? 0) }
      case 'approval.resolved': return { type: name, id: String(p['id']), status: p['status'] as Approval['status'], pending: Number(p['pending'] ?? 0) }
      case 'ai.token': return { type: name, chatId: String(p['chatId']), messageId: String(p['messageId']), kind: p['kind'] === 'thinking' ? 'thinking' : 'text', text: String(p['text'] ?? '') }
      case 'ai.toolcall': return {
        type: name, chatId: String(p['chatId']), messageId: String(p['messageId']), callId: String(p['callId']), tool: String(p['tool']),
        input: typeof p['input'] === 'string' ? p['input'] : JSON.stringify(p['input'] ?? {}), state: p['state'] as 'running' | 'done' | 'failed', resultPreview: p['resultPreview'] as string | undefined,
      }
      case 'ai.pending': return { type: name, chatId: String(p['chatId']), messageId: String(p['messageId']), actionId: String(p['actionId']), connectionId: String(p['connectionId']), sql: String(p['sql']) }
      case 'ai.done': return { type: name, chatId: String(p['chatId']), messageId: String(p['messageId']), stopReason: String(p['stopReason'] ?? ''), text: String(p['text'] ?? ''), sql: (p['sql'] as string[] | undefined) ?? [] }
      case 'txn.state': return { type: name, sessionId: asSessionId(String(p['sessionId'])), status: toTxnStatus(p['status'] as Parameters<typeof toTxnStatus>[0]) }
      case 'txn.rolledback': return { type: name, sessionId: String(p['sessionId']), reason: p['reason'] === 'idle' ? 'idle' : 'closed', statements: Number(p['statements'] ?? 0), message: String(p['message'] ?? '') }
      case 'ai.failed': return { type: name, chatId: String(p['chatId']), messageId: String(p['messageId']), error: toCoreError(p['error'] as ErrorBody) }
      case 'task.state': return { type: name, task: toTask(p['task'] as Parameters<typeof toTask>[0]) }
      case 'task.progress': return { type: name, taskId: String(p['taskId']), progress: toProgress(p['progress'] as Parameters<typeof toProgress>[0]) }
      case 'task.log': return { type: name, taskId: String(p['taskId']), line: { seq: Number(p['seq'] ?? 0), at: String(p['at'] ?? ''), level: p['level'] as 'info' | 'warn' | 'error', line: String(p['line'] ?? '') } }
      default: return null
    }
  }
  return api
}
