import type { ConnectionSummary } from '../../api/types'
import { useConnections } from '../../state/connections'
import { useExplorer } from '../../state/explorer'
import { useGroups } from '../../state/groups'
import { useNavPrefs } from '../../state/navPrefs'
import { connectionNode } from '../explorer/treeModel'

/** After Save: the explorer shows the connection open with its tree expanded. A connection that was open is closed first, so it reconnects with the new settings. */
export async function openAndExpand(c: ConnectionSummary, wasOpen: boolean): Promise<void> {
  const ex = useExplorer.getState()
  useNavPrefs.getState().setSidebar('explorer')
  if (wasOpen) {
    await useConnections.getState().close(c.id).catch(() => undefined) // a failed close leaves the old session; the reopen below shows its own error
    ex.forget(c.id)
  }
  const group = useGroups.getState().items.find((g) => g.id === c.groupId)
  if (group?.collapsed) await useGroups.getState().setCollapsed(group.id, false)
  const node = connectionNode(c)
  ex.select(node.key)
  ex.toggle(node, true)
}
