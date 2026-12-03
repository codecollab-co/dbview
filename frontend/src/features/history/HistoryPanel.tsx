import { Search } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { HistoryKind, HistoryRow, HistoryStatus } from '../../api/nav'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { formatDuration } from '../../lib/format'
import { useConnections } from '../../state/connections'
import { useConsoles } from '../../state/consoles'
import { NO_FILTERS, useHistory, type Since } from '../../state/history'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'

const STATUS_TEXT: Readonly<Record<HistoryStatus, string>> = { ok: 'Done', failed: 'Failed', cancelled: 'Cancelled', blocked: 'Blocked' }
const STATUS_TONE: Readonly<Record<HistoryStatus, string>> = { ok: 'var(--ok)', failed: 'var(--danger)', cancelled: 'var(--muted)', blocked: 'var(--warn)' }
const KIND_TEXT: Readonly<Record<HistoryKind, string>> = { query: 'Queries', admin: 'Schema changes', task: 'Tasks', agent: 'AI assistant' }

function timeText(at: string, now: Date = new Date()): string {
  const d = new Date(at)
  if (Number.isNaN(d.getTime())) return at
  const sameDay = d.toDateString() === now.toDateString()
  return sameDay ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : d.toLocaleDateString([], { day: 'numeric', month: 'short' })
}

/** Everything that ran: search, filter by status, kind, time and connection, re-run, copy, open in a console. */
export function HistorySidebar() {
  const { filters, rows, status, next, more, setFilters, load, loadMore } = useHistory()
  const conns = useConnections((s) => s.items)
  const ws = useWorkspace()
  const toast = useUi((s) => s.toast)
  const [menu, setMenu] = useState<{ x: number; y: number; row: HistoryRow } | null>(null)
  const [q, setQ] = useState(filters.search)
  const first = useRef(true)
  useEffect(() => { void load() }, [load])
  // A statement that runs while the panel is open adds a row: read the list again, a little later and not on every streamed row.
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | undefined
    const off = useConsoles.subscribe(() => { clearTimeout(t); t = setTimeout(() => void load(), 500) })
    return () => { off(); clearTimeout(t) }
  }, [load])
  useEffect(() => {
    if (first.current) { first.current = false; return }
    const t = setTimeout(() => setFilters({ search: q }), 250)
    return () => clearTimeout(t)
  }, [q, setFilters])

  const target = (r: HistoryRow) => conns.find((c) => c.id === r.connectionId)?.id ?? null
  const openIn = (r: HistoryRow) => { ws.newConsole(target(r), r.sql) }
  const rerun = (r: HistoryRow) => {
    const id = target(r)
    if (!id) { toast(`${r.connectionName || 'The connection'} no longer exists, so the statement cannot run.`, 'danger'); return }
    const tab = ws.newConsole(id, r.sql)
    void useConsoles.getState().run(tab, id, r.sql)
  }
  /** Appends the statement to the console in front (a blank line between), and focuses nothing else: the person keeps typing there. */
  const insert = (r: HistoryRow) => {
    const tab = ws.tabs.find((t) => t.id === ws.activeId)
    if (tab?.kind !== 'console') { openIn(r); return }
    ws.setSql(tab.id, tab.sql.trim() === '' ? r.sql : `${tab.sql.replace(/\s+$/, '')}\n\n${r.sql}`)
  }
  const copy = (r: HistoryRow) => { void navigator.clipboard.writeText(r.sql).then(() => toast('Copied the SQL'), () => toast('Could not copy', 'danger')) }
  const itemsFor = (r: HistoryRow): readonly MenuItem[] => [
    { kind: 'item', label: 'Open in a new console', onSelect: () => openIn(r) },
    { kind: 'item', label: 'Insert into the console in front', disabled: ws.tabs.find((t) => t.id === ws.activeId)?.kind === 'console' ? undefined : 'No console is open.', onSelect: () => insert(r) },
    { kind: 'item', label: 'Run again', onSelect: () => rerun(r), ...(r.kind === 'query' || r.kind === 'admin' ? {} : { disabled: 'Only statements can be run again.' }) },
    { kind: 'item', label: 'Copy SQL', onSelect: () => copy(r) },
  ]
  const filtered = filters.status !== '' || filters.kind !== '' || filters.since !== 'any' || filters.search !== '' || filters.connectionId !== ''

  let body: React.ReactNode
  if (status.kind === 'loading' && rows.length === 0) body = <Skeleton />
  else if (status.kind === 'error') body = <ErrorState error={{ message: 'Could not load history', hint: status.message }} onRetry={() => void load()} />
  else if (rows.length === 0) body = filtered
    ? <EmptyState title="Nothing matches" hint="Try other filters." action={{ label: 'Clear filters', onClick: () => { setQ(''); setFilters(NO_FILTERS) } }} />
    : <EmptyState title="Nothing has run yet" hint="Statements you run show up here." />
  else body = (
    <ul className="hist-list" aria-label="History">
      {rows.map((r) => (
        <li key={r.id} className="hist-row" data-testid="hist-row" data-status={r.status}>
          <button className="hist-open" onClick={() => openIn(r)} onContextMenu={(e) => { e.preventDefault(); setMenu({ x: e.clientX, y: e.clientY, row: r }) }}
            onKeyDown={(e) => { if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) { e.preventDefault(); const b = e.currentTarget.getBoundingClientRect(); setMenu({ x: b.left, y: b.bottom, row: r }) } }} title={r.errorMessage ? `${r.sql}\n\n${r.errorMessage}` : r.sql}>
            <span className="hist-sql mono">{r.sql.replace(/\s+/g, ' ').trim()}</span>
            <span className="hist-meta">
              <span style={{ color: STATUS_TONE[r.status] }} data-testid="hist-status">{STATUS_TEXT[r.status]}</span>
              <span className="muted">{r.connectionName} · {formatDuration(r.durationMs)}{r.rows !== undefined ? ` · ${r.rows.toLocaleString('en-US')} rows` : ''} · {timeText(r.at)}</span>
            </span>
          </button>
        </li>
      ))}
    </ul>
  )
  return (
    <>
      <div className="explorer-head"><h2 style={{ fontSize: 13 }} id="hist-title">History</h2></div>
      <div className="explorer-search panel-filters">
        <label className="sr-only" htmlFor="hist-search">Search history</label>
        <div style={{ position: 'relative' }}>
          <Search size={14} aria-hidden style={{ position: 'absolute', left: 8, top: 7, color: 'var(--muted)' }} />
          <input id="hist-search" className="input" style={{ paddingLeft: 28 }} placeholder="Search SQL…" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
        <div className="filter-row">
          <label className="sr-only" htmlFor="hist-status">Status</label>
          <select id="hist-status" className="input" value={filters.status} onChange={(e) => setFilters({ status: e.target.value === '' ? '' : (e.target.value as HistoryStatus) })}>
            <option value="">Any status</option>{(Object.keys(STATUS_TEXT) as HistoryStatus[]).map((s) => <option key={s} value={s}>{STATUS_TEXT[s]}</option>)}
          </select>
          <label className="sr-only" htmlFor="hist-kind">Kind</label>
          <select id="hist-kind" className="input" value={filters.kind} onChange={(e) => setFilters({ kind: e.target.value === '' ? '' : (e.target.value as HistoryKind) })}>
            <option value="">Any kind</option>{(Object.keys(KIND_TEXT) as HistoryKind[]).map((k) => <option key={k} value={k}>{KIND_TEXT[k]}</option>)}
          </select>
        </div>
        <div className="filter-row">
          <label className="sr-only" htmlFor="hist-since">When</label>
          <select id="hist-since" className="input" value={filters.since} onChange={(e) => setFilters({ since: e.target.value as Since })}>
            <option value="any">Any time</option><option value="hour">Last hour</option><option value="today">Today</option><option value="week">Last 7 days</option>
          </select>
          <label className="sr-only" htmlFor="hist-conn">Connection</label>
          <select id="hist-conn" className="input" value={filters.connectionId} onChange={(e) => setFilters({ connectionId: e.target.value })}>
            <option value="">Any connection</option>{conns.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </div>
      </div>
      <div className="panel-body" aria-labelledby="hist-title">
        {body}
        {next && status.kind === 'ready' && <div style={{ padding: 8 }}><button className="btn" disabled={more} onClick={() => void loadMore()}>{more ? 'Loading…' : 'Load more'}</button></div>}
      </div>
      {menu && <ContextMenu x={menu.x} y={menu.y} label="History actions" items={itemsFor(menu.row)} onClose={() => setMenu(null)} />}
    </>
  )
}
