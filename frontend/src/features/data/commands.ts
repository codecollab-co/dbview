// Palette commands of the data features. They act on the connection of the active tab, or the only connection there is.
import type { ConnectionId } from '../../api/types'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { openDesignerTab } from '../designer/open'
import { requestQuit } from '../tasks/TasksHost'
import { useTasks } from '../tasks/store'
import { useTransfer } from '../transfer/store'

function withConnection(run: (id: ConnectionId, schema: string) => void): void {
  const w = useWorkspace.getState()
  const tab = w.tabs.find((t) => t.id === w.activeId)
  const conns = useConnections.getState()
  const id = tab?.connectionId ?? (conns.items.length === 1 ? (conns.items[0]?.id ?? null) : null)
  if (!id) { useUi.getState().toast('Open a connection or a tab first, so DBView knows which one to use.'); return }
  run(id, conns.sessions[id]?.schema ?? '')
}

export type DataCommand = { readonly id: string; readonly title: string; readonly run: () => void }
export const dataCommands: readonly DataCommand[] = [
  { id: 'data.tasks', title: 'Tasks…', run: () => useTasks.getState().setPanel(true) },
  { id: 'data.new-table', title: 'New table…', run: () => withConnection((connectionId, schema) => openDesignerTab({ connectionId, schema })) },
  { id: 'data.import', title: 'Import data…', run: () => withConnection((connectionId) => useTransfer.getState().open({ kind: 'import', connectionId, table: null })) },
  { id: 'data.run-file', title: 'Run SQL file…', run: () => withConnection((connectionId, schema) => useTransfer.getState().open({ kind: 'run-file', connectionId, ...(schema ? { schema } : {}) })) },
  { id: 'data.quit', title: 'Quit DBView…', run: () => { void requestQuit() } },
]
