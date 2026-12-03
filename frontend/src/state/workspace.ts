import { create } from 'zustand'
import type { ConnectionId, ObjectRef } from '../api/types'

/** A tab drawn by a component a feature registered with `registerView` (app/registry.ts): designer, ER, compare, DDL, table details... */
export type ViewTab = { readonly kind: 'view'; readonly id: string; readonly title: string; readonly connectionId: ConnectionId | null; readonly view: string; readonly params: Readonly<Record<string, string>>; readonly pinned?: boolean }
export type Tab =
  | { readonly kind: 'console'; readonly id: string; readonly title: string; readonly connectionId: ConnectionId | null; readonly sql: string; readonly pinned?: boolean }
  | { readonly kind: 'table'; readonly id: string; readonly title: string; readonly connectionId: ConnectionId; readonly ref: ObjectRef; readonly preview: boolean; readonly pinned?: boolean }
  | ViewTab

/** The work area in two panes: `second` holds the ids of the tabs in the right (or lower) pane, every other tab is in the first. Each pane remembers its own active tab. */
export type Split = { readonly dir: 'right' | 'down'; readonly second: readonly string[]; readonly active: { readonly first: string | null; readonly second: string | null } }
export type Pane = 'first' | 'second'

export const paneOf = (split: Split | null, id: string): Pane => (split?.second.includes(id) ? 'second' : 'first')
/** What is saved of a split: the direction and which tabs are in the second pane. */
export const splitOf = (s: { readonly split: Split | null }): { readonly dir: 'right' | 'down'; readonly second: string[] } | null => (s.split ? { dir: s.split.dir, second: [...s.split.second] } : null)

/** Makes a split consistent with the tabs: no closed tabs in it, no empty pane (the split ends), each pane's active tab is one of its tabs. Returns `split` itself when nothing changed. */
export function normalizeSplit(tabs: readonly Tab[], activeId: string | null, split: Split | null): Split | null {
  if (!split) return null
  const second = split.second.filter((id) => tabs.some((t) => t.id === id))
  const first = tabs.filter((t) => !second.includes(t.id)).map((t) => t.id)
  if (second.length === 0 || first.length === 0) return null
  const keep = (cur: string | null, ids: readonly string[]) => (cur !== null && ids.includes(cur) ? cur : (ids[ids.length - 1] ?? null))
  const a1 = activeId && first.includes(activeId) ? activeId : keep(split.active.first, first)
  const a2 = activeId && second.includes(activeId) ? activeId : keep(split.active.second, second)
  if (second.length === split.second.length && a1 === split.active.first && a2 === split.active.second) return split
  return { dir: split.dir, second, active: { first: a1, second: a2 } }
}

type WorkspaceState = {
  readonly tabs: readonly Tab[]
  readonly activeId: string | null
  readonly split: Split | null
  readonly closed: readonly Tab[] // undo for "reopen closed tab"
  readonly newConsole: (connectionId: ConnectionId | null, sql?: string) => string
  readonly openTable: (connectionId: ConnectionId, ref: ObjectRef, sticky: boolean) => void
  /** Opens (or focuses) a tab drawn by a registered view. The same view with the same params is one tab. */
  readonly openView: (v: { view: string; title: string; connectionId?: ConnectionId | null; params?: Readonly<Record<string, string>> }) => string
  readonly rename: (id: string, title: string) => void
  readonly togglePin: (id: string) => void
  readonly duplicate: (id: string) => void
  readonly activate: (id: string) => void
  readonly close: (id: string) => void
  readonly closeOthers: (id: string) => void
  readonly closeToLeft: (id: string) => void
  readonly closeToRight: (id: string) => void
  readonly closeAll: () => void
  readonly reopenClosed: () => void
  readonly setSql: (id: string, sql: string) => void
  readonly setTabConnection: (id: string, connectionId: ConnectionId) => void
  readonly restore: (tabs: readonly Tab[], activeId: string | null) => void
  /** Puts the tab in the other pane, starting a split in this direction if there is none. A pane's only tab is copied instead of moved. */
  readonly splitTab: (id: string, dir: 'right' | 'down') => void
  /** Drag and drop: moves the tab into a pane (a split must exist). Emptying a pane ends the split. */
  readonly moveToPane: (id: string, pane: Pane) => void
  readonly restoreSplit: (saved: { readonly dir: 'right' | 'down'; readonly second: readonly string[] } | null) => void
}

let seq = 0
const nextId = () => `tab-${Date.now().toString(36)}-${++seq}`

type Slice = Pick<WorkspaceState, 'tabs' | 'activeId' | 'closed'>
/** Keeps the tabs `keep` accepts; the closed ones go on the reopen stack and the active tab falls back to the first kept one. */
function keepOnly(s: Slice, keep: (t: Tab, i: number) => boolean): Slice {
  const kept = s.tabs.filter(keep)
  const gone = s.tabs.filter((t, i) => !keep(t, i))
  if (gone.length === 0) return s
  const activeId = kept.some((t) => t.id === s.activeId) ? s.activeId : (kept[kept.length - 1]?.id ?? null)
  return { tabs: kept, activeId, closed: [...gone.reverse(), ...s.closed].slice(0, 10) }
}

export const useWorkspace = create<WorkspaceState>((set, get) => ({
  tabs: [],
  activeId: null,
  split: null,
  closed: [],
  newConsole: (connectionId, sql = '') => {
    const n = get().tabs.filter((t) => t.kind === 'console').length + 1
    const id = nextId()
    set((s) => ({ tabs: [...s.tabs, { kind: 'console', id, title: `console ${n}`, connectionId, sql }], activeId: id, split: joinPane(s, id) }))
    return id
  },
  openTable: (connectionId, ref, sticky) => set((s) => {
    const same = s.tabs.find((t) => t.kind === 'table' && t.connectionId === connectionId && t.ref.schema === ref.schema && t.ref.name === ref.name)
    if (same) return { activeId: same.id, tabs: sticky ? s.tabs.map((t) => (t.id === same.id && t.kind === 'table' ? { ...t, preview: false } : t)) : s.tabs }
    const tab: Tab = { kind: 'table', id: nextId(), title: ref.name, connectionId, ref, preview: !sticky }
    // A single click replaces the previous preview tab, like an editor's preview mode.
    const kept = s.tabs.filter((t) => !(t.kind === 'table' && t.preview))
    return { tabs: [...kept, tab], activeId: tab.id, split: joinPane(s, tab.id) }
  }),
  openView: ({ view, title, connectionId = null, params = {} }) => {
    const key = JSON.stringify([view, connectionId, Object.entries(params).sort()])
    const same = get().tabs.find((t) => t.kind === 'view' && JSON.stringify([t.view, t.connectionId, Object.entries(t.params).sort()]) === key)
    if (same) { set({ activeId: same.id }); return same.id }
    const id = nextId()
    set((s) => ({ tabs: [...s.tabs, { kind: 'view', id, title, connectionId, view, params }], activeId: id, split: joinPane(s, id) }))
    return id
  },
  rename: (id, title) => set((s) => ({ tabs: s.tabs.map((t) => (t.id === id && title.trim() !== '' ? { ...t, title: title.trim() } : t)) })),
  togglePin: (id) => set((s) => {
    const flipped = s.tabs.map((t) => (t.id === id ? { ...t, pinned: !t.pinned } : t))
    // Pinned tabs sit together at the left, in their old order.
    return { tabs: [...flipped.filter((t) => t.pinned), ...flipped.filter((t) => !t.pinned)] }
  }),
  duplicate: (id) => set((s) => {
    const i = s.tabs.findIndex((t) => t.id === id)
    const t = s.tabs[i]
    if (!t) return s
    const copy: Tab = { ...t, id: nextId(), pinned: false, ...(t.kind === 'table' ? { preview: false } : {}), title: t.kind === 'console' ? `${t.title} copy` : t.title }
    return { tabs: [...s.tabs.slice(0, i + 1), copy, ...s.tabs.slice(i + 1)], activeId: copy.id, split: s.split && paneOf(s.split, id) === 'second' ? { ...s.split, second: [...s.split.second, copy.id] } : s.split }
  }),
  activate: (id) => set({ activeId: id }),
  close: (id) => set((s) => {
    const idx = s.tabs.findIndex((t) => t.id === id)
    const tab = s.tabs[idx]
    if (!tab) return s
    const tabs = s.tabs.filter((t) => t.id !== id)
    const activeId = s.activeId === id ? (tabs[Math.min(idx, tabs.length - 1)]?.id ?? null) : s.activeId
    return { tabs, activeId, closed: [tab, ...s.closed].slice(0, 10) }
  }),
  closeOthers: (id) => set((s) => keepOnly(s, (t) => t.id === id || t.pinned === true)),
  closeToLeft: (id) => set((s) => { const i = s.tabs.findIndex((t) => t.id === id); return i < 0 ? s : keepOnly(s, (t, j) => j >= i || t.pinned === true) }),
  closeToRight: (id) => set((s) => { const i = s.tabs.findIndex((t) => t.id === id); return i < 0 ? s : keepOnly(s, (t, j) => j <= i || t.pinned === true) }),
  closeAll: () => set((s) => keepOnly(s, (t) => t.pinned === true)),
  reopenClosed: () => set((s) => {
    const [tab, ...rest] = s.closed
    return tab ? { tabs: [...s.tabs, tab], activeId: tab.id, closed: rest } : s
  }),
  setSql: (id, sql) => set((s) => ({ tabs: s.tabs.map((t) => (t.id === id && t.kind === 'console' ? { ...t, sql } : t)) })),
  setTabConnection: (id, connectionId) => set((s) => ({ tabs: s.tabs.map((t) => (t.id === id && t.kind === 'console' ? { ...t, connectionId } : t)) })),
  restore: (tabs, activeId) => set({ tabs, activeId }),
  splitTab: (id, dir) => set((s) => {
    const t = s.tabs.find((x) => x.id === id)
    if (!t) return s
    const from = paneOf(s.split, id)
    const inPane = s.tabs.filter((x) => paneOf(s.split, x.id) === from).length
    const second = s.split?.second ?? []
    if (inPane > 1) {
      return { split: { dir, second: from === 'first' ? [...second, id] : second.filter((x) => x !== id), active: s.split?.active ?? { first: null, second: null } }, activeId: id }
    }
    // The pane's only tab stays where it is and a copy opens in the other pane.
    const copy: Tab = { ...t, id: nextId(), pinned: false, ...(t.kind === 'table' ? { preview: false } : {}) }
    return { tabs: [...s.tabs, copy], activeId: copy.id, split: { dir, second: from === 'first' ? [...second, copy.id] : second, active: s.split?.active ?? { first: null, second: null } } }
  }),
  moveToPane: (id, pane) => set((s) => {
    if (!s.split || !s.tabs.some((t) => t.id === id) || paneOf(s.split, id) === pane) return s
    return { split: { ...s.split, second: pane === 'second' ? [...s.split.second, id] : s.split.second.filter((x) => x !== id) }, activeId: id }
  }),
  restoreSplit: (saved) => set((s) => ({ split: saved ? normalizeSplit(s.tabs, s.activeId, { dir: saved.dir, second: saved.second, active: { first: null, second: null } }) : null })),
}))

/** A tab opened while the second pane has focus joins that pane. */
function joinPane(s: { readonly split: Split | null; readonly activeId: string | null }, id: string): Split | null {
  return s.split && s.activeId && paneOf(s.split, s.activeId) === 'second' ? { ...s.split, second: [...s.split.second, id] } : s.split
}

// Closing tabs, restoring a workspace and activating a tab can leave a split inconsistent; this repairs it after every change.
useWorkspace.subscribe((s) => {
  const next = normalizeSplit(s.tabs, s.activeId, s.split)
  if (next !== s.split) useWorkspace.setState({ split: next })
})
