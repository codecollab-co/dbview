import { RefreshCw } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { TableInfo } from '../../api/nav'
import { errorMessage, type ObjectKind, type ObjectRef } from '../../api/types'
import { ddl, type ViewProps } from '../../app/registry'
import { ErrorState, EmptyState, Skeleton } from '../../components/States'
import { formatBytes } from '../../lib/format'
import { getApi } from '../../state/api'
import { openObject } from './explorerActions'
import { useSession } from './useSession'

/** Only this many rows get their details (comment, rows, size, engine); the core reads them one table at a time. */
export const DETAIL_LIMIT = 200
const PARALLEL = 3

export type Detail = Pick<TableInfo, 'comment' | 'engine' | 'stats'>
/** Pure: the objects whose name or comment contains the text, ignoring case. */
export function filterObjects(refs: readonly ObjectRef[], details: Readonly<Record<string, Detail | undefined>>, text: string): readonly ObjectRef[] {
  const q = text.trim().toLowerCase()
  if (q === '') return refs
  return refs.filter((r) => r.name.toLowerCase().includes(q) || (details[r.name]?.comment ?? '').toLowerCase().includes(q))
}

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly refs: readonly ObjectRef[] }

/** The list tab a double click on a Tables or Views folder opens: every object with its comment, row estimate, size and engine. */
export function ObjectListView({ tab }: ViewProps) {
  const [attempt, setAttempt] = useState(0)
  const session = useSession(tab.connectionId, attempt)
  const sessionId = session.kind === 'ready' ? session.sessionId : null
  const kind = (tab.params['kind'] ?? 'table') as ObjectKind
  const schema = tab.params['schema'] ?? ''
  const catalog = tab.params['catalog']
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [details, setDetails] = useState<Readonly<Record<string, Detail | undefined>>>({})
  const [text, setText] = useState('')
  useEffect(() => {
    if (session.kind === 'error') { setLoad({ kind: 'error', message: session.message }); return }
    if (!sessionId) return
    let live = true
    setLoad({ kind: 'loading' }); setDetails({})
    getApi().nav.listObjectsIn(sessionId, { ...(catalog ? { catalog } : {}), schema, kind }).then(async (list) => {
      if (!live) return
      const refs = [...list].sort((a, b) => a.name.localeCompare(b.name))
      setLoad({ kind: 'ready', refs })
      const todo = refs.slice(0, DETAIL_LIMIT)
      let next = 0
      const worker = async () => {
        for (let i = next++; i < todo.length && live; i = next++) {
          const ref = todo[i]
          if (!ref) return
          try {
            const info = await getApi().nav.getTableInfo(sessionId, ref)
            if (live) setDetails((d) => ({ ...d, [ref.name]: { comment: info.comment, engine: info.engine, stats: info.stats } }))
          } catch { if (live) setDetails((d) => ({ ...d, [ref.name]: {} })) } // a table that cannot be described keeps blank cells
        }
      }
      await Promise.all(Array.from({ length: PARALLEL }, worker))
    }, (e: unknown) => { if (live) setLoad({ kind: 'error', message: errorMessage(e) }) })
    return () => { live = false }
  }, [sessionId, session.kind, catalog, schema, kind, attempt])

  const shown = useMemo(() => (load.kind === 'ready' ? filterObjects(load.refs, details, text) : []), [load, details, text])
  const connectionId = tab.connectionId
  const label = kind === 'table' ? 'tables' : kind === 'view' ? 'views' : 'objects'
  return (
    <div className="view-pane" data-testid="object-list">
      <div className="view-head">
        <h2 style={{ margin: 0, fontSize: 14 }}>{schema || catalog || 'Objects'} · {label}</h2>
        <span className="spacer" />
        <label className="sr-only" htmlFor={`ol-${tab.id}`}>Filter {label}</label>
        <input id={`ol-${tab.id}`} className="input" placeholder={`Filter ${label} or comments…`} value={text} onChange={(e) => setText(e.target.value)} style={{ width: 260, minWidth: 80, flex: '0 1 260px' }} />
        <button className="btn ghost icon" aria-label="Reload the list" title="Reload" onClick={() => setAttempt(attempt + 1)}><RefreshCw size={14} /></button>
      </div>
      {load.kind === 'loading' && <Skeleton rows={6} />}
      {load.kind === 'error' && <ErrorState error={{ message: 'Could not list the objects', hint: load.message }} onRetry={() => setAttempt(attempt + 1)} />}
      {load.kind === 'ready' && (load.refs.length === 0
        ? <EmptyState title={`No ${label} here`} hint="Create one from the schema's menu." />
        : (
          <>
            <table className="sc-table" aria-label={`${label} of ${schema}`}>
              <thead><tr><th scope="col">Name</th><th scope="col">Comment</th><th scope="col" style={{ textAlign: 'right' }}>Rows</th><th scope="col" style={{ textAlign: 'right' }}>Size</th><th scope="col">Engine</th><th scope="col"><span className="sr-only">Actions</span></th></tr></thead>
              <tbody>
                {shown.map((r) => {
                  const d = details[r.name]
                  return (
                    <tr key={r.name} data-testid="object-row" data-name={r.name}>
                      <td><button className="btn ghost" onClick={() => connectionId && openObject(connectionId, r, true)}>{r.name}</button></td>
                      <td className="muted ol-comment">{d?.comment ?? ''}</td>
                      <td style={{ textAlign: 'right' }}>{d?.stats?.rowEstimate === undefined ? '' : d.stats.rowEstimate.toLocaleString('en-US')}</td>
                      <td style={{ textAlign: 'right' }}>{d?.stats?.dataBytes === undefined ? '' : formatBytes(d.stats.dataBytes)}</td>
                      <td className="muted">{d?.engine ?? ''}</td>
                      <td style={{ whiteSpace: 'nowrap', textAlign: 'right' }}>
                        <button className="btn ghost" aria-label={`Open ${r.name}`} onClick={() => connectionId && openObject(connectionId, r, true)}>Open</button>
                        {kind === 'table' && <button className="btn ghost" aria-label={`Design ${r.name}`} onClick={() => connectionId && ddl.openDesigner({ connectionId, ...(r.catalog ? { catalog: r.catalog } : {}), schema: r.schema, name: r.name })}>Design</button>}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
            {shown.length === 0 && <p className="muted pad">No {label} match “{text}”.</p>}
            {load.refs.length > DETAIL_LIMIT && <p className="muted pad" style={{ fontSize: 12 }}>Comments, rows and sizes are read for the first {DETAIL_LIMIT} of {load.refs.length}.</p>}
          </>
        ))}
    </div>
  )
}
