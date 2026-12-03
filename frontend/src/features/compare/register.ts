// Plugs schema compare into the shell. Called once from main.tsx.
import { GitCompare } from 'lucide-react'
import { registerCommand } from '../../app/keys'
import { registerNodeAction, registerRailItem, registerView } from '../../app/registry'
import { useConnections } from '../../state/connections'
import { useWorkspace } from '../../state/workspace'
import { CompareView } from './CompareView'
import { paramsOf, type SideDraft } from './model'

/** Opens the compare tab. Without a connection it uses the one of the active tab, or the first one. */
function openCompare(source: Partial<SideDraft> = {}): void {
  const ws = useWorkspace.getState()
  const active = ws.tabs.find((t) => t.id === ws.activeId)
  const connectionId = source.connectionId || active?.connectionId || useConnections.getState().items[0]?.id
  ws.openView({ view: 'compare', title: 'Compare schemas', connectionId: connectionId ?? null, params: paramsOf({ ...source, ...(connectionId ? { connectionId } : {}) }) })
}

const useCompareActive = (): boolean => useWorkspace((s) => { const t = s.tabs.find((x) => x.id === s.activeId); return t?.kind === 'view' && t.view === 'compare' })

export function registerCompare(): () => void {
  const offs = [
    registerView('compare', CompareView),
    registerRailItem({ id: 'compare', label: 'Compare schemas', icon: GitCompare, order: 450, run: () => openCompare(), useActive: useCompareActive }),
    registerCommand({ id: 'compare.open', title: 'Compare schemas…', run: () => openCompare() }),
    registerNodeAction({
      id: 'compare.node', kinds: ['schema', 'database', 'connection'], label: 'Compare schemas…', order: 750,
      run: (c) => openCompare({ connectionId: c.connectionId, ...(c.catalog ? { database: c.catalog } : {}), ...(c.kind === 'schema' && c.schema ? { schema: c.schema } : {}) }),
    }),
  ]
  return () => { for (const off of offs) off() }
}
