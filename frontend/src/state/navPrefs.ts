// What the navigation side keeps between runs, inside the workspace state (state/persist.ts): the left panel,
// whether system objects show, tree expansion, connection watermarks, recent items and the table preview limit.
import { z } from 'zod'
import { create } from 'zustand'
import type { ConnectionId, ObjectRef } from '../api/types'
import { ACCENTS, DEFAULT_APPEARANCE, FONTS, LANGUAGES, applyAppearance, type Appearance } from '../lib/appearance'
import { useUi } from './ui'

export const SIDEBARS = ['explorer', 'saved', 'history'] as const
export type Sidebar = (typeof SIDEBARS)[number]

export type Recent =
  | { readonly kind: 'table'; readonly connectionId: string; readonly ref: ObjectRef }
  | { readonly kind: 'query'; readonly connectionId: string | null; readonly name: string; readonly sql: string }

const ref = z.object({
  schema: z.string(), name: z.string(), kind: z.enum(['table', 'view', 'materialized_view', 'sequence', 'function', 'procedure', 'trigger', 'index', 'type']),
  catalog: z.string().optional(), table: z.string().optional(), args: z.string().optional(),
})
const recent = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('table'), connectionId: z.string(), ref }),
  z.object({ kind: z.literal('query'), connectionId: z.string().nullable(), name: z.string(), sql: z.string() }),
])
export const navSchema = z.object({
  sidebar: z.enum(SIDEBARS),
  showSystem: z.boolean(),
  expanded: z.array(z.string()),
  watermarks: z.record(z.string(), z.string()),
  recents: z.array(recent),
  previewLimit: z.number().int().min(1).max(100000),
  pinned: z.array(z.object({ connectionId: z.string(), ref })),
  railWide: z.boolean(),
  appearance: z.object({ accent: z.enum(ACCENTS), font: z.enum(Object.keys(FONTS) as [keyof typeof FONTS, ...(keyof typeof FONTS)[]]), language: z.enum(Object.keys(LANGUAGES) as [keyof typeof LANGUAGES, ...(keyof typeof LANGUAGES)[]]), dim: z.boolean().default(false) }),
  startPage: z.enum(['explorer', 'chat']),
  railMore: z.boolean(),
  /** The second pane of a split work area: the tab ids that sit in it. */
  split: z.object({ dir: z.enum(['right', 'down']), second: z.array(z.string()) }).nullable(),
}).partial()
export type NavSnapshot = z.infer<typeof navSchema>

const MAX_RECENTS = 12

/** A table, view or materialized view the person pinned to the top of the explorer. */
export type Pinned = { readonly connectionId: string; readonly ref: ObjectRef }
const samePin = (a: Pinned, b: Pinned) => a.connectionId === b.connectionId && a.ref.catalog === b.ref.catalog && a.ref.schema === b.ref.schema && a.ref.name === b.ref.name && a.ref.kind === b.ref.kind
export const isPinned = (list: readonly Pinned[], p: Pinned): boolean => list.some((x) => samePin(x, p))
/** Pins the item (newest last), or unpins it when it is pinned already. */
export const togglePinned = (list: readonly Pinned[], p: Pinned): readonly Pinned[] => (isPinned(list, p) ? list.filter((x) => !samePin(x, p)) : [...list, p])

/** Newest first, no duplicates, at most MAX_RECENTS. Pure, so it is tested. */
export function pushRecent(list: readonly Recent[], item: Recent): readonly Recent[] {
  const same = (a: Recent, b: Recent) => (a.kind === 'table' && b.kind === 'table' ? a.connectionId === b.connectionId && a.ref.schema === b.ref.schema && a.ref.name === b.ref.name && a.ref.catalog === b.ref.catalog : a.kind === 'query' && b.kind === 'query' && a.sql === b.sql)
  return [item, ...list.filter((x) => !same(x, item))].slice(0, MAX_RECENTS)
}

type NavPrefsState = {
  readonly sidebar: Sidebar
  readonly showSystem: boolean
  readonly watermarks: Readonly<Record<string, string>>
  readonly recents: readonly Recent[]
  readonly pinned: readonly Pinned[]
  /** The left rail shows its labels. */
  readonly railWide: boolean
  readonly appearance: Appearance
  /** Where a new session starts: the explorer, or with the AI chat open. */
  readonly startPage: StartPage
  /** The rail's "More tools" group is open. */
  readonly railMore: boolean
  readonly setStartPage: (p: StartPage) => void
  readonly toggleRailMore: () => void
  readonly togglePin: (p: Pinned) => void
  readonly toggleRail: () => void
  readonly setAppearance: (patch: Partial<Appearance>) => void
  readonly setSidebar: (s: Sidebar) => void
  readonly toggleSystem: () => void
  readonly setWatermark: (id: ConnectionId, text: string) => void
  readonly addRecent: (r: Recent) => void
}

export type StartPage = 'explorer' | 'chat'

export const useNavPrefs = create<NavPrefsState>((set) => ({
  sidebar: 'explorer',
  showSystem: false,
  watermarks: {},
  recents: [],
  pinned: [],
  railWide: false,
  appearance: DEFAULT_APPEARANCE,
  startPage: 'explorer',
  railMore: false, // folded until the person opens it; the choice is saved with the workspace
  setStartPage: (startPage) => set({ startPage }),
  toggleRailMore: () => set((s) => ({ railMore: !s.railMore })),
  togglePin: (p) => set((s) => ({ pinned: togglePinned(s.pinned, p) })),
  toggleRail: () => set((s) => ({ railWide: !s.railWide })),
  setAppearance: (patch) => set((s) => { const appearance = { ...s.appearance, ...patch }; applyAppearance(appearance); return { appearance } }),
  setSidebar: (sidebar) => { set({ sidebar }); useUi.setState({ explorerOpen: true }) },
  toggleSystem: () => set((s) => ({ showSystem: !s.showSystem })),
  setWatermark: (id, text) => set((s) => ({ watermarks: Object.fromEntries(Object.entries({ ...s.watermarks, [id]: text.trim() }).filter(([, v]) => v !== '')) })),
  addRecent: (r) => set((s) => ({ recents: pushRecent(s.recents, r) })),
}))
