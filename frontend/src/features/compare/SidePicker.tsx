import { useEffect, useId } from 'react'
import type { ConnectionSummary } from '../../api/types'
import type { SideDraft } from './model'
import type { SideMeta } from './useSideMeta'

export type SidePickerProps = {
  readonly label: string
  readonly draft: SideDraft
  readonly meta: SideMeta
  readonly connections: readonly ConnectionSummary[]
  readonly onChange: (d: SideDraft) => void
}

export function SidePicker({ label, draft, meta, connections, onChange }: SidePickerProps) {
  const uid = useId()
  const ready = meta.kind === 'ready' ? meta : null
  const database = draft.database || ready?.defaultCatalog || ''

  // Fill in the defaults once the lists are known, and move off a schema that the chosen database does not have.
  useEffect(() => {
    if (!ready || ready.schemasOf !== database) return
    let schema = draft.schema
    if (ready.schemas.length === 0) schema = ''
    else if (!ready.schemas.includes(schema)) schema = [ready.session.schema, 'public'].find((n) => n !== '' && ready.schemas.includes(n)) ?? ready.schemas[0] ?? ''
    if (database !== draft.database || schema !== draft.schema) onChange({ ...draft, database, schema })
  }, [ready, database, draft, onChange])

  const selected = connections.find((c) => c.id === draft.connectionId)
  return (
    <fieldset className="cmp-side">
      <legend>{label}</legend>
      <div className="field">
        <label htmlFor={`${uid}-conn`}>{label} connection</label>
        <select id={`${uid}-conn`} className="input" value={draft.connectionId} onChange={(e) => { const c = connections.find((x) => x.id === e.target.value); onChange({ connectionId: c ? c.id : '', database: '', schema: '' }) }}>
          <option value="">Choose a connection…</option>
          {connections.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </select>
      </div>
      <div className="field">
        <label htmlFor={`${uid}-db`}>{label} database</label>
        <select id={`${uid}-db`} className="input" disabled={!ready || ready.catalogs.length <= 1} value={database} onChange={(e) => onChange({ ...draft, database: e.target.value, schema: '' })}>
          {!ready && <option value="">{meta.kind === 'loading' ? 'Loading…' : '—'}</option>}
          {ready?.catalogs.map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
      </div>
      {(!ready || ready.schemas.length > 0) && (
        <div className="field">
          <label htmlFor={`${uid}-schema`}>{label} schema</label>
          <select id={`${uid}-schema`} className="input" disabled={!ready || ready.schemas.length <= 1} value={draft.schema} onChange={(e) => onChange({ ...draft, schema: e.target.value })}>
            {!ready || ready.schemasOf !== database ? <option value={draft.schema}>{draft.schema || (meta.kind === 'loading' ? 'Loading…' : '—')}</option> : ready.schemas.map((s) => <option key={s} value={s}>{s}</option>)}
          </select>
        </div>
      )}
      {selected && <span className={`badge ${selected.environment}`} title="Environment of this connection">{selected.environment}{selected.mode === 'read-only' ? ' · read-only' : ''}</span>}
      {meta.kind === 'error' && <span className="field-error" role="alert">{meta.message}</span>}
    </fieldset>
  )
}
