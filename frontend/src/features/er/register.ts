// Plugs the ER diagram into the shell: the tab view, a rail button, a palette command and tree menu items. Called once from main.tsx.
import { Waypoints } from 'lucide-react'
import { registerCommand } from '../../app/keys'
import { registerNodeAction, registerRailItem, registerView } from '../../app/registry'
import type { ConnectionId } from '../../api/types'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { ErView } from './ErView'

export type ErTarget = { readonly connectionId: ConnectionId; readonly schema?: string; readonly catalog?: string }

/** One tab per connection and schema: asking again focuses it. */
export function openErTab(t: ErTarget): void {
  const name = useConnections.getState().items.find((c) => c.id === t.connectionId)?.name ?? 'connection'
  useWorkspace.getState().openView({
    view: 'er', title: `ER ${t.schema ? `${t.schema} · ` : ''}${name}`, connectionId: t.connectionId,
    params: { schema: t.schema ?? '', ...(t.catalog ? { catalog: t.catalog } : {}) },
  })
}

/** The connection of the active tab, or the only connection there is; otherwise the person is told what to do. */
function openForActive(): void {
  const w = useWorkspace.getState()
  const conns = useConnections.getState()
  const id = w.tabs.find((t) => t.id === w.activeId)?.connectionId ?? (conns.items.length === 1 ? (conns.items[0]?.id ?? null) : null)
  if (!id) { useUi.getState().toast('Open a connection or a tab first, so DBView knows which database to draw.'); return }
  openErTab({ connectionId: id, ...(conns.sessions[id]?.schema ? { schema: conns.sessions[id]?.schema } : {}) })
}

export function registerEr(): () => void {
  const offs = [
    registerView('er', ErView),
    registerRailItem({ id: 'er', label: 'ER diagram', icon: Waypoints, order: 420, run: openForActive }),
    registerCommand({ id: 'er.open', title: 'ER diagram…', run: openForActive }),
    registerNodeAction({
      id: 'er.open', kinds: ['connection', 'database', 'schema'], label: 'ER diagram…', order: 650,
      run: (c) => openErTab({ connectionId: c.connectionId, ...(c.schema ? { schema: c.schema } : {}), ...(c.catalog ? { catalog: c.catalog } : {}) }),
    }),
  ]
  return () => { for (const off of offs) off() }
}
