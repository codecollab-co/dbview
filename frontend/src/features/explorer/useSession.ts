import { useEffect, useState } from 'react'
import { errorMessage, type ConnectionId, type SessionId } from '../../api/types'
import { useConnections } from '../../state/connections'

export type SessionState =
  | { readonly kind: 'loading' }
  | { readonly kind: 'error'; readonly message: string }
  | { readonly kind: 'ready'; readonly sessionId: SessionId }

/** The metadata session of a connection, opening the connection when the tab was restored while it was closed. */
export function useSession(connectionId: ConnectionId | null, attempt = 0): SessionState {
  const existing = useConnections((s) => (connectionId ? s.sessions[connectionId] : undefined))
  const [state, setState] = useState<SessionState>(existing ? { kind: 'ready', sessionId: existing.sessionId } : { kind: 'loading' })
  useEffect(() => {
    if (!connectionId) { setState({ kind: 'error', message: 'This tab has no connection.' }); return }
    if (existing) { setState({ kind: 'ready', sessionId: existing.sessionId }); return }
    let live = true
    setState({ kind: 'loading' })
    void useConnections.getState().open(connectionId).then((s) => {
      if (!live) return
      setState(s ? { kind: 'ready', sessionId: s.sessionId } : { kind: 'error', message: useConnections.getState().openError[connectionId] || errorMessage(new Error('Could not open the connection')) })
    })
    return () => { live = false }
  }, [connectionId, existing, attempt])
  return state
}
