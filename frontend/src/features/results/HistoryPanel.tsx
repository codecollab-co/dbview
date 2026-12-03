import { useEffect, useState } from 'react'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { errorMessage, type HistoryItem } from '../../api/types'
import { formatDuration, historyStatus } from '../../lib/format'
import { getApi } from '../../state/api'

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly items: readonly HistoryItem[] }

export function HistoryPanel({ onUse, refreshKey }: { onUse: (sql: string) => void; refreshKey: number }) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [q, setQ] = useState('')
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let live = true
    getApi().listHistory().then((items) => { if (live) setLoad({ kind: 'ready', items }) }, (e: unknown) => { if (live) setLoad({ kind: 'error', message: errorMessage(e) }) })
    return () => { live = false }
  }, [refreshKey, attempt])

  if (load.kind === 'loading') return <Skeleton />
  if (load.kind === 'error') return <ErrorState error={{ message: 'Could not load history', hint: load.message }} onRetry={() => { setLoad({ kind: 'loading' }); setAttempt(attempt + 1) }} />
  const items = load.items.filter((h) => h.sql.toLowerCase().includes(q.toLowerCase()))
  return (
    <div style={{ display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      <div style={{ padding: 8 }}>
        <label className="sr-only" htmlFor="hist-q">Search history</label>
        <input id="hist-q" className="input" placeholder="Search history…" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      {items.length === 0
        ? <EmptyState title={load.items.length === 0 ? 'Nothing has run yet' : 'No query matches'} hint={load.items.length === 0 ? 'Statements you run show up here.' : undefined} />
        : <ul style={{ listStyle: 'none', margin: 0, padding: 0, overflow: 'auto' }} aria-label="History">
          {items.map((h) => {
            const st = historyStatus(h.status)
            return (
            <li key={h.id} className="list-row">
              <span data-testid="history-status" data-tone={st.tone} style={{ color: `var(--${st.tone === 'muted' ? 'muted' : st.tone === 'ok' ? 'ok' : 'danger'})`, width: 72 }}>{st.label}</span>
              <span className="sql" title={h.sql}>{h.sql}</span>
              <span className="muted">{h.connectionName} · {formatDuration(h.durationMs)}</span>
              <button className="btn ghost" onClick={() => onUse(h.sql)}>Use in editor</button>
            </li>
            )
          })}
        </ul>}
    </div>
  )
}
