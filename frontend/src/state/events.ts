import { isAiEvent, isQueryEvent, isTaskEvent } from '../api/types'
import { useTasks } from '../features/tasks/store'
import { useAi } from './ai'
import { getApi } from './api'
import { useApprovals } from './approvals'
import { useConnections } from './connections'
import { applyQueryEvent } from './consoles'
import { useTxn } from './txn'
import { useUi } from './ui'

/** The one subscription to core events: each event goes to the store that owns it. Call once at start-up. */
export function startEventRouter(): () => void {
  return getApi().onEvent((e) => {
    if (isQueryEvent(e)) applyQueryEvent(e)
    else if (isAiEvent(e)) useAi.getState().apply(e)
    else if (isTaskEvent(e)) {
      if (e.type === 'task.state') useTasks.getState().apply(e.task)
      else if (e.type === 'task.progress') useTasks.getState().progress(e.taskId, e.progress)
      else useTasks.getState().log(e.taskId, e.line)
    }
    else if (e.type === 'approval.waiting') useApprovals.getState().upsert(e.approval)
    else if (e.type === 'approval.resolved') useApprovals.getState().resolved(e.id, e.status)
    else if (e.type === 'txn.state') useTxn.getState().set(e.sessionId, e.status)
    else if (e.type === 'txn.rolledback') useUi.getState().toast(e.message || 'DBView rolled back a transaction.')
    else if (e.type === 'tunnel.state') useConnections.getState().setTunnel(e.connectionId, e.state, e.message ?? '')
  })
}
