import { ExternalLink, RefreshCw } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { ForeignKeyInfo, TableInfo } from '../../api/nav'
import { isCoreError, errorMessage, type CoreError, type ObjectRef } from '../../api/types'
import type { ViewProps } from '../../app/registry'
import { ErrorState, Skeleton } from '../../components/States'
import { formatBytes } from '../../lib/format'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { DdlSource } from './DdlView'
import { openDetail, openObject, refFromParams } from './explorerActions'
import { useSession } from './useSession'

const TABS = ['Columns', 'Indexes', 'Foreign keys', 'Constraints', 'DDL', 'Info'] as const
type Section = (typeof TABS)[number]
type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: CoreError | { readonly message: string; readonly hint?: string } } | { readonly kind: 'ready'; readonly info: TableInfo }

const yes = (b: boolean | undefined): string => (b ? 'yes' : 'no')
const number = (n: number | undefined): string => (n === undefined ? '—' : n.toLocaleString('en-US'))
const size = (n: number | undefined): string => (n === undefined ? '—' : formatBytes(n))

/** Everything the catalog knows about a table or view: columns with comments, indexes, foreign keys that link to the other table, constraints, DDL and size. */
export function TableDetailView({ tab }: ViewProps) {
  const reference = useMemo<ObjectRef>(() => refFromParams(tab.params), [tab.params])
  const [attempt, setAttempt] = useState(0)
  const session = useSession(tab.connectionId, attempt)
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [section, setSection] = useState<Section>('Columns')
  const conn = useConnections((s) => s.items.find((c) => c.id === tab.connectionId))
  const sessionId = session.kind === 'ready' ? session.sessionId : null
  useEffect(() => {
    if (session.kind === 'error') { setLoad({ kind: 'error', error: { message: 'Could not open the connection', hint: session.message } }); return }
    if (!sessionId) return
    let live = true
    setLoad({ kind: 'loading' })
    getApi().nav.getTableInfo(sessionId, reference).then((info) => { if (live) setLoad({ kind: 'ready', info }) }, (e: unknown) => { if (live) setLoad({ kind: 'error', error: isCoreError(e) ? e : { message: errorMessage(e) } }) })
    return () => { live = false }
  }, [sessionId, session.kind, reference, attempt])

  const onKey = (e: React.KeyboardEvent) => {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (step === 0) return
    const next = TABS[(TABS.indexOf(section) + step + TABS.length) % TABS.length]
    if (next) { e.preventDefault(); setSection(next); document.getElementById(`td-${tab.id}-${next}`)?.focus() }
  }
  const connectionId = tab.connectionId
  const toRef = (fk: ForeignKeyInfo): ObjectRef => ({ kind: 'table', schema: fk.refSchema, name: fk.refTable, ...(reference.catalog ? { catalog: reference.catalog } : {}) })
  return (
    <div className="view-pane">
      <div className="view-head">
        <h2 className="view-title">{[reference.catalog, reference.schema, reference.name].filter(Boolean).join('.')} <span className="muted">· {reference.kind.replace('_', ' ')}{conn ? ` on ${conn.name}` : ''}</span></h2>
        <span style={{ display: 'flex', gap: 4 }}>
          {connectionId && (reference.kind === 'table' || reference.kind === 'view' || reference.kind === 'materialized_view') && <button className="btn" onClick={() => openObject(connectionId, reference, true)}><ExternalLink size={14} aria-hidden /> Open data</button>}
          <button className="btn ghost icon" aria-label="Reload the details" title="Reload" onClick={() => setAttempt(attempt + 1)}><RefreshCw size={14} /></button>
        </span>
      </div>
      <div role="tablist" aria-label="Table details" className="dsubtabs" onKeyDown={onKey}>
        {TABS.map((t) => <button key={t} id={`td-${tab.id}-${t}`} role="tab" aria-selected={t === section} aria-controls={`tdp-${tab.id}`} tabIndex={t === section ? 0 : -1} className="dsubtab" onClick={() => setSection(t)}>{t}{load.kind === 'ready' ? countOf(t, load.info) : ''}</button>)}
      </div>
      <div id={`tdp-${tab.id}`} role="tabpanel" aria-labelledby={`td-${tab.id}-${section}`} className="view-body">
        {section === 'DDL' ? <DdlSource connectionId={connectionId} reference={reference} />
          : load.kind === 'loading' ? <Skeleton rows={6} />
          : load.kind === 'error' ? <ErrorState error={load.error} onRetry={() => setAttempt(attempt + 1)} />
          : <Body section={section} info={load.info} onFollow={(fk) => { if (connectionId) openDetail(connectionId, toRef(fk)) }} />}
      </div>
    </div>
  )
}

function countOf(t: Section, i: TableInfo): string {
  const n = t === 'Columns' ? i.columns.length : t === 'Indexes' ? i.indexes.length : t === 'Foreign keys' ? i.foreignKeys.length : t === 'Constraints' ? i.uniques.length + i.checks.length + (i.primaryKey.length > 0 ? 1 : 0) : -1
  return n >= 0 ? ` (${n})` : ''
}

function Empty({ text }: { text: string }) { return <p className="muted" style={{ padding: 12 }} role="status">{text}</p> }

function Body({ section, info, onFollow }: { section: Exclude<Section, 'DDL'>; info: TableInfo; onFollow: (fk: ForeignKeyInfo) => void }) {
  switch (section) {
    case 'Columns': return info.columns.length === 0 ? <Empty text="This object has no columns." /> : (
      <table className="detail-table" aria-label="Columns">
        <thead><tr><th scope="col">#</th><th scope="col">Name</th><th scope="col">Type</th><th scope="col">Null</th><th scope="col">Default</th><th scope="col">Comment</th></tr></thead>
        <tbody>{info.columns.map((c) => (
          <tr key={c.name}>
            <td className="muted">{c.position}</td>
            <td><strong>{c.name}</strong>{info.primaryKey.includes(c.name) && <span className="badge"> key</span>}</td>
            <td className="mono">{c.typeName}{c.autoIncrement ? ' · auto increment' : ''}{c.identity ? ` · identity ${c.identity}` : ''}{c.generated ? ` · generated ${c.generated.stored ? 'stored' : 'virtual'}: ${c.generated.expression}` : ''}</td>
            <td>{yes(c.nullable)}</td><td className="mono">{c.default ?? ''}</td><td>{c.comment ?? ''}</td>
          </tr>))}</tbody>
      </table>)
    case 'Indexes': return info.indexes.length === 0 ? <Empty text="No indexes." /> : (
      <table className="detail-table" aria-label="Indexes">
        <thead><tr><th scope="col">Name</th><th scope="col">Columns</th><th scope="col">Kind</th><th scope="col">Method</th><th scope="col">Where</th></tr></thead>
        <tbody>{info.indexes.map((x) => (
          <tr key={x.name}><td><strong>{x.name}</strong></td><td className="mono">{x.columns.join(', ')}{x.include.length > 0 ? ` (include ${x.include.join(', ')})` : ''}</td>
            <td>{x.primary ? 'primary key' : x.unique ? 'unique' : 'index'}</td><td>{x.method ?? ''}</td><td className="mono">{x.where ?? ''}</td></tr>))}</tbody>
      </table>)
    case 'Foreign keys': return info.foreignKeys.length === 0 ? <Empty text="No foreign keys." /> : (
      <table className="detail-table" aria-label="Foreign keys">
        <thead><tr><th scope="col">Name</th><th scope="col">Columns</th><th scope="col">References</th><th scope="col">On update</th><th scope="col">On delete</th></tr></thead>
        <tbody>{info.foreignKeys.map((fk) => (
          <tr key={fk.name}><td><strong>{fk.name}</strong></td><td className="mono">{fk.columns.join(', ')}</td>
            <td><button className="xlink" onClick={() => onFollow(fk)} aria-label={`Open table ${fk.refTable}`}>{fk.refSchema ? `${fk.refSchema}.` : ''}{fk.refTable}</button> <span className="mono muted">({fk.refColumns.join(', ')})</span></td>
            <td>{fk.onUpdate ?? ''}</td><td>{fk.onDelete ?? ''}{fk.deferrable ? ' · deferrable' : ''}</td></tr>))}</tbody>
      </table>)
    case 'Constraints': {
      const rows = [
        ...(info.primaryKey.length > 0 ? [{ name: 'Primary key', kind: 'primary key', text: info.primaryKey.join(', ') }] : []),
        ...info.uniques.map((u) => ({ name: u.name, kind: 'unique', text: u.columns.join(', ') })),
        ...info.checks.map((c) => ({ name: c.name, kind: 'check', text: c.expression })),
      ]
      return rows.length === 0 ? <Empty text="No constraints besides foreign keys." /> : (
        <table className="detail-table" aria-label="Constraints">
          <thead><tr><th scope="col">Name</th><th scope="col">Kind</th><th scope="col">Definition</th></tr></thead>
          <tbody>{rows.map((r) => <tr key={`${r.kind}:${r.name}`}><td><strong>{r.name}</strong></td><td>{r.kind}</td><td className="mono">{r.text}</td></tr>)}</tbody>
        </table>)
    }
    case 'Info': {
      const s = info.stats
      const rows: readonly (readonly [string, string])[] = [
        ['Row estimate', number(s?.rowEstimate)], ['Data size', size(s?.dataBytes)], ['Index size', size(s?.indexBytes)], ['Engine', info.engine ?? '—'], ['Charset', info.charset ?? '—'], ['Collation', info.collation ?? '—'],
        ['Owner', info.owner ?? '—'], ['Created', s?.created ?? '—'], ['Updated', s?.updated ?? '—'], ['Comment', info.comment ?? '—'],
      ]
      return <dl className="detail-info" aria-label="Info">{rows.map(([k, v]) => <div key={k} className="list-row"><dt className="muted" style={{ width: 130 }}>{k}</dt><dd style={{ margin: 0 }}>{v}</dd></div>)}</dl>
    }
  }
}
