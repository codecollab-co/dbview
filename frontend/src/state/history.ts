// The History sidebar's data: filters, a page at a time with the core's cursor.
import { create } from 'zustand'
import type { HistoryFilter, HistoryKind, HistoryRow, HistoryStatus } from '../api/nav'
import { errorMessage } from '../api/types'
import { getApi } from './api'

export type Since = 'any' | 'hour' | 'today' | 'week'
export type Filters = { readonly search: string; readonly status: HistoryStatus | ''; readonly kind: HistoryKind | ''; readonly since: Since; readonly connectionId: string }
export const NO_FILTERS: Filters = { search: '', status: '', kind: '', since: 'any', connectionId: '' }

export function sinceIso(s: Since, now: Date): string | undefined {
  if (s === 'any') return undefined
  if (s === 'hour') return new Date(now.getTime() - 3_600_000).toISOString()
  if (s === 'week') return new Date(now.getTime() - 7 * 86_400_000).toISOString()
  return new Date(now.getFullYear(), now.getMonth(), now.getDate()).toISOString()
}

export const toRequest = (f: Filters, now: Date = new Date()): HistoryFilter => ({
  ...(f.search.trim() ? { search: f.search.trim() } : {}), ...(f.status ? { status: f.status } : {}), ...(f.kind ? { kind: f.kind } : {}),
  ...(f.connectionId ? { connectionId: f.connectionId } : {}), ...(sinceIso(f.since, now) ? { since: sinceIso(f.since, now) } : {}),
})

type HistoryState = {
  readonly filters: Filters
  readonly rows: readonly HistoryRow[]
  readonly next: string | undefined
  readonly status: { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready' }
  readonly more: boolean
  readonly setFilters: (f: Partial<Filters>) => void
  readonly load: () => Promise<void>
  readonly loadMore: () => Promise<void>
}

let seq = 0
export const useHistory = create<HistoryState>((set, get) => ({
  filters: NO_FILTERS,
  rows: [],
  next: undefined,
  status: { kind: 'loading' },
  more: false,
  setFilters: (f) => { set((s) => ({ filters: { ...s.filters, ...f } })); void get().load() },
  load: async () => {
    const mine = ++seq
    set({ status: { kind: 'loading' } })
    try {
      const page = await getApi().nav.searchHistory(toRequest(get().filters))
      if (mine === seq) set({ rows: page.items, next: page.nextCursor, status: { kind: 'ready' } })
    } catch (e) { if (mine === seq) set({ status: { kind: 'error', message: errorMessage(e) } }) }
  },
  loadMore: async () => {
    const cursor = get().next
    if (!cursor || get().more) return
    set({ more: true })
    try {
      const page = await getApi().nav.searchHistory({ ...toRequest(get().filters), cursor })
      set((s) => ({ rows: [...s.rows, ...page.items], next: page.nextCursor, more: false }))
    } catch (e) { set({ more: false, status: { kind: 'error', message: errorMessage(e) } }) }
  },
}))
