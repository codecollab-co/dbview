// Saves and restores the UI part of the workspace through the core (not browser storage).
import { z } from 'zod'
import type { ConnectionId, SavedTab, WorkspaceState } from '../api/types'
import { getApi } from './api'
import { useExplorer } from './explorer'
import { navSchema, useNavPrefs, type NavSnapshot } from './navPrefs'
import { useUi } from './ui'
import { splitOf, useWorkspace, type Tab } from './workspace'

const ref = z.object({
  schema: z.string(), name: z.string(), kind: z.enum(['table', 'view', 'materialized_view', 'sequence', 'function', 'procedure', 'trigger', 'index', 'type']),
  catalog: z.string().optional(), table: z.string().optional(), args: z.string().optional(),
})
const tab = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('console'), id: z.string(), title: z.string(), connectionId: z.string().nullable(), sql: z.string(), pinned: z.boolean().optional() }),
  z.object({ kind: z.literal('table'), id: z.string(), title: z.string(), connectionId: z.string(), ref, pinned: z.boolean().optional() }),
  z.object({ kind: z.literal('view'), id: z.string(), title: z.string(), connectionId: z.string().nullable(), view: z.string(), params: z.record(z.string(), z.string()), pinned: z.boolean().optional() }),
])
const schema = z.object({
  schemaVersion: z.literal(1),
  tabs: z.array(tab),
  activeTabId: z.string().nullable(),
  resultMode: z.enum(['streamed', 'paged']),
  explorerWidth: z.number(),
  resultsHeight: z.number(),
  nav: z.unknown().optional(),
})

/** Workspace state is written by older or newer builds too, so it is validated on read. */
export function parseWorkspace(raw: unknown): WorkspaceState | null {
  const r = schema.safeParse(raw)
  return r.success ? (r.data as WorkspaceState) : null
}

export async function restoreWorkspace(): Promise<void> {
  const saved = parseWorkspace(await getApi().getWorkspaceState())
  if (!saved) return
  const tabs = saved.tabs.map((t): Tab => {
    switch (t.kind) {
      case 'console': return { ...t, connectionId: t.connectionId as ConnectionId | null }
      case 'table': return { ...t, connectionId: t.connectionId as ConnectionId, preview: false }
      case 'view': return { ...t, connectionId: t.connectionId as ConnectionId | null }
    }
  })
  useWorkspace.getState().restore(tabs, saved.activeTabId)
  restoreNav(saved.nav)
  useUi.getState().setResultMode(saved.resultMode)
  useUi.getState().setLayout({ explorerWidth: saved.explorerWidth, resultsHeight: saved.resultsHeight })
}

export function snapshot(): WorkspaceState {
  const { tabs, activeId } = useWorkspace.getState()
  const ui = useUi.getState()
  return {
    schemaVersion: 1,
    tabs: tabs.map((t): SavedTab => {
      switch (t.kind) {
        case 'console': return t
        case 'table': return { kind: 'table', id: t.id, title: t.title, connectionId: t.connectionId, ref: t.ref, pinned: t.pinned }
        case 'view': return t
      }
    }),
    activeTabId: activeId,
    resultMode: ui.resultMode,
    explorerWidth: ui.explorerWidth,
    resultsHeight: ui.resultsHeight,
    nav: navSnapshot(),
  }
}

/** Debounced save (about 500 ms) on any change. Returns a stop function. */
export function startAutosave(): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined
  const schedule = () => {
    clearTimeout(timer)
    timer = setTimeout(() => { void getApi().saveWorkspaceState(snapshot()).catch(() => useUi.getState().toast('Could not save the workspace', 'danger')) }, 500)
  }
  const stops = [useWorkspace.subscribe(schedule), useNavPrefs.subscribe(schedule), useExplorer.subscribe((s, p) => { if (s.expanded !== p.expanded) schedule() }), useUi.subscribe((s, p) => { if (s.settings.defaultRowLimit !== p.settings.defaultRowLimit) schedule() }), useUi.subscribe((s, p) => { if (s.resultMode !== p.resultMode || s.explorerWidth !== p.explorerWidth || s.resultsHeight !== p.resultsHeight) schedule() })]
  return () => { clearTimeout(timer); stops.forEach((s) => s()) }
}

function navSnapshot(): NavSnapshot {
  const p = useNavPrefs.getState()
  return { sidebar: p.sidebar, showSystem: p.showSystem, expanded: [...useExplorer.getState().expanded], watermarks: p.watermarks, recents: [...p.recents], previewLimit: useUi.getState().settings.defaultRowLimit, pinned: [...p.pinned], railWide: p.railWide, appearance: p.appearance, startPage: p.startPage, railMore: p.railMore, split: splitOf(useWorkspace.getState()) }
}

/** Applies the saved navigation preferences; a part that does not parse is ignored, the tabs are unaffected. */
function restoreNav(raw: unknown): void {
  const r = navSchema.safeParse(raw)
  if (!r.success) return
  const n = r.data
  useNavPrefs.setState({ ...(n.sidebar ? { sidebar: n.sidebar } : {}), ...(n.showSystem !== undefined ? { showSystem: n.showSystem } : {}), ...(n.watermarks ? { watermarks: n.watermarks } : {}), ...(n.recents ? { recents: n.recents } : {}), ...(n.pinned ? { pinned: n.pinned } : {}), ...(n.railWide !== undefined ? { railWide: n.railWide } : {}), ...(n.startPage ? { startPage: n.startPage } : {}), ...(n.railMore !== undefined ? { railMore: n.railMore } : {}) })
  if (n.startPage === 'chat') useUi.setState({ aiOpen: true })
  if (n.appearance) useNavPrefs.getState().setAppearance(n.appearance)
  if (n.split !== undefined) useWorkspace.getState().restoreSplit(n.split)
  if (n.expanded) useExplorer.getState().restoreExpanded(n.expanded)
  if (n.previewLimit) useUi.getState().setSettings({ ...useUi.getState().settings, defaultRowLimit: n.previewLimit })
}
