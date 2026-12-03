import { create } from 'zustand'
import type { SavedQuery, SaveQueryInput } from '../api/nav'
import { ErrorCode, errorMessage, isCoreError } from '../api/types'
import { getApi } from './api'

type SavedState = {
  readonly status: { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready' }
  readonly items: readonly SavedQuery[]
  readonly load: () => Promise<void>
  /** Returns the core's message when it refuses (a name already used asks for `overwrite`), or null. */
  readonly save: (q: SaveQueryInput) => Promise<{ readonly error: string; readonly exists: boolean } | null>
  /** Writes the console's text to the saved query it was opened from. Returns the core's message when it fails. */
  readonly update: (tabId: string, sql: string) => Promise<string | null>
  readonly rename: (id: string, name: string) => Promise<string | null>
  readonly move: (id: string, folder: string) => Promise<string | null>
  readonly remove: (id: string) => Promise<string | null>
}

/** Consoles opened from a saved query: Mod+S writes the text back to it without asking. Kept in memory only. */
const linked = new Map<string, SavedQuery>()
export const linkConsole = (tabId: string, q: SavedQuery): void => { linked.set(tabId, q) }
export const savedFor = (tabId: string): SavedQuery | undefined => linked.get(tabId)

export const useSaved = create<SavedState>((set, get) => {
  const run = async (f: () => Promise<unknown>): Promise<string | null> => { try { await f(); await get().load(); return null } catch (e) { return errorMessage(e) } }
  return {
    status: { kind: 'loading' },
    items: [],
    load: async () => {
      try { set({ items: await getApi().nav.listSavedQueries({ scope: 'all' }), status: { kind: 'ready' } }) } catch (e) { set({ status: { kind: 'error', message: errorMessage(e) } }) }
    },
    save: async (q) => {
      try { await getApi().nav.saveQuery(q); await get().load(); return null } catch (e) {
        return { error: errorMessage(e), exists: isCoreError(e) && e.code === ErrorCode.Conflict }
      }
    },
    update: async (tabId, sql) => {
      const q = linked.get(tabId)
      if (!q) return 'This console was not opened from a saved query.'
      try {
        const saved = await getApi().nav.saveQuery({ id: q.id, name: q.name, sql, overwrite: true, ...(q.connectionId ? { connectionId: q.connectionId } : {}), ...(q.folder ? { folder: q.folder } : {}) })
        linked.set(tabId, saved); await get().load(); return null
      } catch (e) { return errorMessage(e) }
    },
    rename: (id, name) => run(() => getApi().nav.renameSavedQuery(id, name)),
    move: (id, folder) => run(() => getApi().nav.moveSavedQuery(id, folder)),
    remove: (id) => run(() => getApi().nav.deleteSavedQuery(id)),
  }
})

/** Group by folder (empty folder last), names sorted inside; pure so the order is tested. */
export function groupByFolder(items: readonly SavedQuery[], text: string): readonly { readonly folder: string; readonly items: readonly SavedQuery[] }[] {
  const q = text.trim().toLowerCase()
  const by = new Map<string, SavedQuery[]>()
  for (const s of items) {
    if (q && !s.name.toLowerCase().includes(q) && !s.sql.toLowerCase().includes(q)) continue
    const f = s.folder ?? ''
    by.set(f, [...(by.get(f) ?? []), s])
  }
  return [...by.entries()].sort(([a], [b]) => (a === '' ? 1 : b === '' ? -1 : a.localeCompare(b))).map(([folder, list]) => ({ folder, items: [...list].sort((a, b) => a.name.localeCompare(b.name)) }))
}
