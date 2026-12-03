// Table comments for the tree rows. The core has no bulk call, so a comment is read with the table's details when its row first
// shows (rows are virtualised: only the visible ones ask), a few at a time. An empty string means "no comment" (or it could not be read).
import { create } from 'zustand'
import type { ConnectionId, ObjectRef } from '../../api/types'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'

type State = { readonly byKey: Readonly<Record<string, string>> }
export const useComments = create<State>(() => ({ byKey: {} }))

const MAX_PARALLEL = 3
const queue: (() => Promise<void>)[] = []
const asked = new Set<string>()
let running = 0

const pump = () => {
  while (running < MAX_PARALLEL) {
    const job = queue.shift()
    if (!job) return
    running++
    void job().finally(() => { running--; pump() })
  }
}

/** Reads the comment of a table once; later calls for the same row do nothing until `clearComments`. */
export function requestComment(key: string, connectionId: ConnectionId, ref: ObjectRef): void {
  if (asked.has(key)) return
  asked.add(key)
  queue.push(async () => {
    let text = ''
    try {
      const session = useConnections.getState().sessions[connectionId]
      if (session) text = (await getApi().nav.getTableInfo(session.sessionId, ref)).comment?.trim() ?? ''
    } catch { /* a table that cannot be described just has no comment line */ }
    useComments.setState((s) => ({ byKey: { ...s.byKey, [key]: text } }))
  })
  pump()
}

/** Forgets what was read for one connection (Refresh), so the next look asks again. */
export function clearComments(connectionId: string): void {
  const mine = (k: string) => k.split('|')[1] === connectionId
  for (const k of [...asked]) if (mine(k)) asked.delete(k)
  useComments.setState((s) => ({ byKey: Object.fromEntries(Object.entries(s.byKey).filter(([k]) => !mine(k))) }))
}
