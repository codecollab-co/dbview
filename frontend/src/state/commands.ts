// The built-in commands. The list itself, the bindings and the keyboard handler are in app/keys.ts; features add
// their own with `registerCommand` (see the header there). Ids that are in the core's shortcut list take the binding
// the person chose; the older ids below are aliases other code still looks up with `commands.find(...)`.
import type { ThemeChoice } from '../api/types'
import { commands, registerCommand, runCommand, type CommandSpec } from '../app/keys'
import { dataCommands, useRegistry } from '../app/registry'
import { applyTheme } from '../lib/tokens'
import { getApi } from './api'
import { useAi } from './ai'
import { currentConnectionId } from './currentConnection'
import { useNavPrefs } from './navPrefs'
import { savedFor, useSaved } from './saved'
import { useUi } from './ui'
import { useWorkspace } from './workspace'

export { commands }
export type Shortcut = { readonly key: string; readonly shift?: boolean }
/** The shape the data features register their palette entries in. */
export type Command = { readonly id: string; readonly title: string; readonly shortcut?: Shortcut; readonly run: () => void }

/** The active console registers what Run and Stop do for it. */
export type ConsoleActions = { readonly run: (scope: 'statement' | 'all') => void; readonly stop: () => void }
export const consoleActions: { current: ConsoleActions | null } = { current: null }

/** Features the core does not have yet: say so instead of faking them. */
export const notYet = (feature: string): void => useUi.getState().toast(`${feature} is not available in this version of the core yet.`)

async function setTheme(theme: ThemeChoice): Promise<void> {
  const s = await getApi().updateSettings({ theme })
  useUi.getState().setSettings({ ...s, defaultRowLimit: useUi.getState().settings.defaultRowLimit })
  applyTheme(theme)
}

const activeTab = () => { const w = useWorkspace.getState(); return w.tabs.find((t) => t.id === w.activeId) }
const activeConsole = () => { const t = activeTab(); return t?.kind === 'console' ? t : undefined }

let zoom = 1
function setZoom(next: number): void {
  zoom = Math.min(2, Math.max(0.5, Math.round(next * 10) / 10))
  document.documentElement.style.setProperty('zoom', String(zoom))
}

/** A rail button of another feature (dashboards, tasks) by id; the shortcut says so when that feature is not in this build. */
function runRail(id: string, name: string): void {
  const item = useRegistry.getState().rail.find((r) => r.id === id)
  if (item) item.run()
  else useUi.getState().toast(`${name} are not part of this build yet.`)
}

export function focusExplorerSearch(): void {
  useNavPrefs.getState().setSidebar('explorer')
  setTimeout(() => window.dispatchEvent(new Event('dbview:focus-search')), 0)
}

const builtins: readonly CommandSpec[] = [
  { id: 'palette', title: 'Command palette', run: () => useUi.getState().openDialog({ kind: 'palette' }) },
  { id: 'app.settings', title: 'Open settings', run: () => useUi.getState().openDialog({ kind: 'settings' }) },
  { id: 'view.zoomIn', title: 'Zoom in', run: () => setZoom(zoom + 0.1) },
  { id: 'view.zoomOut', title: 'Zoom out', run: () => setZoom(zoom - 0.1) },
  { id: 'view.zoomReset', title: 'Reset zoom', run: () => setZoom(1) },
  { id: 'view.workspace', title: 'Switch to the workspace', run: () => useNavPrefs.getState().setSidebar('explorer') },
  { id: 'view.dashboard', title: 'Switch to the dashboards', run: () => runRail('dashboards', 'Dashboards') },
  { id: 'view.tasks', title: 'Switch to the tasks', run: () => runRail('tasks', 'Tasks') },
  { id: 'console.new', title: 'New console', run: () => { useWorkspace.getState().newConsole(currentConnectionId()) } },
  { id: 'console.close', title: 'Close the current tab', run: () => { const w = useWorkspace.getState(); if (w.activeId) w.close(w.activeId) } },
  { id: 'console.reopen', title: 'Reopen the closed tab', run: () => useWorkspace.getState().reopenClosed() },
  { id: 'ai.toggle', title: 'Show or hide the AI assistant', run: () => useUi.getState().toggleAi() },
  { id: 'ai.newChat', title: 'New AI chat', run: () => { useAi.getState().newChat(); useUi.setState({ aiOpen: true }) } },
  { id: 'explorer.toggle', title: 'Show or hide the explorer', run: () => useUi.getState().toggleExplorer() },
  { id: 'tree.search', title: 'Search the explorer', run: focusExplorerSearch },
  { id: 'editor.run', title: 'Run the statement at the cursor', when: () => consoleActions.current !== null, run: () => consoleActions.current?.run('statement') },
  { id: 'editor.runAll', title: 'Run all statements', when: () => consoleActions.current !== null, run: () => consoleActions.current?.run('all') },
  // Run all also answers to Mod+R, as in the reference app; it is not one of the core's rebindable shortcuts, so it has no row on the Shortcuts page.
  { id: 'editor.runAllAlt', title: 'Run all statements', scope: 'editor', palette: false, defaultBinding: 'Mod+R', when: () => consoleActions.current !== null, run: () => consoleActions.current?.run('all') },
  { id: 'editor.stop', title: 'Stop the running statement', when: () => consoleActions.current !== null, run: () => consoleActions.current?.stop() },
  {
    id: 'editor.save', title: 'Save the query', when: () => activeConsole() !== undefined,
    run: () => {
      const c = activeConsole()
      if (!c) return
      const ui = useUi.getState()
      // A console opened from a saved query saves back to it at once; any other asks for a name and folder first.
      if (!savedFor(c.id)) { ui.openDialog({ kind: 'save-query', sql: c.sql, connectionId: c.connectionId }); return }
      void useSaved.getState().update(c.id, c.sql).then((err) => ui.toast(err ?? `Saved ${savedFor(c.id)?.name ?? 'the query'}`, err ? 'danger' : 'info'))
    },
  },
  { id: 'editor.settings', title: 'Open the editor settings', run: () => useUi.getState().openDialog({ kind: 'settings', page: 'editor' }) },

  // Palette-only commands.
  { id: 'new-connection', title: 'New connection…', run: () => useUi.getState().openDialog({ kind: 'connection', editId: null }) },
  { id: 'saved-queries', title: 'Saved queries', run: () => useNavPrefs.getState().setSidebar('saved') },
  { id: 'history', title: 'History', run: () => useNavPrefs.getState().setSidebar('history') },
  { id: 'refresh-explorer', title: 'Refresh the explorer', run: () => { void import('../features/explorer/explorerActions').then((m) => m.refreshAll()) } },
  { id: 'toggle-system-objects', title: 'Show or hide system databases and schemas', run: () => useNavPrefs.getState().toggleSystem() },
  { id: 'ai-providers', title: 'AI providers…', run: () => useUi.getState().openDialog({ kind: 'ai-providers' }) },
  { id: 'approvals', title: 'Approvals…', run: () => useUi.getState().openDialog({ kind: 'approvals' }) },
  { id: 'theme-light', title: 'Theme: light', run: () => { void setTheme('light') } },
  { id: 'theme-dark', title: 'Theme: dark', run: () => { void setTheme('dark') } },
  { id: 'theme-system', title: 'Theme: follow the system', run: () => { void setTheme('system') } },
]

// Other code finds these by their first names (`commands.find((c) => c.id === 'new-console')`); they carry no keys of their own.
const aliases: readonly (readonly [string, string])[] = [
  ['new-console', 'console.new'], ['close-tab', 'console.close'], ['reopen-tab', 'console.reopen'], ['search-tree', 'tree.search'],
  ['toggle-explorer', 'explorer.toggle'], ['settings', 'app.settings'], ['toggle-ai', 'ai.toggle'], ['run', 'editor.run'], ['run-all', 'editor.runAll'], ['stop', 'editor.stop'],
]

// The core's defaults, used until (or without) the core's list: the fake API has none.
const DEFAULTS: Readonly<Record<string, string>> = {
  'app.settings': 'Mod+,', 'view.zoomIn': 'Mod+=', 'view.zoomOut': 'Mod+-', 'view.zoomReset': 'Mod+0', 'view.workspace': 'Mod+1', 'view.dashboard': 'Mod+2', 'view.tasks': 'Mod+3',
  'console.close': 'Mod+W', 'console.new': 'Mod+T', 'console.reopen': 'Mod+Shift+T', palette: 'Mod+K', 'ai.toggle': 'Mod+Shift+A', 'ai.newChat': 'Mod+Shift+L', 'explorer.toggle': 'Mod+B',
  'tree.search': 'Mod+Shift+O', 'editor.run': 'Mod+Enter', 'editor.runAll': 'Mod+Shift+Enter', 'editor.stop': 'Mod+.', 'editor.save': 'Mod+S', 'editor.settings': 'Mod+Shift+,',
}

let registered = false
/** Registers the built-ins and the data features' entries once; the shell calls it at start-up. */
export function registerBuiltinCommands(): void {
  if (registered) return
  registered = true
  for (const c of builtins) { const d = DEFAULTS[c.id]; registerCommand(d ? { ...c, defaultBinding: d } : c) }
  for (const [alias, target] of aliases) registerCommand({ id: alias, title: builtins.find((b) => b.id === target)?.title ?? alias, palette: false, run: () => runCommand(target) })
  for (const c of dataCommands) registerCommand({ id: c.id, title: c.title, run: c.run })
}
