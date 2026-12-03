// Calls of the working side (results, data editing, transactions, editor tools). Owned by `ui-work`;
// `core.ts` only plugs `createWorkApi` into the Api so this file can grow without touching the shared mapper.
import type { CoreError, ExecutionId, SessionId } from './types'

export type JsonValue = null | boolean | number | string | readonly JsonValue[] | { readonly [k: string]: JsonValue }
type ErrorBody = { code: string; message: string; detail?: string; hint?: string; nextAction?: string; retryable?: boolean }
export type Call = <T>(method: string, request: object) => Promise<T>
type ToError = (b: ErrorBody) => CoreError

// ---- counting and cells ----
export type CountPrecision = 'exact' | 'estimate' | 'atLeast'
export type CountMode = 'auto' | 'exact' | 'estimate'
export type CountResult = { readonly count: number; readonly precision: CountPrecision; readonly durationMs: number; readonly pageSize: number; readonly lastPage: number }
export type CellValue = { readonly kind: string; readonly text: string | null; readonly size: number; readonly path: string | null; readonly source: string; readonly stale: boolean }

// ---- values of a column, filters built by the core ----
export type Scalar = string | number | boolean
export type ValueCount = { readonly value: Scalar; readonly count: number }
export type ColumnValues = { readonly values: readonly ValueCount[]; readonly nullCount: number; readonly hasMore: boolean; readonly limit: number; readonly durationMs: number }
export type ColumnValuesRequest = { readonly connectionId: string; readonly database?: string; readonly schema?: string; readonly sql: string; readonly column: string; readonly search?: string; readonly limit?: number; readonly valuesId: string }
export type TableFilterRequest = { readonly column: string; readonly values: readonly Scalar[]; readonly includeNull: boolean }
export type BuildTableQueryRequest = { readonly connectionId: string; readonly database?: string; readonly schema?: string; readonly table: string; readonly filters: readonly TableFilterRequest[] }

// ---- plans, saved queries ----
export type PlanNode = {
  readonly name: string; readonly detail: string; readonly rows: number | null; readonly cost: number | null
  readonly actualRows: number | null; readonly actualMs: number | null; readonly props: Readonly<Record<string, string>>; readonly children: readonly PlanNode[]
}
export type PlanResult = { readonly analyze: boolean; readonly text: string; readonly tree: PlanNode | null; readonly treeNote: string }

// ---- data editing ----
export type ChangeOp = 'update' | 'insert' | 'delete'
export type EditChange = {
  readonly op: ChangeOp
  readonly key?: Readonly<Record<string, JsonValue>>
  readonly old?: Readonly<Record<string, JsonValue>>
  readonly set?: Readonly<Record<string, JsonValue>>
}
export type EditColumn = { readonly name: string; readonly type: string; readonly nullable: boolean; readonly default: string; readonly identity: boolean; readonly generated: boolean; readonly always: boolean }
export type EditInfo = {
  readonly id: string
  readonly table: { readonly schema: string; readonly name: string; readonly columns: readonly EditColumn[]; readonly primaryKey: readonly string[] }
  readonly keyColumns: readonly string[]
  readonly keySource: string
  readonly risk: string
  /** Why update and delete are unavailable (no key); empty when they work. */
  readonly readOnlyReason: string
  readonly mode: 'read-only' | 'ask' | 'full'
  readonly changes: readonly EditChange[]
  readonly warnings: readonly string[]
}
export type PreviewRow = {
  readonly change: number; readonly op: ChangeOp; readonly sql: string; readonly display: string; readonly expect: number
  readonly matches: number | null; readonly status: 'ok' | 'missing' | 'ambiguous'; readonly message: string
}
export type EditPreview = { readonly rows: readonly PreviewRow[]; readonly verdict: 'allow' | 'needs-approval' | 'block'; readonly reason: string; readonly ready: boolean; readonly warnings: readonly string[] }
export type RowStatus = 'ok' | 'missing' | 'ambiguous' | 'failed' | 'rolled-back' | 'skipped'
export type RowResult = { readonly change: number; readonly op: ChangeOp; readonly status: RowStatus; readonly rowsAffected: number; readonly error: { readonly code: string; readonly message: string } | null }
export type CommitOutcome = { readonly committed: boolean; readonly rows: readonly RowResult[]; readonly durationMs: number; readonly error: CoreError | null }
export type OpenEditRequest = { readonly executionId?: string; readonly sessionId?: SessionId; readonly connectionId?: string; readonly catalog?: string; readonly schema?: string; readonly table?: string }
export const COPY_AS_FORMATS = ['insert', 'update', 'delete', 'in', 'csv', 'tsv', 'json', 'markdown', 'values'] as const
export type CopyAsFormat = (typeof COPY_AS_FORMATS)[number]
export type CopyAsRequest = { readonly executionId: ExecutionId; readonly format: CopyAsFormat; readonly rows: readonly number[]; readonly columns?: readonly string[]; readonly noHeader?: boolean }

// ---- transactions ----
export type TxnStatus = {
  readonly manual: boolean; readonly open: boolean; readonly aborted: boolean; readonly since: string | null
  readonly statements: number; readonly savepoints: readonly string[]; readonly idleMs: number; readonly idleTimeoutMs: number
}
export type TxnRolledBack = { readonly sessionId: string; readonly reason: 'idle' | 'closed'; readonly statements: number; readonly message: string }

// ---- settings of the editor, completion metadata, AI ----
export type ForeignKey = { readonly columns: readonly string[]; readonly refSchema: string; readonly refTable: string; readonly refColumns: readonly string[] }
export type TableMeta = { readonly columns: readonly { readonly name: string; readonly typeName: string }[]; readonly foreignKeys: readonly ForeignKey[] }
export type Usage = { readonly inputTokens: number; readonly outputTokens: number }

export type WorkApi = {
  readonly countRows: (e: ExecutionId, o: { mode?: CountMode; countId: string; capRows?: number }) => Promise<CountResult>
  readonly cancelCount: (countId: string) => Promise<void>
  /** The distinct values of a column of a statement's result, with counts (QueryService.ColumnValues). `cancelCount(valuesId)` stops it. */
  readonly columnValues: (r: ColumnValuesRequest) => Promise<ColumnValues>
  /** The WHERE text of a table filter, quoted and escaped by the core (QueryService.BuildTableQuery). */
  readonly buildTableWhere: (r: BuildTableQueryRequest) => Promise<string>
  /** Moves a console's session to another database or schema (ConnectionService.SetSessionScope). */
  readonly setScope: (sessionId: SessionId, scope: { readonly catalog?: string; readonly schema?: string }) => Promise<{ readonly catalog: string; readonly schema: string }>
  readonly getCellValue: (e: ExecutionId, row: number, col: number, sink?: { readonly path: string }) => Promise<CellValue>
  readonly formatSql: (sessionId: SessionId, sql: string) => Promise<string>
  readonly explain: (sessionId: SessionId, sql: string, o?: { analyze?: boolean; approved?: boolean }) => Promise<PlanResult>
  readonly openEdit: (r: OpenEditRequest) => Promise<EditInfo>
  readonly setEditKey: (id: string, columns: readonly string[], acceptRisk: boolean) => Promise<EditInfo>
  readonly stage: (id: string, changes: readonly EditChange[]) => Promise<EditInfo>
  readonly unstage: (id: string, index: number) => Promise<EditInfo>
  readonly previewEdit: (id: string) => Promise<EditPreview>
  readonly commitEdit: (id: string, confirm: boolean) => Promise<CommitOutcome>
  readonly discardEdit: (id: string) => Promise<void>
  readonly copyAs: (r: CopyAsRequest) => Promise<string>
  readonly txnStatus: (s: SessionId) => Promise<TxnStatus>
  readonly txnSetManual: (s: SessionId, manual: boolean) => Promise<TxnStatus>
  readonly txnBegin: (s: SessionId) => Promise<TxnStatus>
  readonly txnCommit: (s: SessionId) => Promise<TxnStatus>
  readonly txnRollback: (s: SessionId) => Promise<TxnStatus>
  readonly tableMeta: (s: SessionId, ref: { readonly schema: string; readonly name: string }) => Promise<TableMeta>
  readonly renameChat: (chatId: string, title: string) => Promise<void>
  readonly getUsage: (chatId: string) => Promise<Usage>
}

const num = (v: number | undefined): number | null => (typeof v === 'number' ? v : null)
type WireNode = { name: string; detail?: string; rows?: number; cost?: number; actualRows?: number; actualMs?: number; props?: Record<string, string>; children?: WireNode[] }
const toNode = (n: WireNode): PlanNode => ({ name: n.name, detail: n.detail ?? '', rows: num(n.rows), cost: num(n.cost), actualRows: num(n.actualRows), actualMs: num(n.actualMs), props: n.props ?? {}, children: (n.children ?? []).map(toNode) })
type WireInfo = {
  id: string; table: { ref: { schema?: string; name: string }; columns: Partial<EditColumn>[] & { name: string; type: string; nullable: boolean }[]; primaryKey?: string[] }
  keyColumns?: string[]; keySource?: string; risk?: string; readOnlyReason?: string; mode: EditInfo['mode']; changes?: EditChange[]; warnings?: string[]
}
const toInfo = (w: WireInfo): EditInfo => ({
  id: w.id,
  table: {
    schema: w.table.ref.schema ?? '', name: w.table.ref.name, primaryKey: w.table.primaryKey ?? [],
    columns: w.table.columns.map((c) => ({ name: c.name ?? '', type: c.type ?? '', nullable: Boolean(c.nullable), default: c.default ?? '', identity: Boolean(c.identity), generated: Boolean(c.generated), always: Boolean(c.always) })),
  },
  keyColumns: w.keyColumns ?? [], keySource: w.keySource ?? '', risk: w.risk ?? '', readOnlyReason: w.readOnlyReason ?? '', mode: w.mode, changes: w.changes ?? [], warnings: w.warnings ?? [],
})
type WireTxn = { manual: boolean; open: boolean; aborted: boolean; since?: string; statements: number; savepoints?: string[]; idleMs: number; idleTimeoutMs: number }
export const toTxnStatus = (w: WireTxn): TxnStatus => ({ manual: w.manual, open: w.open, aborted: w.aborted, since: w.since ?? null, statements: w.statements, savepoints: w.savepoints ?? [], idleMs: w.idleMs, idleTimeoutMs: w.idleTimeoutMs })

export function createWorkApi(call: Call, toError: ToError): WorkApi {
  const txn = (m: string, s: SessionId, extra: object = {}) => call<WireTxn>(`TxnService.${m}`, { sessionId: s, ...extra }).then(toTxnStatus)
  return {
    countRows: (e, o) => call('QueryService.CountRows', { executionId: e, countId: o.countId, ...(o.mode ? { mode: o.mode } : {}), ...(o.capRows ? { capRows: o.capRows } : {}) }),
    cancelCount: async (countId) => { await call('QueryService.CancelCount', { countId }) },
    columnValues: (r) => call('QueryService.ColumnValues', r),
    buildTableWhere: async (r) => (await call<{ where: string }>('QueryService.BuildTableQuery', r)).where,
    setScope: async (sessionId, scope) => { const r = await call<{ catalog?: string; schema?: string }>('ConnectionService.SetSessionScope', { sessionId, ...scope }); return { catalog: r.catalog ?? '', schema: r.schema ?? '' } },
    getCellValue: async (e, row, col, sink) => {
      const r = await call<{ kind: string; text?: string; size: number; path?: string; source: string; stale?: boolean }>('QueryService.GetCellValue', { executionId: e, row, col, ...(sink ? { sink: 'file', path: sink.path } : {}) })
      return { kind: r.kind, text: r.text ?? null, size: r.size, path: r.path ?? null, source: r.source, stale: Boolean(r.stale) }
    },
    formatSql: async (sessionId, sql) => (await call<{ sql: string }>('QueryService.FormatSQL', { sessionId, sql })).sql,
    explain: async (sessionId, sql, o = {}) => {
      const r = await call<{ analyze: boolean; text: string; tree?: WireNode; treeNote?: string }>('QueryService.Explain', { sessionId, sql, ...(o.analyze ? { analyze: true } : {}), ...(o.approved ? { approved: true } : {}) })
      return { analyze: r.analyze, text: r.text, tree: r.tree ? toNode(r.tree) : null, treeNote: r.treeNote ?? '' }
    },
    openEdit: async (r) => toInfo(await call<WireInfo>('DataEditService.Open', r)),
    setEditKey: async (editId, columns, acceptRisk) => toInfo(await call<WireInfo>('DataEditService.SetKey', { editId, columns, ...(acceptRisk ? { acceptRisk: true } : {}) })),
    stage: async (editId, changes) => toInfo(await call<WireInfo>('DataEditService.Stage', { editId, changes })),
    unstage: async (editId, index) => toInfo(await call<WireInfo>('DataEditService.Unstage', { editId, index })),
    previewEdit: async (editId) => {
      const r = await call<{ rows: (Omit<PreviewRow, 'matches' | 'message'> & { matches?: number; message?: string })[]; verdict: EditPreview['verdict']; reason?: string; ready: boolean; warnings?: string[] }>('DataEditService.Preview', { editId })
      return { rows: r.rows.map((x) => ({ change: x.change, op: x.op, sql: x.sql, display: x.display, expect: x.expect, matches: x.matches ?? null, status: x.status, message: x.message ?? '' })), verdict: r.verdict, reason: r.reason ?? '', ready: r.ready, warnings: r.warnings ?? [] }
    },
    commitEdit: async (editId, confirm) => {
      const r = await call<{ result: { committed: boolean; rows: (Omit<RowResult, 'error'> & { error?: { code: string; message: string } })[]; durationMs: number }; error?: ErrorBody }>('DataEditService.Commit', { editId, ...(confirm ? { confirm: true } : {}) })
      return { committed: r.result.committed, durationMs: r.result.durationMs, rows: r.result.rows.map((x) => ({ ...x, error: x.error ?? null })), error: r.error ? toError(r.error) : null }
    },
    discardEdit: async (editId) => { await call('DataEditService.Discard', { editId }) },
    copyAs: async (r) => (await call<{ text: string }>('DataEditService.CopyAs', r)).text,
    txnStatus: (s) => txn('Status', s),
    txnSetManual: (s, manual) => txn('SetManual', s, { manual }),
    txnBegin: (s) => txn('Begin', s),
    txnCommit: (s) => txn('Commit', s),
    txnRollback: (s) => txn('Rollback', s),
    tableMeta: async (sessionId, ref) => {
      const r = await call<{ columns: { name: string; typeName: string }[]; foreignKeys?: { columns: string[]; refSchema?: string; refTable: string; refColumns: string[] }[] }>('SchemaService.GetTable', { sessionId, ref: { ...ref, kind: 'table' } })
      return { columns: r.columns.map((c) => ({ name: c.name, typeName: c.typeName })), foreignKeys: (r.foreignKeys ?? []).map((f) => ({ columns: f.columns, refSchema: f.refSchema ?? '', refTable: f.refTable, refColumns: f.refColumns })) }
    },
    renameChat: async (chatId, title) => { await call('AIService.RenameChat', { chatId, title }) },
    getUsage: (chatId) => call('AIService.GetUsage', { chatId }),
  }
}
