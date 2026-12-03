import { create } from 'zustand'
import type { GroupInput, GroupView } from '../api/nav'
import { errorMessage } from '../api/types'
import { getApi } from './api'
import { useConnections } from './connections'
import { useUi } from './ui'

type GroupsState = {
  readonly items: readonly GroupView[]
  readonly load: () => Promise<void>
  readonly save: (g: GroupInput) => Promise<GroupView | null>
  readonly remove: (id: string) => Promise<void>
  readonly setCollapsed: (id: string, collapsed: boolean) => Promise<void>
  /** Drag and drop and the "Move to" menu: connections into a group (or out of one), or groups reordered. */
  readonly move: (req: { ids: readonly string[]; groupId?: string; beforeId?: string }) => Promise<void>
}

const fail = (e: unknown): void => useUi.getState().toast(errorMessage(e), 'danger')

export const useGroups = create<GroupsState>((set, get) => ({
  items: [],
  load: async () => { try { set({ items: await getApi().nav.listGroups() }) } catch (e) { fail(e) } },
  save: async (g) => {
    try {
      const saved = await getApi().nav.saveGroup(g)
      set((s) => ({ items: s.items.some((x) => x.id === saved.id) ? s.items.map((x) => (x.id === saved.id ? saved : x)) : [...s.items, saved] }))
      return saved
    } catch (e) { fail(e); return null }
  },
  remove: async (id) => {
    try { await getApi().nav.deleteGroup(id); await Promise.all([get().load(), useConnections.getState().load()]) } catch (e) { fail(e) }
  },
  setCollapsed: async (id, collapsed) => {
    set((s) => ({ items: s.items.map((x) => (x.id === id ? { ...x, collapsed } : x)) })) // the tree answers at once; the core keeps it for the next start
    try { await getApi().nav.setGroupCollapsed(id, collapsed) } catch (e) { fail(e); await get().load() }
  },
  move: async (req) => {
    try { await getApi().nav.moveItems(req); await Promise.all([get().load(), useConnections.getState().load()]) } catch (e) { fail(e) }
  },
}))
