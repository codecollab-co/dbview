// Server-side object search (SchemaService.SearchObjects) across the open connections, for the tree and the palette.
import { useEffect, useState } from 'react'
import type { SearchMatch } from '../../api/nav'
import { errorMessage, type ConnectionId } from '../../api/types'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useExplorer } from '../../state/explorer'
import { isSystemDatabase, nodeKey, reachesOtherDatabase } from './treeModel'

export type Hit = { readonly connectionId: ConnectionId; readonly connectionName: string; readonly match: SearchMatch }
export type SearchState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly hits: readonly Hit[]; readonly truncated: boolean; readonly failed: readonly string[] }

const PER_CALL = 30

/** Databases of a connection to search: its own, and on MySQL and MariaDB every one the tree has listed (one call each, system ones last-skipped). */
function catalogsOf(connectionId: ConnectionId, typeId: string): readonly (string | undefined)[] {
  if (!reachesOtherDatabase(typeId)) return [undefined]
  const list = useExplorer.getState().children[nodeKey('c', connectionId)]
  if (list?.state !== 'ready') return [undefined]
  const dbs = list.nodes.flatMap((n) => (n.kind === 'database' && !isSystemDatabase(n.catalog) ? [n.catalog] : []))
  return dbs.length > 0 ? dbs : [undefined]
}

export async function searchOpenConnections(text: string, signal: { cancelled: boolean }): Promise<SearchState> {
  const { items, sessions } = useConnections.getState()
  const open = items.filter((c) => sessions[c.id] !== undefined)
  const hits: Hit[] = []
  const failed: string[] = []
  let truncated = false
  await Promise.all(open.flatMap((c) => catalogsOf(c.id, c.typeId).map(async (catalog) => {
    const session = sessions[c.id]
    if (!session) return
    try {
      const r = await getApi().nav.searchObjects(session.sessionId, { text, columns: true, limit: PER_CALL, ...(catalog ? { catalog } : {}) })
      if (r.truncated) truncated = true
      for (const m of r.matches) hits.push({ connectionId: c.id, connectionName: c.name, match: m })
    } catch (e) { failed.push(`${c.name}: ${errorMessage(e)}`) }
  })))
  if (signal.cancelled) return { kind: 'loading' }
  return { kind: 'ready', hits, truncated, failed }
}

/** Debounced search; `null` text (too short) is idle. */
export function useServerSearch(text: string | null, delay = 300): SearchState {
  const [state, setState] = useState<SearchState>({ kind: 'idle' })
  useEffect(() => {
    if (text === null) { setState({ kind: 'idle' }); return }
    setState({ kind: 'loading' })
    const flag = { cancelled: false }
    const t = setTimeout(() => { void searchOpenConnections(text, flag).then((s) => { if (!flag.cancelled) setState(s) }) }, delay)
    return () => { flag.cancelled = true; clearTimeout(t) }
  }, [text, delay])
  return state
}
