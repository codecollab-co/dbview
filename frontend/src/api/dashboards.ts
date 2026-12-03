// Temporary typed client for DashboardService (contract 3.14, _design_docs/09-e2e-adapter-contract.md).
// The orchestrator regenerates the bindings (`make bindings`) and may then take these types from
// bindings/github.com/codecollab-co/dbview/core/dashboard/models and delete this file's hand-written copies; the calls stay as they are,
// because the Wails transport finds `DashboardService.*` in the generated modules by name.
import { toCoreError, type Transport } from './core'
import { CoreError, ErrorCode } from './types'

export type ChartType = 'bar' | 'line' | 'area' | 'pie' | 'donut' | 'scatter' | 'heatmap' | 'number' | 'table'
export const CHART_TYPES: readonly ChartType[] = ['bar', 'line', 'area', 'pie', 'donut', 'scatter', 'heatmap', 'number', 'table']
export type Mapping = { readonly x?: string; readonly y?: readonly string[]; readonly y2?: readonly string[]; readonly series?: string }
export type Legend = 'bottom' | 'right' | 'top' | 'none'
export type Aggregate = 'first' | 'last' | 'sum' | 'avg' | 'min' | 'max' | 'count'
export type PaletteName = 'default' | 'warm'
export type ChartOptions = {
  readonly stacked?: boolean
  readonly legend?: Legend
  readonly labels?: boolean
  readonly smooth?: boolean
  readonly palette?: PaletteName
  readonly aggregate?: Aggregate
  readonly prefix?: string
  readonly suffix?: string
  readonly decimals?: number
  readonly xTitle?: string
  readonly yTitle?: string
}
export type ParamType = 'text' | 'number' | 'date' | 'bool' | 'daterange'
export type ParamValue = string | number | boolean | { readonly from: string; readonly to: string }
export type ParamDef = { readonly name: string; readonly label?: string; readonly type: ParamType; readonly default?: ParamValue }
export type Chart = {
  readonly id: string
  readonly name: string
  readonly connectionId: string
  readonly connectionName?: string
  readonly database?: string
  readonly schema?: string
  readonly sql: string
  readonly type: ChartType
  readonly mapping: Mapping
  readonly options: ChartOptions
  readonly params: readonly ParamDef[]
  readonly rowLimit?: number
  readonly timeoutSec?: number
  readonly createdAt: string
  readonly updatedAt: string
}
/** What the builder edits: a chart that may not be saved yet. */
export type ChartDraft = Omit<Chart, 'id' | 'createdAt' | 'updatedAt' | 'connectionName'> & { readonly id?: string }

export type Tile =
  | { readonly id: string; readonly kind: 'chart'; readonly chartId: string; readonly x: number; readonly y: number; readonly w: number; readonly h: number }
  | { readonly id: string; readonly kind: 'text'; readonly text: string; readonly x: number; readonly y: number; readonly w: number; readonly h: number }
export type RefreshRule = 'manual' | 'on_open' | 'interval'
export type Refresh = { readonly rule: RefreshRule; readonly everySeconds?: number }
export type Dashboard = {
  readonly id: string
  readonly name: string
  readonly description?: string
  readonly tiles: readonly Tile[]
  readonly refresh: Refresh
  readonly createdAt: string
  readonly updatedAt: string
}
export type DashboardDraft = Omit<Dashboard, 'id' | 'createdAt' | 'updatedAt'> & { readonly id?: string }

export type Scalar = string | number | boolean | null
export type ResultColumn = { readonly name: string; readonly kind: string }
export type ChartResult = {
  readonly chartId?: string
  readonly columns: readonly ResultColumn[]
  readonly rows: readonly (readonly Scalar[])[]
  readonly rowCount: number
  readonly rowLimit: number
  readonly truncated: boolean
  readonly asOf: string
  readonly durationMs: number
  readonly cached: boolean
  readonly warnings: readonly string[]
}
export type Suggestion = { readonly name: string; readonly type: ChartType; readonly mapping: Mapping; readonly options: ChartOptions; readonly sql?: string; readonly notes: readonly string[] }
export type ImportResult = { readonly dashboard: Dashboard; readonly needsConnections: readonly string[]; readonly chartCount: number; readonly tileCount: number; readonly dashboardName: string }
export type ParamValues = Readonly<Record<string, ParamValue>>

export type DashboardsApi = {
  readonly listCharts: () => Promise<readonly Chart[]>
  readonly saveChart: (chart: ChartDraft) => Promise<Chart>
  readonly deleteChart: (id: string) => Promise<void>
  readonly listDashboards: () => Promise<readonly Dashboard[]>
  readonly saveDashboard: (d: DashboardDraft) => Promise<Dashboard>
  readonly deleteDashboard: (id: string) => Promise<void>
  /** Without `refresh` a kept result comes back (cached true, with its own asOf). */
  readonly runChart: (req: { chartId: string; params?: ParamValues; refresh?: boolean; runId?: string; signal?: AbortSignal }) => Promise<ChartResult>
  readonly previewChart: (req: { chart: ChartDraft; params?: ParamValues; rowLimit?: number; runId?: string; signal?: AbortSignal }) => Promise<ChartResult>
  readonly cancelRun: (runId: string) => Promise<void>
  /** The exported dashboard as JSON text. */
  readonly exportDashboard: (id: string) => Promise<string>
  readonly importDashboard: (req: { json: string; connections?: Readonly<Record<string, string>>; name?: string; dryRun?: boolean }) => Promise<ImportResult>
  readonly suggestChart: (req: { providerId: string; connection: string; sql: string; columns: readonly ResultColumn[]; rows: readonly (readonly Scalar[])[]; hint?: string }) => Promise<Suggestion>
}

const emptyDraft = <T extends { readonly id?: string }>(d: T): T => (d.id === '' ? { ...d, id: undefined } : d)

export function createDashboardsApi(t: Transport): DashboardsApi {
  const call = <T>(method: string, req: object, signal?: AbortSignal): Promise<T> => t.call(`DashboardService.${method}`, req, signal) as Promise<T>
  return {
    listCharts: async () => (await call<{ items: Chart[] }>('ListCharts', {})).items,
    saveChart: (chart) => call<Chart>('SaveChart', { chart: { ...emptyDraft(chart), id: chart.id ?? '' } }),
    deleteChart: async (id) => { await call('DeleteChart', { id }) },
    listDashboards: async () => (await call<{ items: Dashboard[] }>('ListDashboards', {})).items,
    saveDashboard: (d) => call<Dashboard>('SaveDashboard', { dashboard: { ...d, id: d.id ?? '' } }),
    deleteDashboard: async (id) => { await call('DeleteDashboard', { id }) },
    runChart: ({ chartId, params, refresh, runId, signal }) => call<ChartResult>('RunChart', { chartId, ...(params ? { params } : {}), ...(refresh ? { refresh } : {}), ...(runId ? { runId } : {}) }, signal),
    previewChart: ({ chart, params, rowLimit, runId, signal }) => call<ChartResult>('PreviewChart', { chart: { ...chart, id: chart.id ?? '' }, ...(params ? { params } : {}), ...(rowLimit ? { rowLimit } : {}), ...(runId ? { runId } : {}) }, signal),
    cancelRun: async (runId) => { await call('CancelRun', { runId }) },
    exportDashboard: async (id) => JSON.stringify(await call<object>('ExportDashboard', { id }), null, 2),
    importDashboard: (req) => call<ImportResult>('ImportDashboard', req),
    suggestChart: (req) => call<Suggestion>('SuggestChart', { providerId: req.providerId, connection: req.connection, sql: req.sql, columns: req.columns, rows: req.rows.slice(0, 20), ...(req.hint ? { hint: req.hint } : {}) }),
  }
}

let shared: Promise<DashboardsApi> | null = null
/** The one client of this window. It picks the transport like `selectApi` does (the e2e build: HTTP; the desktop window: Wails). */
export function dashboardsApi(): Promise<DashboardsApi> {
  shared ??= (async () => {
    if (import.meta.env.MODE === 'e2e' || import.meta.env.DEV) {
      if (new URLSearchParams(window.location.search).get('api') === 'fake') return unavailable()
      const { httpTransport } = await import('./http')
      return createDashboardsApi(httpTransport(import.meta.env.VITE_DBVIEW_E2E_URL ?? window.location.origin))
    }
    const { createWailsTransport } = await import('./wails')
    return createDashboardsApi(createWailsTransport(toCoreError))
  })()
  return shared
}

/** The in-memory fake core has no dashboards: say so with the contract's own code instead of faking charts. */
function unavailable(): DashboardsApi {
  const no = (): Promise<never> => Promise.reject(new CoreError({ code: ErrorCode.NotSupported, message: 'Dashboards need the real core.', hint: 'Start the app or the e2e adapter instead of the in-memory fake.' }))
  return { listCharts: no, saveChart: no, deleteChart: no, listDashboards: no, saveDashboard: no, deleteDashboard: no, runChart: no, previewChart: no, cancelRun: no, exportDashboard: no, importDashboard: no, suggestChart: no }
}
