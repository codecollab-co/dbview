import type { ConnectionId } from '../../api/types'
import { useConnections } from '../../state/connections'
import { connectionNode, useExplorer } from '../../state/explorer'
import { resetMetadata } from '../../state/metadata'

/** After a schema change: forget cached names, reload what the explorer already shows, and tell anyone else who cares. */
export function refreshAfterDdl(connectionId: ConnectionId): void {
  resetMetadata(connectionId)
  const ex = useExplorer.getState()
  const conn = useConnections.getState().items.find((c) => c.id === connectionId)
  if (conn && ex.children[connectionNode(conn).key]) void ex.reload(connectionNode(conn))
  for (const c of Object.values(ex.children)) {
    if (c.state !== 'ready') continue
    for (const n of c.nodes) if ((n.kind === 'folder' || n.kind === 'object') && n.connectionId === connectionId && ex.children[n.key]) void ex.reload(n)
  }
  window.dispatchEvent(new CustomEvent('dbview:schema-changed', { detail: { connectionId } }))
}
