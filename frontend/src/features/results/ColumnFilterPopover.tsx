import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { errorMessage } from '../../api/types'
import type { ColumnValues, Scalar } from '../../api/work'
import { getApi } from '../../state/api'

const nf = new Intl.NumberFormat('en-US')
/** A picked value as the list keeps it: NULL is its own entry. */
export type Picked = Scalar | null
const key = (v: Picked): string => (v === null ? '\u0000null' : `${typeof v}:${String(v)}`)

export type ColumnFilterPopoverProps = {
  readonly column: string
  /** Where the value list comes from: runs on the core's own read-only session (ColumnValues). */
  readonly request: { readonly connectionId: string; readonly database?: string; readonly schema?: string; readonly sql: string }
  readonly initial: readonly Picked[]
  readonly x: number
  readonly y: number
  readonly onApply: (picked: readonly Picked[]) => void
  readonly onClose: () => void
}

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly data: ColumnValues }

let seq = 0

/** The values of one column with how often each occurs, with a search box and check boxes; Apply adds them as a filter. */
export function ColumnFilterPopover({ column, request, initial, x, y, onApply, onClose }: ColumnFilterPopoverProps) {
  const [search, setSearch] = useState('')
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [picked, setPicked] = useState<ReadonlyMap<string, Picked>>(() => new Map(initial.map((v) => [key(v), v])))
  const ref = useRef<HTMLDivElement>(null)
  const title = useId()

  useEffect(() => {
    const id = `values-${Date.now().toString(36)}-${++seq}`
    let live = true
    // Typing waits a moment so every key does not start a query.
    const t = setTimeout(() => {
      getApi().work.columnValues({ ...request, column, valuesId: id, limit: 200, ...(search.trim() ? { search: search.trim() } : {}) }).then(
        (data) => { if (live) setLoad({ kind: 'ready', data }) },
        (e: unknown) => { if (live) setLoad({ kind: 'error', message: errorMessage(e) }) },
      )
    }, search === '' ? 0 : 250)
    return () => { live = false; clearTimeout(t); void getApi().work.cancelCount(id).catch(() => undefined) }
  }, [search, column, request])

  useEffect(() => {
    ref.current?.querySelector<HTMLElement>('input')?.focus()
    const away = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) onClose() }
    // The press that opened the list (on a header icon) is still travelling up to the window: listen from the next turn.
    const t = setTimeout(() => window.addEventListener('mousedown', away), 0)
    return () => { clearTimeout(t); window.removeEventListener('mousedown', away) }
  }, [onClose])

  const rows = useMemo(() => {
    if (load.kind !== 'ready') return []
    const out: { readonly value: Picked; readonly count: number }[] = load.data.values.map((v) => ({ value: v.value, count: v.count }))
    // NULL is listed first when there are NULLs (the search ignores them, so it only shows with an empty search).
    if (load.data.nullCount > 0 && search.trim() === '') out.unshift({ value: null, count: load.data.nullCount })
    return out
  }, [load, search])

  const toggle = (v: Picked) => setPicked((m) => { const n = new Map(m); if (n.has(key(v))) n.delete(key(v)); else n.set(key(v), v); return n })
  const allShown = rows.length > 0 && rows.every((r) => picked.has(key(r.value)))
  const toggleShown = () => setPicked((m) => { const n = new Map(m); for (const r of rows) { if (allShown) n.delete(key(r.value)); else n.set(key(r.value), r.value) } return n })

  const left = Math.min(x, window.innerWidth - 300)
  const top = Math.min(y, window.innerHeight - 400)
  return (
    <div ref={ref} className="cfv" role="dialog" aria-labelledby={title} style={{ left, top }}
      onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); onClose() } else if (e.key === 'Enter' && (e.target as HTMLElement).tagName === 'INPUT') { e.preventDefault(); onApply([...picked.values()]) } }}>
      <strong id={title} className="cfv-title">Filter {column}</strong>
      <input className="input" type="search" aria-label={`Search the values of ${column}`} placeholder="Search values" value={search} onChange={(e) => { setSearch(e.target.value); setLoad({ kind: 'loading' }) }} />
      <div className="cfv-list" role="group" aria-label="Values" aria-busy={load.kind === 'loading'}>
        {load.kind === 'loading' && <p className="muted cfv-note" role="status">Loading values…</p>}
        {load.kind === 'error' && <p className="bad cfv-note" role="alert">{load.message}</p>}
        {load.kind === 'ready' && rows.length === 0 && <p className="muted cfv-note" role="status">{search.trim() ? 'No value matches.' : 'No values.'}</p>}
        {rows.map((r) => (
          <label key={key(r.value)} className="cfv-row">
            <input type="checkbox" aria-label={`${r.value === null ? 'NULL' : String(r.value) === '' ? '(empty text)' : String(r.value)} (${nf.format(r.count)} rows)`} checked={picked.has(key(r.value))} onChange={() => toggle(r.value)} />
            <span className={r.value === null ? 'muted cfv-val' : 'cfv-val'} title={r.value === null ? undefined : String(r.value)}>{r.value === null ? 'NULL' : String(r.value) === '' ? '(empty text)' : String(r.value)}</span>
            <span className="muted cfv-count">{nf.format(r.count)}</span>
          </label>
        ))}
        {load.kind === 'ready' && load.data.hasMore && <p className="muted cfv-note">The {nf.format(load.data.limit)} most common values are shown. Search to narrow the list.</p>}
      </div>
      <div className="cfv-actions">
        <button className="btn ghost" disabled={rows.length === 0} onClick={toggleShown}>{allShown ? 'Clear shown' : 'Select shown'}</button>
        <span style={{ flex: 1 }} />
        {initial.length > 0 && <button className="btn ghost" onClick={() => onApply([])}>Remove filter</button>}
        <button className="btn" onClick={onClose}>Cancel</button>
        <button className="btn primary" disabled={picked.size === 0} onClick={() => onApply([...picked.values()])}>Apply{picked.size > 0 ? ` (${picked.size})` : ''}</button>
      </div>
    </div>
  )
}
