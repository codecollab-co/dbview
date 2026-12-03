import type { Api } from '../api/types'
import { applyTheme } from '../lib/tokens'
import { setApi } from '../state/api'
import { useConnections } from '../state/connections'
import { startEventRouter } from '../state/events'
import { useApprovals } from '../state/approvals'
import { restoreWorkspace, startAutosave } from '../state/persist'
import { useUi } from '../state/ui'
import { registerBuiltinCommands } from '../state/commands'
import { useGroups } from '../state/groups'
import { loadEditorSettings } from '../state/editorSettings'
import { loadBindings } from './keys'
import { setNotifier } from './registry'

// WKWebView (the macOS desktop window) has no requestIdleCallback, so fall back to a short timer.
const whenIdle = (fn: () => void): void => {
  if ('requestIdleCallback' in window) window.requestIdleCallback(fn)
  else setTimeout(fn, 200)
}

/** Loads settings, connections and the saved workspace, then starts the event router and autosave. */
export async function boot(api: Api): Promise<() => void> {
  setApi(api)
  setNotifier((text) => useUi.getState().toast(text))
  registerBuiltinCommands()
  const stopEvents = startEventRouter()
  const settings = await api.getSettings()
  useUi.getState().setSettings(settings)
  applyTheme(settings.theme)
  await useConnections.getState().load()
  // Groups, shortcuts and editor settings are nice to have: a failure shows empty lists, not a broken start.
  void useGroups.getState().load()
  void loadBindings(() => api.nav.listShortcuts()).catch((e: unknown) => console.warn('shortcuts not loaded', e))
  void loadEditorSettings()
  void useApprovals.getState().load()
  await restoreWorkspace()
  const stopSave = startAutosave()
  // Warm the editor chunk while the shell is idle so the first console opens fast.
  if (!new URLSearchParams(location.search).has('cold')) whenIdle(() => { void import('../features/editor/monaco') })
  return () => { stopEvents(); stopSave() }
}
