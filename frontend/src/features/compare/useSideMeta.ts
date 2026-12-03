import { useEffect, useState } from 'react'
import { errorMessage, type SessionInfo } from '../../api/types'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import type { SessionDefaults, SideDraft } from './model'

/** What the pickers know about the connection of a side: its session and the databases and schemas to choose from. */
export type SideMeta =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'error'; readonly message: string }
  | { readonly kind: 'ready'; readonly session: SessionInfo; /** The database the connection opens: what the core uses when a side names none. */ readonly defaultCatalog: string; readonly catalogs: readonly string[]; readonly schemas: readonly string[]; /** The database `schemas` belong to. */ readonly schemasOf: string | null }

export const defaultsOf = (m: SideMeta): SessionDefaults | null => (m.kind === 'ready' ? { catalog: m.defaultCatalog, schema: m.session.schema } : null)

/** Opens the connection session if needed (like the explorer) and lists databases, then the schemas of the chosen database. */
export function useSideMeta(draft: SideDraft): SideMeta {
  // The state is tagged with the connection it describes, so a change of connection shows `loading` at once without a setState in an effect.
  const [state, setState] = useState<{ readonly id: string; readonly meta: SideMeta }>({ id: '', meta: { kind: 'idle' } })
  const id = draft.connectionId
  const database = draft.database
  const meta: SideMeta = id === '' ? { kind: 'idle' } : state.id === id ? state.meta : { kind: 'loading' }

  useEffect(() => {
    if (id === '') return
    let alive = true
    const set = (m: SideMeta): void => { if (alive) setState({ id, meta: m }) }
    const load = async (): Promise<void> => {
      const session = await useConnections.getState().open(id, () => { void load() })
      if (!session) { set({ kind: 'error', message: useConnections.getState().openError[id] || 'The connection could not be opened.' }); return }
      try {
        const catalogs = await getApi().nav.listCatalogs(session.sessionId)
        // The open call may not say which database it is bound to (PostgreSQL); then it is the one saved in the connection.
        const own = useConnections.getState().items.find((x) => x.id === id)?.database ?? ''
        const defaultCatalog = [session.catalog, own].find((n) => n !== '' && catalogs.includes(n)) ?? catalogs[0] ?? ''
        set({ kind: 'ready', session, defaultCatalog, catalogs, schemas: [], schemasOf: null })
      } catch (e) {
        set({ kind: 'error', message: errorMessage(e) })
      }
    }
    void load()
    return () => { alive = false }
  }, [id])

  const sessionId = meta.kind === 'ready' ? meta.session.sessionId : null
  const catalog = meta.kind === 'ready' ? (database || meta.defaultCatalog) : ''
  useEffect(() => {
    if (sessionId === null) return
    let alive = true
    getApi().nav.listCatalogSchemas(sessionId, catalog)
      .then((items) => items.filter((s) => !s.system).map((s) => s.name), () => [] as string[])
      .then((schemas) => { if (alive) setState((st) => (st.id === id && st.meta.kind === 'ready' ? { id, meta: { ...st.meta, schemas, schemasOf: catalog } } : st)) })
    return () => { alive = false }
  }, [sessionId, catalog, id])

  return meta
}
