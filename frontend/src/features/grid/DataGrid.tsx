import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { Cell, ColumnInfo, Row } from '../../api/types'
import { cellText, gridText } from '../../lib/format'
import { formatCopy, type CopyFormat } from '../../lib/copyAs'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { onThemeChange, readTokens, type TokenSet } from '../../lib/tokens'
import {
  columnAt, columnOffsets, contentWidth, fitColumnWidth, focusOf, GUTTER_WIDTH, HEADER_HEIGHT, isNavKey, MIN_COL_WIDTH, move, resizeHandleAt,
  ROW_HEIGHT, scrollHeight, scrollTopFor, selectionRect, virtualTop, visibleRows, type Pos, type Rect, type Selection,
} from './gridModel'

export type DataGridProps = {
  label: string
  columns: readonly ColumnInfo[]
  rowCount: number
  /** Added to row numbers (paged results). */
  rowOffset?: number
  getRow: (i: number) => Row | undefined
  ensureRange: (from: number, count: number) => void
  isEdited?: (row: number, col: number) => boolean
  /** When set, Enter / F2 / double click edit the cell and call this with the new text. */
  onEditCell?: (row: number, col: number, text: string) => void
  /** Space (or double click when not editable) opens the cell viewer. */
  onOpenCell?: (row: number, col: number, cell: Cell) => void
  /** Bumps when rows or edits change, so the canvas redraws. */
  version: number
  /** Column the rows are sorted by, drawn as an arrow in the header. */
  sort?: { readonly col: number; readonly dir: 'asc' | 'desc' } | null
  /** The sort icon of a header, or a double click on it. */
  onSortColumn?: (col: number) => void
  onDrawMs?: (ms: number) => void
  /** The first `pinned` columns stay in place while the rest scroll sideways. */
  pinned?: number
  /** A row drawn as deleted (struck through) or as a new, not yet written row. */
  rowTone?: (row: number) => 'deleted' | 'inserted' | undefined
  /** The selected block and the cell with the focus, whenever they change. */
  onSelect?: (rect: Rect | null, focus: Pos | null) => void
  /** Items of the right-click menu on a cell; the menu is not shown when this is not set. */
  contextItems?: (ctx: { rect: Rect; focus: Pos }) => readonly MenuItem[]
  /** Right click on a column header (or the menu key while a column is selected). */
  onHeaderMenu?: (col: number, x: number, y: number) => void
  /** The funnel icon of a header: open the value list of that column below (x, y). With this set, headers draw a filter and a sort icon. */
  onFilterColumn?: (col: number, x: number, y: number) => void
  /** Columns (by index) that have a value filter on: their funnel is drawn in the accent colour. */
  filtered?: ReadonlySet<number>
  /** Moves the focus to a cell when `nonce` changes (search, "add row"). */
  jumpTo?: { readonly row: number; readonly col: number; readonly nonce: number } | null
}

/** Header icon strip, right-aligned: funnel then sort arrows. A header narrower than this keeps text only. */
const ICON_STRIP = 46
const FILTER_ICON_FROM = 46
const SORT_ICON_FROM = 26
const MIN_ICON_COL = ICON_STRIP + 32

const defaultWidth = (c: ColumnInfo): number => (c.kind === 'int' || c.kind === 'bool' ? 100 : c.kind === 'time' ? 190 : c.kind === 'decimal' || c.kind === 'float' ? 120 : 180)

/** The funnel (filled when a filter is on) and the up and down arrows (the active direction in the accent colour) at the right edge `right` of a header. */
function drawHeaderIcons(ctx: CanvasRenderingContext2D, right: number, cy: number, filtered: boolean, dir: 'asc' | 'desc' | null, tk: TokenSet): void {
  const fx = right - 36
  ctx.fillStyle = filtered ? tk.accent : tk.muted
  ctx.beginPath(); ctx.moveTo(fx - 5, cy - 4); ctx.lineTo(fx + 5, cy - 4); ctx.lineTo(fx + 1, cy + 0.5); ctx.lineTo(fx + 1, cy + 5); ctx.lineTo(fx - 1, cy + 3.5); ctx.lineTo(fx - 1, cy + 0.5); ctx.closePath(); ctx.fill()
  const sx = right - 15
  ctx.fillStyle = dir === 'asc' ? tk.accent : tk.muted; ctx.globalAlpha = dir === 'desc' ? 0.35 : 1
  ctx.beginPath(); ctx.moveTo(sx, cy - 5); ctx.lineTo(sx - 3.5, cy - 1); ctx.lineTo(sx + 3.5, cy - 1); ctx.closePath(); ctx.fill()
  ctx.fillStyle = dir === 'desc' ? tk.accent : tk.muted; ctx.globalAlpha = dir === 'asc' ? 0.35 : 1
  ctx.beginPath(); ctx.moveTo(sx - 3.5, cy + 1); ctx.lineTo(sx + 3.5, cy + 1); ctx.lineTo(sx, cy + 5); ctx.closePath(); ctx.fill()
  ctx.globalAlpha = 1
}

type EditBox = { row: number; col: number; left: number; top: number; width: number; value: string }
type Drag = { kind: 'resize'; col: number; startX: number; startW: number } | { kind: 'select' } | null

export function DataGrid(props: DataGridProps) {
  const { columns, rowCount, getRow, ensureRange, version } = props
  const scrollRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const tokens = useRef<TokenSet | null>(null)
  const [size, setSize] = useState({ w: 600, h: 300 })
  const [widths, setWidths] = useState<readonly number[]>(() => columns.map(defaultWidth))
  const [sel, setSel] = useState<Selection>({ kind: 'none' })
  const [edit, setEdit] = useState<EditBox | null>(null)
  const editClosed = useRef(false)
  const [announce, setAnnounce] = useState('')
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null)
  const cellId = useId()
  const drag = useRef<Drag>(null)
  const raf = useRef(0)
  const [fitted, setFitted] = useState(false)

  // A new result resets widths and selection; hiding, pinning or moving columns keeps the widths the person set.
  const colKey = columns.map((c) => c.name).join('\u0000')
  const [seenCols, setSeenCols] = useState(colKey)
  if (seenCols !== colKey) {
    const old = new Map(seenCols.split('\u0000').map((n, i) => [n, widths[i]] as const))
    const carried = columns.filter((c) => old.has(c.name)).length
    setSeenCols(colKey)
    setWidths(columns.map((c) => old.get(c.name) ?? defaultWidth(c)))
    setSel({ kind: 'none' }); setEdit(null)
    if (carried === 0) setFitted(false)
  }
  const pinnedN = Math.min(props.pinned ?? 0, columns.length)

  // Once the first rows have arrived, widen or narrow each column to its header and sampled values (a hand-resize later wins).
  if (!fitted && rowCount > 0) {
    const sample = Array.from({ length: Math.min(50, rowCount) }, (_, i) => getRow(i)).filter((r): r is Row => r !== undefined)
    if (sample.length > 0) {
      setFitted(true)
      setWidths(columns.map((c, i) => fitColumnWidth(c.name, sample.map((r) => { const cell = r[i]; return cell ? cellText(cell) : '' }), props.onFilterColumn ? ICON_STRIP : 0)))
    }
  }

  const offsets = useMemo(() => columnOffsets(widths), [widths])
  const pinnedW = widths.slice(0, pinnedN).reduce((a, b) => a + b, 0)
  const totalW = GUTTER_WIDTH + contentWidth(widths)
  const pageRows = Math.max(1, Math.floor((size.h - HEADER_HEIGHT) / ROW_HEIGHT) - 1)

  const draw = useCallback(() => {
    const canvas = canvasRef.current
    const scroller = scrollRef.current
    if (!canvas || !scroller) return
    const t0 = performance.now()
    tokens.current ??= readTokens()
    const tk = tokens.current
    const dpr = window.devicePixelRatio || 1
    const { w, h } = size
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) { canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr) }
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.fillStyle = tk.surface; ctx.fillRect(0, 0, w, h)
    const vTop = virtualTop(scroller.scrollTop, rowCount, h)
    const bodyH = h - HEADER_HEIGHT
    const { first, last, frac } = visibleRows(vTop, bodyH, rowCount)
    const sx = scroller.scrollLeft
    const rect = selectionRect(sel, rowCount, columns.length)
    const font = '12px ui-monospace, "SF Mono", Menlo, Consolas, monospace'
    ctx.font = font; ctx.textBaseline = 'middle'
    const rowY = (r: number) => HEADER_HEIGHT + (r - first) * ROW_HEIGHT - frac

    // body, clipped per column
    const leftBound = GUTTER_WIDTH + pinnedW
    const xOf = (c: number) => GUTTER_WIDTH + (offsets[c] ?? 0) - (c < pinnedN ? 0 : sx)
    const visCols: number[] = []
    for (const [c, w0] of widths.entries()) { const x = xOf(c); if (c < pinnedN ? true : x + w0 > leftBound && x < w) visCols.push(c) }
    visCols.sort((a, b) => Number(a < pinnedN) - Number(b < pinnedN)) // pinned columns are drawn last, over the scrolling ones
    for (const c of visCols) {
      const x = xOf(c)
      const cw = widths[c] ?? 0
      const clipLeft = c < pinnedN ? x : Math.max(x, leftBound)
      ctx.save(); ctx.beginPath(); ctx.rect(clipLeft, HEADER_HEIGHT, x + cw - clipLeft, bodyH); ctx.clip()
      if (c < pinnedN) { ctx.fillStyle = tk.surface; ctx.fillRect(x, HEADER_HEIGHT, cw, bodyH) }
      const numeric = columns[c]?.kind === 'int' || columns[c]?.kind === 'decimal' || columns[c]?.kind === 'float'
      for (let r = first; r <= last; r++) {
        const y = rowY(r)
        const inSel = rect !== null && r >= rect.r0 && r <= rect.r1 && c >= rect.c0 && c <= rect.c1
        if (inSel) { ctx.fillStyle = tk.accent; ctx.globalAlpha = 0.18; ctx.fillRect(x, y, cw, ROW_HEIGHT); ctx.globalAlpha = 1 }
        else if (r % 2 === 1) { ctx.fillStyle = tk.raised; ctx.globalAlpha = 0.35; ctx.fillRect(x, y, cw, ROW_HEIGHT); ctx.globalAlpha = 1 }
        const tone = props.rowTone?.(r)
        if (tone) { ctx.fillStyle = tone === 'deleted' ? tk.danger : tk.ok; ctx.globalAlpha = 0.18; ctx.fillRect(x, y, cw, ROW_HEIGHT); ctx.globalAlpha = 1 }
        if (props.isEdited?.(r, c)) { ctx.fillStyle = tk.warn; ctx.globalAlpha = 0.22; ctx.fillRect(x, y, cw, ROW_HEIGHT); ctx.globalAlpha = 1 }
        const row = getRow(r)
        const cell = row?.[c]
        if (!cell) { ctx.fillStyle = tk.border; ctx.fillRect(x + 8, y + 9, Math.min(cw - 16, 40 + ((r * 13 + c * 7) % 50)), 6); continue }
        const isNull = cell.kind === 'null'
        ctx.fillStyle = isNull ? tk.muted : tk.text
        const text = gridText(cell)
        if (numeric && !isNull) { ctx.textAlign = 'right'; ctx.fillText(text, x + cw - 8, y + ROW_HEIGHT / 2) } else { ctx.textAlign = 'left'; ctx.fillText(text, x + 8, y + ROW_HEIGHT / 2) }
        if (tone === 'deleted') { ctx.fillStyle = tk.danger; ctx.fillRect(x + 4, Math.round(y + ROW_HEIGHT / 2), cw - 8, 1) }
      }
      ctx.restore()
      ctx.strokeStyle = tk.border; ctx.beginPath(); ctx.moveTo(x + cw - 0.5, HEADER_HEIGHT); ctx.lineTo(x + cw - 0.5, h); ctx.stroke()
    }
    // horizontal lines
    ctx.strokeStyle = tk.border; ctx.globalAlpha = 0.5; ctx.beginPath()
    for (let r = first; r <= last + 1; r++) { const y = Math.round(rowY(r)) + 0.5; ctx.moveTo(GUTTER_WIDTH, y); ctx.lineTo(w, y) }
    ctx.stroke(); ctx.globalAlpha = 1
    if (pinnedN > 0) { ctx.strokeStyle = tk.muted; ctx.beginPath(); ctx.moveTo(leftBound - 0.5, 0); ctx.lineTo(leftBound - 0.5, h); ctx.stroke() }

    // focus ring
    const f = focusOf(sel)
    if (f && f.row >= first && f.row <= last && sel.kind === 'range') {
      const x = xOf(f.col)
      ctx.save(); ctx.beginPath(); ctx.rect(f.col < pinnedN ? GUTTER_WIDTH : leftBound, HEADER_HEIGHT, w - GUTTER_WIDTH, bodyH); ctx.clip()
      ctx.strokeStyle = tk.accent; ctx.lineWidth = 2; ctx.strokeRect(x + 1, rowY(f.row) + 1, (widths[f.col] ?? 0) - 2, ROW_HEIGHT - 2); ctx.restore()
    }

    // gutter (sticky left)
    ctx.fillStyle = tk.bg; ctx.fillRect(0, HEADER_HEIGHT, GUTTER_WIDTH, bodyH)
    ctx.textAlign = 'right'
    for (let r = first; r <= last; r++) {
      const y = rowY(r)
      const rowSel = rect !== null && r >= rect.r0 && r <= rect.r1 && (sel.kind === 'rows')
      if (rowSel) { ctx.fillStyle = tk.accent; ctx.globalAlpha = 0.25; ctx.fillRect(0, y, GUTTER_WIDTH, ROW_HEIGHT); ctx.globalAlpha = 1 }
      ctx.fillStyle = tk.muted; ctx.fillText(String((props.rowOffset ?? 0) + r + 1), GUTTER_WIDTH - 8, y + ROW_HEIGHT / 2)
    }
    ctx.strokeStyle = tk.border; ctx.beginPath(); ctx.moveTo(GUTTER_WIDTH - 0.5, 0); ctx.lineTo(GUTTER_WIDTH - 0.5, h); ctx.stroke()

    // header (sticky top)
    ctx.fillStyle = tk.raised; ctx.fillRect(0, 0, w, HEADER_HEIGHT)
    ctx.font = `600 12px ${font.split('px ')[1] ?? 'monospace'}`; ctx.textAlign = 'left'
    for (const c of visCols) {
      const x = xOf(c)
      const cw = widths[c] ?? 0
      const clipLeft = c < pinnedN ? x : Math.max(x, leftBound)
      ctx.save(); ctx.beginPath(); ctx.rect(clipLeft, 0, x + cw - clipLeft, HEADER_HEIGHT); ctx.clip()
      if (c < pinnedN) { ctx.fillStyle = tk.raised; ctx.fillRect(x, 0, cw, HEADER_HEIGHT) }
      if (rect && sel.kind === 'cols' && c >= rect.c0 && c <= rect.c1) { ctx.fillStyle = tk.accent; ctx.globalAlpha = 0.25; ctx.fillRect(x, 0, cw, HEADER_HEIGHT); ctx.globalAlpha = 1 }
      const icons = props.onFilterColumn !== undefined && cw >= MIN_ICON_COL
      ctx.save(); ctx.beginPath(); ctx.rect(x, 0, cw - (icons ? ICON_STRIP : 0), HEADER_HEIGHT); ctx.clip()
      ctx.fillStyle = tk.text; ctx.fillText(columns[c]?.name ?? '', x + 8, HEADER_HEIGHT / 2 - 1)
      ctx.restore()
      if (icons) drawHeaderIcons(ctx, x + cw, HEADER_HEIGHT / 2, props.filtered?.has(c) === true, props.sort?.col === c ? props.sort.dir : null, tk)
      else if (props.sort?.col === c) { ctx.textAlign = 'right'; ctx.fillStyle = tk.accent; ctx.fillText(props.sort.dir === 'asc' ? '▲' : '▼', x + cw - 8, HEADER_HEIGHT / 2 - 1); ctx.textAlign = 'left' }
      ctx.restore()
      ctx.strokeStyle = tk.border; ctx.beginPath(); ctx.moveTo(x + cw - 0.5, 0); ctx.lineTo(x + cw - 0.5, HEADER_HEIGHT); ctx.stroke()
    }
    ctx.fillStyle = tk.raised; ctx.fillRect(0, 0, GUTTER_WIDTH, HEADER_HEIGHT)
    ctx.strokeStyle = tk.border; ctx.beginPath(); ctx.moveTo(0, HEADER_HEIGHT - 0.5); ctx.lineTo(w, HEADER_HEIGHT - 0.5); ctx.stroke()

    // ask for rows around the window
    if (rowCount > 0) ensureRange(Math.max(0, first - 20), last - first + 41)
    props.onDrawMs?.(performance.now() - t0)
  }, [size, rowCount, widths, offsets, sel, columns, getRow, ensureRange, props, pinnedN, pinnedW])

  const { onSelect, jumpTo } = props
  useEffect(() => { onSelect?.(selectionRect(sel, rowCount, columns.length), focusOf(sel)) }, [sel, rowCount, columns.length, onSelect])

  const invalidate = useCallback(() => {
    cancelAnimationFrame(raf.current)
    raf.current = requestAnimationFrame(draw)
  }, [draw])

  useLayoutEffect(() => { invalidate() }, [invalidate, version])
  useEffect(() => () => cancelAnimationFrame(raf.current), [])
  useEffect(() => {
    const el = scrollRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setSize({ w: Math.max(100, el.clientWidth), h: Math.max(80, el.clientHeight) }))
    ro.observe(el)
    const off = onThemeChange(() => { tokens.current = null; invalidate() })
    return () => { ro.disconnect(); off() }
  }, [invalidate])

  /** x inside the body (right of the gutter) as a position among all columns: pinned ones do not scroll. */
  const contentX = (bodyX: number, scrollLeft: number): number => (bodyX < pinnedW ? bodyX : bodyX + scrollLeft)
  const colAtClient = (clientX: number): number => {
    const r = scrollRef.current?.getBoundingClientRect()
    return r ? columnAt(contentX(clientX - r.left - GUTTER_WIDTH, scrollRef.current?.scrollLeft ?? 0), widths) : -1
  }
  const hit = (e: { clientX: number; clientY: number }): { zone: 'header' | 'gutter' | 'cell' | 'corner'; row: number; col: number; resize: number; icon?: 'filter' | 'sort' | null } => {
    const el = scrollRef.current
    const r = el?.getBoundingClientRect()
    if (!el || !r) return { zone: 'corner', row: -1, col: -1, resize: -1 }
    const x = e.clientX - r.left, y = e.clientY - r.top
    const cx = contentX(x - GUTTER_WIDTH, el.scrollLeft)
    const resize = y < HEADER_HEIGHT ? resizeHandleAt(cx, widths) : -1
    if (y < HEADER_HEIGHT) {
      const col = colAtClient(e.clientX)
      const fromRight = col >= 0 ? (offsets[col] ?? 0) + (widths[col] ?? 0) - cx : -1
      const icon = props.onFilterColumn && col >= 0 && (widths[col] ?? 0) >= MIN_ICON_COL && resize < 0 ? (fromRight <= FILTER_ICON_FROM && fromRight > SORT_ICON_FROM ? 'filter' : fromRight <= SORT_ICON_FROM && fromRight > 4 ? 'sort' : null) : null
      return { zone: x < GUTTER_WIDTH ? 'corner' : 'header', row: -1, col, resize, icon }
    }
    const row = Math.floor((virtualTop(el.scrollTop, rowCount, size.h) + y - HEADER_HEIGHT) / ROW_HEIGHT)
    return { zone: x < GUTTER_WIDTH ? 'gutter' : 'cell', row: row < rowCount ? row : -1, col: colAtClient(e.clientX), resize: -1 }
  }

  const reveal = (p: Pos) => {
    const el = scrollRef.current
    if (!el) return
    const vTop = virtualTop(el.scrollTop, rowCount, size.h)
    const bodyH = size.h - HEADER_HEIGHT
    const rowTop = p.row * ROW_HEIGHT
    if (rowTop < vTop) el.scrollTop = scrollTopFor(rowTop, rowCount, size.h)
    else if (rowTop + ROW_HEIGHT > vTop + bodyH) el.scrollTop = scrollTopFor(rowTop + ROW_HEIGHT - bodyH, rowCount, size.h)
    if (p.col < pinnedN) return
    const left = offsets[p.col] ?? 0
    const cw = widths[p.col] ?? 0
    const vw = size.w - GUTTER_WIDTH
    if (left - el.scrollLeft < pinnedW) el.scrollLeft = left - pinnedW
    else if (left + cw > el.scrollLeft + vw) el.scrollLeft = left + cw - vw
  }
  const say = (p: Pos) => {
    const cell = getRow(p.row)?.[p.col]
    setAnnounce(`Row ${(props.rowOffset ?? 0) + p.row + 1}, ${columns[p.col]?.name ?? ''}: ${cell ? cellText(cell) : 'loading'}`)
  }
  const focusTo = (p: Pos, extend: boolean) => {
    const next: Selection = extend && sel.kind === 'range' ? { kind: 'range', anchor: sel.anchor, focus: p } : { kind: 'range', anchor: p, focus: p }
    setSel(next); reveal(p); say(p)
  }
  useEffect(() => { if (jumpTo) { focusTo({ row: jumpTo.row, col: jumpTo.col }, false); scrollRef.current?.focus() } }, [jumpTo?.nonce]) // eslint-disable-line react-hooks/exhaustive-deps

  const startEdit = (p: Pos) => {
    if (!props.onEditCell) return
    const cell = getRow(p.row)?.[p.col]
    if (!cell) return
    const el = scrollRef.current
    if (!el) return
    const vTop = virtualTop(el.scrollTop, rowCount, size.h)
    editClosed.current = false
    setEdit({ row: p.row, col: p.col, left: GUTTER_WIDTH + (offsets[p.col] ?? 0) - (p.col < pinnedN ? 0 : el.scrollLeft), top: HEADER_HEIGHT + p.row * ROW_HEIGHT - vTop, width: widths[p.col] ?? 120, value: cell.kind === 'null' ? '' : cellText(cell) })
  }
  const finishEdit = (commit: boolean) => {
    if (!edit) return
    if (commit) props.onEditCell?.(edit.row, edit.col, edit.value)
    setEdit(null)
    editClosed.current = true // moving the focus back to the grid blurs the box once more, which must not commit twice
    scrollRef.current?.focus()
  }

  const selectedRows = (): { cols: readonly ColumnInfo[]; rows: Row[] } | null => {
    const rect = selectionRect(sel, rowCount, columns.length)
    if (!rect) return null
    const rows: Row[] = []
    for (let r = rect.r0; r <= Math.min(rect.r1, rect.r0 + 9999); r++) { const row = getRow(r); if (row) rows.push(row.slice(rect.c0, rect.c1 + 1)) }
    return { cols: columns.slice(rect.c0, rect.c1 + 1), rows }
  }
  const copy = (format: CopyFormat = 'tsv') => {
    const s = selectedRows()
    if (s) void navigator.clipboard.writeText(formatCopy(format, s.cols, s.rows)).catch(() => undefined) // clipboard may be denied; nothing to recover
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (edit) return
    const ctrl = e.ctrlKey || e.metaKey
    const cur = focusOf(sel) ?? { row: 0, col: 0 }
    if (isNavKey(e.key)) {
      e.preventDefault()
      const base = sel.kind === 'range' ? sel.focus : cur
      focusTo(move(base, e.key, ctrl, rowCount, columns.length, pageRows), e.shiftKey)
    } else if (ctrl && e.key.toLowerCase() === 'a') {
      e.preventDefault(); setSel({ kind: 'range', anchor: { row: 0, col: 0 }, focus: { row: rowCount - 1, col: columns.length - 1 } })
    } else if (ctrl && e.key.toLowerCase() === 'c') {
      e.preventDefault(); copy()
    } else if (e.key === 'Enter' || e.key === 'F2') {
      if (props.onEditCell) { e.preventDefault(); startEdit(cur) }
    } else if (e.key === ' ') {
      const cell = getRow(cur.row)?.[cur.col]
      if (cell) { e.preventDefault(); props.onOpenCell?.(cur.row, cur.col, cell) }
    } else if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && sel.kind === 'cols' && props.onHeaderMenu) {
      e.preventDefault()
      const r = scrollRef.current?.getBoundingClientRect()
      if (r) props.onHeaderMenu(sel.focus, r.left + GUTTER_WIDTH + (offsets[sel.focus] ?? 0) + 12, r.top + HEADER_HEIGHT)
    } else if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && props.contextItems && focusOf(sel)) {
      e.preventDefault()
      const r = scrollRef.current?.getBoundingClientRect()
      const el = scrollRef.current
      if (r && el) setMenu({ x: r.left + GUTTER_WIDTH + (offsets[cur.col] ?? 0) - (cur.col < pinnedN ? 0 : el.scrollLeft) + 12, y: r.top + HEADER_HEIGHT + (cur.row + 1) * ROW_HEIGHT - virtualTop(el.scrollTop, rowCount, size.h) })
    } else if (e.key === 'Escape') setSel({ kind: 'none' })
  }

  const onMouseDown = (e: React.MouseEvent) => {
    if (e.button !== 0) return
    const h = hit(e)
    scrollRef.current?.focus()
    if (h.resize >= 0) { drag.current = { kind: 'resize', col: h.resize, startX: e.clientX, startW: widths[h.resize] ?? 100 }; return }
    if (h.zone === 'header' && h.icon && h.col >= 0) {
      if (h.icon === 'sort') props.onSortColumn?.(h.col)
      else { const r = scrollRef.current?.getBoundingClientRect(); props.onFilterColumn?.(h.col, e.clientX, (r?.top ?? 0) + HEADER_HEIGHT) }
      return
    }
    if (h.zone === 'header' && h.col >= 0) setSel(e.shiftKey && sel.kind === 'cols' ? { kind: 'cols', anchor: sel.anchor, focus: h.col } : { kind: 'cols', anchor: h.col, focus: h.col })
    else if (h.zone === 'gutter' && h.row >= 0) setSel(e.shiftKey && sel.kind === 'rows' ? { kind: 'rows', anchor: sel.anchor, focus: h.row } : { kind: 'rows', anchor: h.row, focus: h.row })
    else if (h.zone === 'cell' && h.row >= 0 && h.col >= 0) { focusTo({ row: h.row, col: h.col }, e.shiftKey); drag.current = { kind: 'select' } }
    else if (h.zone === 'corner') setSel({ kind: 'range', anchor: { row: 0, col: 0 }, focus: { row: rowCount - 1, col: columns.length - 1 } })
  }
  useEffect(() => {
    const move_ = (e: MouseEvent) => {
      const d = drag.current
      if (!d) return
      if (d.kind === 'resize') { setFitted(true); setWidths((ws) => ws.map((w, i) => (i === d.col ? Math.max(MIN_COL_WIDTH, d.startW + e.clientX - d.startX) : w))) }
      else {
        const h = hit(e)
        if (h.row >= 0 && h.col >= 0) setSel((s) => (s.kind === 'range' ? { ...s, focus: { row: h.row, col: h.col } } : s))
      }
    }
    const up = () => { drag.current = null }
    window.addEventListener('mousemove', move_); window.addEventListener('mouseup', up)
    return () => { window.removeEventListener('mousemove', move_); window.removeEventListener('mouseup', up) }
  }) // re-bound each render so `hit` sees current widths

  const onDoubleClick = (e: React.MouseEvent) => {
    const h = hit(e)
    if (h.zone === 'header' && h.col >= 0 && h.resize < 0) { props.onSortColumn?.(h.col); return }
    if (h.zone !== 'cell' || h.row < 0 || h.col < 0) return
    if (props.onEditCell) startEdit({ row: h.row, col: h.col })
    else { const cell = getRow(h.row)?.[h.col]; if (cell) props.onOpenCell?.(h.row, h.col, cell) }
  }
  const onContextMenu = (e: React.MouseEvent) => {
    const h = hit(e)
    if (h.zone === 'header' && h.col >= 0 && props.onHeaderMenu) { e.preventDefault(); props.onHeaderMenu(h.col, e.clientX, e.clientY); return }
    if (h.zone !== 'cell' || h.row < 0 || h.col < 0 || !props.contextItems) return
    e.preventDefault()
    const rect = selectionRect(sel, rowCount, columns.length)
    const inside = rect !== null && h.row >= rect.r0 && h.row <= rect.r1 && h.col >= rect.c0 && h.col <= rect.c1
    if (!inside) setSel({ kind: 'range', anchor: { row: h.row, col: h.col }, focus: { row: h.row, col: h.col } })
    setMenu({ x: e.clientX, y: e.clientY })
  }
  const onMouseMove = (e: React.MouseEvent) => {
    const el = scrollRef.current
    if (el && !drag.current) { const h = hit(e); el.style.cursor = h.resize >= 0 ? 'col-resize' : h.icon ? 'pointer' : 'default' }
  }

  return (
    <div className="grid-host">
      <div
        ref={scrollRef} className="grid-scroll" tabIndex={0} role="grid" aria-label={props.label} data-col-widths={widths.join(',')}
        aria-rowcount={rowCount + 1} aria-colcount={columns.length} aria-activedescendant={announce ? cellId : undefined}
        onScroll={invalidate} onKeyDown={onKeyDown} onMouseDown={onMouseDown} onDoubleClick={onDoubleClick} onContextMenu={onContextMenu} onMouseMove={onMouseMove}
      >
        <div aria-hidden style={{ position: 'absolute', top: 0, left: 0, width: totalW, height: scrollHeight(rowCount, size.h), pointerEvents: 'none' }} />
        <canvas ref={canvasRef} style={{ width: size.w, height: size.h }} aria-hidden />
        <div className="sr-only" role="row" aria-rowindex={1}>
          {columns.map((c, i) => <div key={c.name} role="columnheader" aria-colindex={i + 1}>{c.name}</div>)}
        </div>
        <div className="sr-only" role="row" aria-rowindex={(focusOf(sel)?.row ?? 0) + 2}>
          <div role="gridcell" id={cellId} aria-colindex={(focusOf(sel)?.col ?? 0) + 1}>{announce}</div>
        </div>
      </div>
      {menu && props.contextItems && (() => {
        const rect = selectionRect(sel, rowCount, columns.length)
        const focus = focusOf(sel)
        return rect && focus ? <ContextMenu x={menu.x} y={menu.y} label="Cell actions" onClose={() => { setMenu(null); scrollRef.current?.focus() }} items={props.contextItems({ rect, focus })} /> : null
      })()}
      {edit && (
        <input
          className="grid-edit" aria-label={`Edit ${columns[edit.col]?.name ?? 'cell'}`} autoFocus value={edit.value}
          style={{ left: edit.left, top: edit.top, width: edit.width }}
          onChange={(e) => setEdit({ ...edit, value: e.target.value })}
          onKeyDown={(e) => { if (e.key === 'Enter') finishEdit(true); else if (e.key === 'Escape') finishEdit(false); e.stopPropagation() }}
          onBlur={() => { if (editClosed.current) editClosed.current = false; else finishEdit(true) }}
        />
      )}
    </div>
  )
}
