// TEMPORARY typed client for ERService and DiffService (contract 3.15 and 3.16, _design_docs/09-e2e-adapter-contract.md).
// `make bindings` has not run for these two services yet. The orchestrator regenerates the bindings, then swaps the
// hand-written types below for bindings/github.com/codecollab-co/dbview/core/{er,diff,ddl}/models and deletes this file's copies; the calls
// stay as they are, because the Wails transport finds `ERService.*` and `DiffService.*` in the generated modules by name.
import { toCoreError, type Transport } from './core'
import { CoreError, ErrorCode } from './types'

// ---- ER ----

export type ErColumn = {
  readonly name: string
  readonly type: string
  readonly nullable: boolean
  readonly primaryKey?: boolean
  readonly foreignKey?: boolean
  readonly unique?: boolean
  readonly comment?: string
}
export type ErTable = {
  readonly name: string
  readonly kind: 'table' | 'view'
  readonly comment?: string
  readonly columns: readonly ErColumn[]
  readonly rowEstimate?: number
}
export type ErRelation = {
  readonly name?: string
  readonly child: string
  readonly childColumns: readonly string[]
  readonly parent: string
  readonly parentSchema?: string
  readonly parentColumns: readonly string[]
  readonly onDelete?: string
  readonly onUpdate?: string
  /** A child row may have no parent: zero or one parent, otherwise exactly one. */
  readonly parentOptional: boolean
  /** A parent can have many children; false for a one-to-one link. */
  readonly childMany: boolean
}
export type ErOutside = { readonly child: string; readonly childColumns: readonly string[]; readonly parent: string; readonly parentSchema?: string }
export type ErModel = {
  readonly connection: string
  readonly dialect: string
  readonly database?: string
  readonly schema: string
  readonly tables: readonly ErTable[]
  readonly relations: readonly ErRelation[]
  readonly outside: readonly ErOutside[]
  readonly missing: readonly string[]
}
export type ModelRequest = { readonly connectionId: string; readonly database?: string; readonly schema?: string; readonly tables?: readonly string[]; readonly views?: boolean }

export type SavedDiagram = {
  readonly id: string
  readonly connectionId: string
  readonly name: string
  readonly database?: string
  readonly schema?: string
  /** The UI's own document (see features/er/diagramState.ts). */
  readonly state: unknown
  readonly createdAt: string
  readonly updatedAt: string
}
export type DiagramInput = { readonly id?: string; readonly connectionId: string; readonly name: string; readonly database?: string; readonly schema?: string; readonly state: unknown }

// ---- Diff ----

export type DiffSide = { readonly connectionId: string; readonly database?: string; readonly schema?: string }
export type DiffStatus = 'added' | 'removed' | 'changed'
export type DiffKind = 'table' | 'view' | 'function' | 'procedure' | 'trigger' | 'sequence'
export type TableChange = {
  readonly part: 'column' | 'primary_key' | 'unique' | 'check' | 'foreign_key' | 'index' | 'comment' | 'engine' | 'charset'
  readonly name?: string
  readonly op: DiffStatus
  /** The part on the target side, and on the source side ("" when that side has none). */
  readonly cur?: string
  readonly want?: string
  readonly detail?: string
}
export type DdlColumn = {
  readonly name: string
  readonly native?: string
  readonly notNull?: boolean
  readonly default?: string
  readonly identity?: boolean
  readonly comment?: string
}
export type DdlTable = {
  readonly name: string
  readonly comment?: string
  readonly columns: readonly DdlColumn[]
  readonly primaryKey?: { readonly name?: string; readonly columns: readonly string[] }
  readonly uniques?: readonly { readonly name?: string; readonly columns: readonly string[] }[]
  readonly checks?: readonly { readonly name?: string; readonly expr: string }[]
  readonly foreignKeys?: readonly { readonly name?: string; readonly columns: readonly string[]; readonly refTable: string; readonly refColumns: readonly string[] }[]
  readonly indexes?: readonly { readonly name?: string; readonly columns: readonly string[]; readonly unique?: boolean; readonly method?: string }[]
}
export type DiffItem = {
  readonly key: string
  readonly kind: DiffKind
  readonly name: string
  readonly table?: string
  readonly arguments?: string
  readonly status: DiffStatus
  readonly changes: readonly TableChange[]
  readonly source?: string
  readonly target?: string
  readonly sourceTable?: DdlTable
  readonly targetTable?: DdlTable
  readonly plannable: boolean
  readonly note?: string
}
export type DiffSideInfo = { readonly connection: string; readonly dialect: string; readonly server: string; readonly database?: string; readonly schema: string; readonly tables: number }
export type DiffResult = {
  readonly source: DiffSideInfo
  readonly target: DiffSideInfo
  readonly items: readonly DiffItem[]
  readonly counts: { readonly added: number; readonly removed: number; readonly changed: number; readonly same: number }
  readonly identical: boolean
  readonly notes: readonly string[]
}
export type Direction = 'to_target' | 'to_source'
export type DiffPlanRequest = { readonly source: DiffSide; readonly target: DiffSide; readonly direction?: Direction; readonly keys?: readonly string[] }
export type Risk = { readonly level: 'info' | 'warning' | 'destructive'; readonly code: string; readonly text: string }
export type PlanStep = { readonly sql: string; readonly purpose: string; readonly kind: string; readonly risks?: readonly Risk[]; readonly check?: boolean; readonly passthrough?: boolean }
export type MigrationPlan = {
  readonly plan: {
    readonly connection: string
    readonly database?: string
    readonly schema?: string
    readonly dialect: string
    readonly steps: readonly PlanStep[]
    readonly transactional: boolean
    readonly empty: boolean
    readonly destructive: boolean
    readonly warnings?: readonly string[]
    readonly approval: { readonly verdict: 'allow' | 'needs-approval' | 'block'; readonly reason?: string; readonly code?: string }
    readonly fingerprint: string
  }
  readonly direction: Direction
  readonly applies: DiffSideInfo
  readonly items: readonly string[]
  readonly skipped: readonly { readonly key: string; readonly reason: string }[]
}
export type StepResult = { readonly index: number; readonly sql: string; readonly status: 'ok' | 'failed' | 'rolled_back' | 'skipped'; readonly durationMs: number; readonly errorCode?: string; readonly errorMessage?: string }
export type Applied = { readonly steps: readonly StepResult[]; readonly completed: number; readonly failed: number; readonly rolledBack: boolean }
export type ApplyResponse = { readonly result: Applied; readonly error?: { readonly code: string; readonly message: string; readonly hint?: string } }

export type ErDiffApi = {
  readonly getModel: (req: ModelRequest, signal?: AbortSignal) => Promise<ErModel>
  readonly listDiagrams: (connectionId?: string) => Promise<readonly SavedDiagram[]>
  readonly getDiagram: (id: string) => Promise<SavedDiagram>
  /** `updatedAt` set: the save is refused with CONFLICT when the stored diagram changed since. */
  readonly saveDiagram: (d: DiagramInput, updatedAt?: string) => Promise<SavedDiagram>
  readonly deleteDiagram: (id: string) => Promise<void>
  readonly compare: (source: DiffSide, target: DiffSide, signal?: AbortSignal) => Promise<DiffResult>
  readonly planMigration: (req: DiffPlanRequest) => Promise<MigrationPlan>
  readonly applyMigration: (req: DiffPlanRequest & { readonly fingerprint: string; readonly approved?: boolean }) => Promise<ApplyResponse>
}

export function createErDiffApi(t: Transport): ErDiffApi {
  const call = <T>(service: 'ERService' | 'DiffService', method: string, req: object, signal?: AbortSignal): Promise<T> => t.call(`${service}.${method}`, req, signal) as Promise<T>
  return {
    getModel: (req, signal) => call('ERService', 'GetModel', { ...req, tables: req.tables ? [...req.tables] : undefined }, signal),
    listDiagrams: async (connectionId) => (await call<{ items: SavedDiagram[] }>('ERService', 'ListDiagrams', connectionId ? { connectionId } : {})).items,
    getDiagram: (id) => call('ERService', 'GetDiagram', { id }),
    saveDiagram: (diagram, updatedAt) => call('ERService', 'SaveDiagram', { diagram, ...(updatedAt ? { updatedAt } : {}) }),
    deleteDiagram: async (id) => { await call('ERService', 'DeleteDiagram', { id }) },
    compare: (source, target, signal) => call('DiffService', 'Compare', { source, target }, signal),
    planMigration: (req) => call('DiffService', 'Plan', req),
    applyMigration: (req) => call('DiffService', 'Apply', req),
  }
}

let shared: Promise<ErDiffApi> | null = null
/** The one client of this window. It picks the transport like `selectApi` does (the e2e build: HTTP; the desktop window: Wails). */
export function erDiffApi(): Promise<ErDiffApi> {
  shared ??= (async () => {
    if (import.meta.env.MODE === 'e2e' || import.meta.env.DEV) {
      if (new URLSearchParams(window.location.search).get('api') === 'fake') return unavailable()
      const { httpTransport } = await import('./http')
      return createErDiffApi(httpTransport(import.meta.env.VITE_DBVIEW_E2E_URL ?? window.location.origin))
    }
    const { createWailsTransport } = await import('./wails')
    return createErDiffApi(createWailsTransport(toCoreError))
  })()
  return shared
}

/** The in-memory fake core has no schemas to draw or compare: say so with the contract's own code. */
function unavailable(): ErDiffApi {
  const no = (): Promise<never> => Promise.reject(new CoreError({ code: ErrorCode.NotSupported, message: 'ER diagrams and schema compare need the real core.', hint: 'Start the app or the e2e adapter instead of the in-memory fake.' }))
  return { getModel: no, listDiagrams: no, getDiagram: no, saveDiagram: no, deleteDiagram: no, compare: no, planMigration: no, applyMigration: no }
}
