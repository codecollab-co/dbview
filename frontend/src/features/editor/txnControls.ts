import { useEffect } from 'react'
import type { ConnectionId } from '../../api/types'
import { getApi } from '../../state/api'
import { useConsoles } from '../../state/consoles'
import { txnCall, useTxn } from '../../state/txn'

/** Manual transaction state and calls of one console. A call needs the console's own session, which does not exist before the first run. */
export function useTxnControls(tabId: string, connectionId: ConnectionId | null) {
  const session = useConsoles((s) => s.byTab[tabId]?.session ?? null)
  const ensureSession = useConsoles((s) => s.ensureSession)
  const sessionId = session?.sessionId ?? null
  const txn = useTxn((s) => (sessionId ? s.bySession[sessionId] : undefined))
  useEffect(() => {
    if (sessionId) getApi().work.txnStatus(sessionId).then((st) => useTxn.getState().set(sessionId, st), () => undefined) // no status is the same as no transaction
  }, [sessionId])
  const call = async (op: 'setManual' | 'begin' | 'commit' | 'rollback', manual = true) => {
    if (!connectionId) return
    const s = session ?? await ensureSession(tabId, connectionId)
    await txnCall(op, s.sessionId, manual)
  }
  return { txn, call, manual: txn?.manual === true, open: txn?.open === true }
}
