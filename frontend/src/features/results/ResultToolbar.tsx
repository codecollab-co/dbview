import { useState } from 'react'
import { BarChart3, ChevronDown, ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight, Download, Eye, MoreHorizontal, Plus, RefreshCw, Send, Square, Trash2, Undo2 } from 'lucide-react'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { totalLabel } from '../../lib/format'
import type { ResultModel } from './resultModel'

/** Page sizes of the list; the core accepts 1 to 10 000 rows a page. */
const PAGE_SIZES = [10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000] as const

type Anchor = { readonly x: number; readonly y: number }
const below = (e: React.MouseEvent): Anchor => { const b = e.currentTarget.getBoundingClientRect(); return { x: b.left, y: b.bottom } }

export type EditActions = {
  /** Editing is possible on this result (it has finished and has rows). */
  readonly available: boolean
  /** Why editing is off (read-only connection, not one table); shown as the tooltip. */
  readonly unavailable: string | undefined
  readonly busy: boolean
  readonly pending: number
  readonly canDelete: boolean
  readonly onAdd: () => void
  readonly onDelete: () => void
  readonly onRevert: () => void
  readonly onPreview: () => void
  readonly onSubmit: () => void
}

export type ResultToolbarProps = {
  readonly model: ResultModel
  readonly blocked: string | null
  readonly defaultSize: number
  readonly onPage: (page: number) => void
  readonly onLast: () => void
  readonly onSize: (n: number) => void
  readonly onSetDefault: (n: number) => void
  readonly onRefresh: () => void
  readonly refreshOff: boolean
  readonly edit: EditActions
  readonly chartOff: boolean
  readonly onChart: () => void
  readonly exportOff: string | undefined
  readonly exportItems: () => readonly MenuItem[]
  readonly moreItems: () => readonly MenuItem[]
}

/** The one toolbar row of a result: pages, size, total, refresh, row editing, chart, Export and a menu for the rest. */
export function ResultToolbar(p: ResultToolbarProps) {
  const { model, blocked } = p
  const [menu, setMenu] = useState<(Anchor & { label: string; items: readonly MenuItem[] }) | null>(null)
  const [pageText, setPageText] = useState(String(model.page))
  const [seenPage, setSeenPage] = useState(model.page)
  if (seenPage !== model.page) { setSeenPage(model.page); setPageText(String(model.page)) }
  const paged = model.mode === 'paged'
  const last = model.lastPage
  const first = model.page <= 1
  const atEnd = last !== null ? model.page >= last : !model.hasMore
  const off = blocked ?? undefined
  const sizes = PAGE_SIZES.includes(model.pageSize as (typeof PAGE_SIZES)[number]) ? PAGE_SIZES : [...PAGE_SIZES, model.pageSize].sort((a, b) => a - b)
  const sizeItems = (): MenuItem[] => [
    ...sizes.map((n): MenuItem => ({ kind: 'item', label: `${n.toLocaleString('en-US')} rows`, checked: n === model.pageSize, onSelect: () => p.onSize(n) })),
    { kind: 'separator' },
    { kind: 'item', label: `Set ${model.pageSize.toLocaleString('en-US')} as the default`, disabled: model.pageSize === p.defaultSize ? 'This is already the default.' : undefined, onSelect: () => p.onSetDefault(model.pageSize) },
  ]
  const e = p.edit
  const editOff = e.available ? undefined : (e.unavailable ?? 'Available once the rows have loaded.')
  const goPage = () => { const n = Number.parseInt(pageText, 10); if (n >= 1) p.onPage(last === null ? n : Math.min(n, last)); else setPageText(String(model.page)) }

  const count = model.count
  const known = count.kind === 'done' ? { n: count.result.count, precision: count.result.precision } : model.exactTotal !== null ? { n: model.exactTotal, precision: 'exact' as const } : null

  return (
    <div className="rbar rtool" role="toolbar" aria-label="Result tools">
      {paged && (
        <div className="pager" role="group" aria-label="Pages" title={off}>
          <button className="btn ghost icon" aria-label="First page" disabled={first || !!blocked} onClick={() => p.onPage(1)}><ChevronsLeft size={16} aria-hidden /></button>
          <button className="btn ghost icon" aria-label="Previous page" disabled={first || !!blocked} onClick={() => p.onPage(model.page - 1)}><ChevronLeft size={16} aria-hidden /></button>
          <input className="input pager-page" aria-label="Page number" inputMode="numeric" value={pageText} disabled={!!blocked} onChange={(ev) => setPageText(ev.target.value.replace(/\D/g, ''))}
            onKeyDown={(ev) => { if (ev.key === 'Enter') { ev.preventDefault(); goPage() } }} onBlur={() => setPageText(String(model.page))} />
          <button className="btn ghost icon" aria-label="Next page" disabled={atEnd || !model.finished || !!blocked} onClick={() => p.onPage(model.page + 1)}><ChevronRight size={16} aria-hidden /></button>
          <button className="btn ghost icon" aria-label="Last page" disabled={(last !== null && model.page >= last) || !model.finished || !!blocked} onClick={p.onLast}><ChevronsRight size={16} aria-hidden /></button>
          <button className="btn ghost" aria-haspopup="menu" aria-label="Rows per page" disabled={!!blocked} onClick={(ev) => setMenu({ ...below(ev), label: 'Rows per page', items: sizeItems() })}>
            <span data-testid="page-size">{model.pageSize.toLocaleString('en-US')}</span> <ChevronDown size={12} aria-hidden />
          </button>
          {count.kind === 'running'
            ? <span role="status" data-testid="count-total">Total: counting… <button className="btn ghost icon" aria-label="Stop counting" onClick={() => void model.cancelCount()}><Square size={12} aria-hidden /></button></span>
            : known
              ? <button className="btn ghost total" data-testid="count-total" aria-label={known.precision === 'exact' ? totalLabel(known.n, 'exact') : `${totalLabel(known.n, known.precision)}. Click for the exact count.`}
                  title={known.precision === 'exact' ? `Counted${count.kind === 'done' ? ` in ${count.result.durationMs} ms` : ''}` : known.precision === 'estimate' ? 'An estimate from the database. Click to count the rows.' : 'At least this many. Click to count the rows.'}
                  onClick={() => { if (known.precision !== 'exact') void model.countRows('exact') }}>{totalLabel(known.n, known.precision)}</button>
              : <button className="btn ghost total" data-testid="count-total" title={count.kind === 'failed' ? count.message : 'Click to count the rows.'} onClick={() => void model.countRows('exact')}>{count.kind === 'failed' ? 'Total: ? (retry)' : 'Total: …'}</button>}
        </div>
      )}
      <span className="rtool-sep" aria-hidden />
      <button className="btn ghost icon" aria-label="Refresh" title={off ?? 'Refresh'} disabled={p.refreshOff} onClick={p.onRefresh}><RefreshCw size={15} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="Add row" title={editOff ?? 'Add a row'} disabled={!e.available || e.busy} onClick={e.onAdd}><Plus size={16} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="Delete rows" title={editOff ?? (e.canDelete ? 'Delete the selected rows' : 'Select rows to delete')} disabled={!e.available || e.busy || !e.canDelete} onClick={e.onDelete}><Trash2 size={15} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="Revert changes" title={e.pending > 0 ? 'Throw away the pending changes' : 'No pending changes'} disabled={e.pending === 0 || e.busy} onClick={e.onRevert}><Undo2 size={15} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="Preview changes" title={e.pending > 0 ? 'Show the SQL of the pending changes' : 'No pending changes'} disabled={e.pending === 0 || e.busy} onClick={e.onPreview}><Eye size={15} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="Submit changes" title={e.pending > 0 ? `Write ${e.pending} change${e.pending === 1 ? '' : 's'}` : 'No pending changes'} disabled={e.pending === 0 || e.busy} onClick={e.onSubmit}><Send size={15} aria-hidden /></button>
      {e.pending > 0 && <span className="muted" role="status" data-testid="pending-count">{e.pending} pending</span>}
      <button className="btn ghost icon" aria-label="Chart" title="Create a chart from this result" disabled={p.chartOff} onClick={p.onChart}><BarChart3 size={15} aria-hidden /></button>
      <button className="btn ghost icon" aria-label="More" aria-haspopup="menu" title="Columns, copy, row detail, view as table" onClick={(ev) => setMenu({ ...below(ev), label: 'More result actions', items: p.moreItems() })}><MoreHorizontal size={16} aria-hidden /></button>
      <span style={{ flex: 1 }} />
      <button className="btn ghost" aria-haspopup="menu" disabled={p.exportOff !== undefined} title={p.exportOff} onClick={(ev) => setMenu({ ...below(ev), label: 'Export', items: p.exportItems() })}><Download size={14} aria-hidden /> Export <ChevronDown size={12} aria-hidden /></button>
      {menu && <ContextMenu x={menu.x} y={menu.y} label={menu.label} items={menu.items} onClose={() => setMenu(null)} />}
    </div>
  )
}
