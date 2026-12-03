import { create } from 'zustand'
import { dashboardsApi, type Chart, type ChartDraft, type Dashboard } from '../../api/dashboards'
import type { CoreError } from '../../api/types'

/** Where the dashboards tab is: the list, one dashboard, or the chart builder (with the screen to return to). */
export type Screen =
  | { readonly kind: 'list' }
  | { readonly kind: 'dashboard'; readonly id: string; readonly edit?: boolean; readonly addChartId?: string }
  | { readonly kind: 'builder'; readonly draft: ChartDraft; readonly then: { readonly kind: 'list' } | { readonly kind: 'dashboard'; readonly id: string } }

type Load = { readonly kind: 'idle' } | { readonly kind: 'loading' } | { readonly kind: 'ready' } | { readonly kind: 'error'; readonly error: CoreError | Error }

type State = {
  readonly screen: Screen
  readonly charts: readonly Chart[]
  readonly dashboards: readonly Dashboard[]
  readonly load: Load
  readonly go: (s: Screen) => void
  readonly reload: () => Promise<void>
  readonly putChart: (c: Chart) => void
  readonly putDashboard: (d: Dashboard) => void
  readonly dropChart: (id: string) => void
  readonly dropDashboard: (id: string) => void
}

const upsert = <T extends { readonly id: string }>(list: readonly T[], item: T): readonly T[] => (list.some((x) => x.id === item.id) ? list.map((x) => (x.id === item.id ? item : x)) : [...list, item])

export const useDash = create<State>((set) => ({
  screen: { kind: 'list' },
  charts: [],
  dashboards: [],
  load: { kind: 'idle' },
  go: (screen) => set({ screen }),
  reload: async () => {
    set({ load: { kind: 'loading' } })
    try {
      const api = await dashboardsApi()
      const [charts, dashboards] = await Promise.all([api.listCharts(), api.listDashboards()])
      set({ charts, dashboards, load: { kind: 'ready' } })
    } catch (e) {
      set({ load: { kind: 'error', error: e instanceof Error ? e : new Error(String(e)) } })
    }
  },
  putChart: (c) => set((s) => ({ charts: upsert(s.charts, c) })),
  putDashboard: (d) => set((s) => ({ dashboards: upsert(s.dashboards, d) })),
  dropChart: (id) => set((s) => ({ charts: s.charts.filter((c) => c.id !== id) })),
  dropDashboard: (id) => set((s) => ({ dashboards: s.dashboards.filter((d) => d.id !== id) })),
}))

/** A blank chart for a connection (the builder's start point). */
export const blankChart = (connectionId: string, over: Partial<ChartDraft> = {}): ChartDraft => ({
  name: '', connectionId, sql: '', type: 'bar', mapping: {}, options: { legend: 'bottom', palette: 'default' }, params: [], ...over,
})
