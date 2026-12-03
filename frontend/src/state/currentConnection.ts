// "Which connection is the person working in": the one place the status bar, New console and the rail ask.
import type { ConnectionId } from '../api/types'
import { useConnections } from './connections'
import { useExplorer } from './explorer'
import { useWorkspace } from './workspace'

export type CurrentInput = {
  readonly known: readonly string[]
  readonly activeTabConnection: string | null
  /** Key of the selected tree node (`c|<id>`, `d|<id>|...`, `o|<id>|...`; a group key has no connection). */
  readonly selectedKey: string | null
  /** Open connections, oldest first. */
  readonly open: readonly string[]
}

/** The active tab's connection, else the selected tree node's, else the newest open one, else the only saved one. */
export function currentConnection(i: CurrentInput): string | null {
  const known = new Set(i.known)
  const fromKey = i.selectedKey && !i.selectedKey.startsWith('g|') ? i.selectedKey.split('|')[1] : undefined
  const open = [...i.open].reverse().find((id) => known.has(id))
  const only = i.known.length === 1 ? i.known[0] : undefined
  for (const id of [i.activeTabConnection, fromKey, open, only]) if (id && known.has(id)) return id
  return null
}

const input = (): CurrentInput => {
  const { items, sessions } = useConnections.getState()
  const { tabs, activeId } = useWorkspace.getState()
  return { known: items.map((c) => c.id), activeTabConnection: tabs.find((t) => t.id === activeId)?.connectionId ?? null, selectedKey: useExplorer.getState().selected, open: Object.keys(sessions) }
}

export const currentConnectionId = (): ConnectionId | null => currentConnection(input()) as ConnectionId | null

/** Same answer as `currentConnectionId`, re-rendering when it changes. */
export function useCurrentConnectionId(): ConnectionId | null {
  const items = useConnections((s) => s.items)
  const sessions = useConnections((s) => s.sessions)
  const { tabs, activeId } = useWorkspace()
  const selectedKey = useExplorer((s) => s.selected)
  return currentConnection({ known: items.map((c) => c.id), activeTabConnection: tabs.find((t) => t.id === activeId)?.connectionId ?? null, selectedKey, open: Object.keys(sessions) }) as ConnectionId | null
}
