import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ErRelation, ErTable } from '../../api/erdiff'
import {
  anchorY, boundsOf, boxOf, centerOn, childEndOf, hiddenColumnCount, HEAD_H, linkOf, markerOf, parentEndOf, ROW_H, rowDetail, rowTitle, tableSize, truncate, visibleColumns, zoomAt,
  type Box, type End, type Link, type Pos, type Positions, type View,
} from './model'

export type CanvasProps = {
  readonly tables: readonly ErTable[]
  readonly relations: readonly ErRelation[]
  readonly positions: Positions
  readonly collapsed: ReadonlySet<string>
  /** Show comments (of tables in the header, of columns in place of the type). */
  readonly comments: boolean
  /** The layout is locked: tables stay where they are (the diagram can still be panned and zoomed). */
  readonly locked: boolean
  readonly selected: string | null
  /** Tables that match the search; null when nothing is searched. */
  readonly matches: ReadonlySet<string> | null
  readonly view: View
  readonly onView: (v: View) => void
  readonly onMove: (name: string, p: Pos) => void
  readonly onSelect: (name: string | null) => void
  readonly onOpen: (name: string) => void
  readonly onToggle: (name: string) => void
  readonly worldRef: React.RefObject<SVGGElement | null>
  /** Reports the size of the area, for "fit" and the minimap. */
  readonly onSize: (w: number, h: number) => void
}

const MAX_MINI = 190

type NodeProps = {
  readonly table: ErTable
  readonly pos: Pos
  readonly collapsed: boolean
  readonly selected: boolean
  readonly dim: boolean
  readonly match: boolean
  readonly neighbours: string
  readonly comments: boolean
}

const TableNode = memo(function TableNode({ table, pos, collapsed, selected, dim, match, neighbours, comments }: NodeProps) {
  const { w, h } = tableSize(table, collapsed)
  const cols = visibleColumns(table, collapsed)
  const more = hiddenColumnCount(table, collapsed)
  const label = `Table ${table.name}, ${table.columns.length} columns${neighbours ? `, linked to ${neighbours}` : ''}. Enter opens it, arrow keys move it, C ${collapsed ? 'shows' : 'hides'} the columns.`
  const nameMax = Math.floor((w - 56) / 7)
  const nameShown = truncate(table.name, nameMax)
  const headNote = comments && table.comment ? truncate(table.comment, Math.floor((w - 56) / 7) - nameShown.length - 2) : ''
  return (
    <g data-table={table.name} data-testid={`er-table-${table.name}`} transform={`translate(${pos.x} ${pos.y})`} tabIndex={0} role="group" aria-label={label}
      className={`er-table${selected ? ' sel' : ''}${dim ? ' dim' : ''}${match ? ' match' : ''}${table.kind === 'view' ? ' is-view' : ''}`}>
      <rect className="er-card" width={w} height={h} rx={6} />
      <path className="er-head" d={collapsed ? `M0 ${HEAD_H - 6}Q0 ${HEAD_H} 6 ${HEAD_H}H${w - 6}Q${w} ${HEAD_H} ${w} ${HEAD_H - 6}V6Q${w} 0 ${w - 6} 0H6Q0 0 0 6Z` : `M0 ${HEAD_H}V6Q0 0 6 0H${w - 6}Q${w} 0 ${w} 6V${HEAD_H}Z`} />
      <text className="er-name" x={26} y={20}>{nameShown}<title>{table.comment ? `${table.name}: ${table.comment}` : table.name}</title></text>
      {headNote.length > 1 && <text className="er-note" x={26 + (nameShown.length + 1) * 7.5} y={20} data-testid="er-table-comment">{headNote}<title>{table.comment}</title></text>}
      <g className="er-toggle" data-toggle={table.name} role="button" tabIndex={-1} aria-label={`${collapsed ? 'Show' : 'Hide'} columns of ${table.name}`}>
        <rect x={4} y={5} width={20} height={20} fill="transparent" />
        <path className="er-chev" d={collapsed ? 'M11 10L16 15L11 20' : 'M9 12L14 18L19 12'} />
      </g>
      {cols.map((c, i) => (
        <g key={c.name} transform={`translate(0 ${HEAD_H + i * ROW_H})`} className="er-row">
          <text className="er-key" x={10} y={14}>{c.primaryKey ? 'PK' : c.foreignKey ? 'FK' : ''}</text>
          <text className={`er-col${c.primaryKey ? ' pk' : ''}`} x={34} y={14}>{truncate(c.name, Math.floor((w - 50) / 7) - Math.min(rowDetail(c, comments).length, 14))}<title>{rowTitle(c)}</title></text>
          <text className={`er-type${comments && c.comment ? ' note' : ''}`} x={w - 10} y={14} textAnchor="end">{truncate(rowDetail(c, comments), comments && c.comment ? 24 : 14)}</text>
        </g>
      ))}
      {more > 0 && <text className="er-more" x={34} y={HEAD_H + cols.length * ROW_H + 14}>{`+ ${more} more columns`}</text>}
    </g>
  )
})

const MarkerShape = memo(function MarkerShape({ end, x, y, dir }: { end: End; x: number; y: number; dir: 1 | -1 }) {
  const m = markerOf(end, x, y, dir)
  return <><path className="er-mark" d={m.d} />{m.circle && <circle className="er-mark-o" cx={m.circle.cx} cy={m.circle.cy} r={m.circle.r} />}</>
})

type EdgeProps = { readonly link: Link; readonly parentEnd: End; readonly childEnd: End; readonly active: boolean; readonly dim: boolean; readonly label: string }
const Edge = memo(function Edge({ link, parentEnd, childEnd, active, dim, label }: EdgeProps) {
  return (
    <g className={`er-edge${active ? ' active' : ''}${dim ? ' dim' : ''}`} data-testid="er-edge">
      <path className="er-line" d={link.d}><title>{label}</title></path>
      <MarkerShape end={parentEnd} x={link.parentEnd.x} y={link.parentEnd.y} dir={link.parentEnd.dir} />
      <MarkerShape end={childEnd} x={link.childEnd.x} y={link.childEnd.y} dir={link.childEnd.dir} />
    </g>
  )
})

type Drag =
  | { readonly kind: 'pan'; readonly id: number; readonly sx: number; readonly sy: number; readonly origin: View }
  | { readonly kind: 'table'; readonly id: number; readonly name: string; readonly sx: number; readonly sy: number; readonly origin: Pos; moved: boolean }

export function Canvas(p: CanvasProps) {
  const { tables, relations, positions, collapsed, comments, locked, selected, matches, view, onView, onMove, onSelect, onOpen, onToggle, onSize, worldRef } = p
  const boxRef = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  const drag = useRef<Drag | null>(null)
  const latest = useRef({ view, size, positions, locked })
  useEffect(() => { latest.current = { view, size, positions, locked } })

  useEffect(() => {
    const el = boxRef.current
    if (!el) return
    const read = (): void => { const w = el.clientWidth; const h = el.clientHeight; setSize((s) => (s.w === w && s.h === h ? s : { w, h })); onSize(w, h) }
    read()
    const ro = new ResizeObserver(read)
    ro.observe(el)
    return () => ro.disconnect()
  }, [onSize])

  // The wheel zooms about the pointer. It must be a non-passive listener to stop the page from scrolling.
  useEffect(() => {
    const el = boxRef.current
    if (!el) return
    const onWheel = (e: WheelEvent): void => {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      const v = latest.current.view
      if (e.ctrlKey || e.metaKey || Math.abs(e.deltaY) >= Math.abs(e.deltaX) * 2 + 1 && !e.shiftKey) onView(zoomAt(v, Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.clientX - r.left, e.clientY - r.top))
      else onView({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY })
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [onView])

  const byName = useMemo(() => new Map(tables.map((t) => [t.name, t])), [tables])
  const boxes = useMemo(() => {
    const m = new Map<string, Box>()
    for (const t of tables) { const pos = positions[t.name]; if (pos) m.set(t.name, boxOf(t, pos, collapsed.has(t.name))) }
    return m
  }, [tables, positions, collapsed])

  const links = useMemo(() => relations.flatMap((r, i) => {
    const c = boxes.get(r.child); const par = boxes.get(r.parent); const ct = byName.get(r.child); const pt = byName.get(r.parent)
    if (!c || !par || !ct || !pt) return []
    const link = linkOf(c, anchorY(ct, c, r.childColumns, collapsed.has(r.child)), par, anchorY(pt, par, r.parentColumns, collapsed.has(r.parent)))
    return [{ key: `${i}:${r.name ?? ''}:${r.child}`, r, link }]
  }), [relations, boxes, byName, collapsed])

  const neighbours = useMemo(() => {
    const m = new Map<string, Set<string>>()
    for (const r of relations) { (m.get(r.child) ?? m.set(r.child, new Set()).get(r.child))?.add(r.parent); (m.get(r.parent) ?? m.set(r.parent, new Set()).get(r.parent))?.add(r.child) }
    return m
  }, [relations])

  const onPointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return
    const target = e.target instanceof Element ? e.target : null
    const toggle = target?.closest('[data-toggle]')
    if (toggle) { onToggle(toggle.getAttribute('data-toggle') ?? ''); e.stopPropagation(); return }
    const tableEl = target?.closest('[data-table]')
    const name = tableEl?.getAttribute('data-table') ?? null
    e.currentTarget.setPointerCapture(e.pointerId)
    if (name !== null) {
      const at = latest.current.positions[name]
      if (!at) return
      onSelect(name)
      if (!latest.current.locked) drag.current = { kind: 'table', id: e.pointerId, name, sx: e.clientX, sy: e.clientY, origin: at, moved: false }
    } else {
      onSelect(null)
      drag.current = { kind: 'pan', id: e.pointerId, sx: e.clientX, sy: e.clientY, origin: latest.current.view }
    }
  }, [onSelect, onToggle])

  const frame = useRef(0)
  const onPointerMove = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    const dx = e.clientX - d.sx
    const dy = e.clientY - d.sy
    cancelAnimationFrame(frame.current)
    frame.current = requestAnimationFrame(() => {
      if (d.kind === 'pan') onView({ ...d.origin, x: d.origin.x + dx, y: d.origin.y + dy })
      else {
        if (Math.abs(dx) + Math.abs(dy) > 2) d.moved = true
        const k = latest.current.view.k
        onMove(d.name, { x: Math.round(d.origin.x + dx / k), y: Math.round(d.origin.y + dy / k) })
      }
    })
  }, [onMove, onView])
  const endDrag = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (drag.current?.id === e.pointerId) { drag.current = null; cancelAnimationFrame(frame.current) }
  }, [])
  useEffect(() => () => cancelAnimationFrame(frame.current), [])

  const onKeyDown = useCallback((e: React.KeyboardEvent<HTMLDivElement>) => {
    const target = e.target instanceof Element ? e.target : null
    const name = target?.closest('[data-table]')?.getAttribute('data-table') ?? null
    const v = latest.current.view
    const step = e.shiftKey ? 50 : 10
    const arrows: Readonly<Record<string, readonly [number, number]>> = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }
    const dir = arrows[e.key]
    if (name !== null) {
      if (e.key === 'Enter') { e.preventDefault(); onOpen(name) } else if (e.key === 'c' || e.key === 'C') { e.preventDefault(); onToggle(name) } else if (dir) {
        e.preventDefault()
        const at = latest.current.positions[name]
        if (at && !latest.current.locked) onMove(name, { x: at.x + dir[0] * step, y: at.y + dir[1] * step })
      } else if (e.key === 'Escape') onSelect(null)
      return
    }
    if (target !== e.currentTarget) return
    const { w, h } = latest.current.size
    if (dir) { e.preventDefault(); onView({ ...v, x: v.x - dir[0] * 40, y: v.y - dir[1] * 40 }) } else if (e.key === '+' || e.key === '=') { e.preventDefault(); onView(zoomAt(v, 1.25, w / 2, h / 2)) } else if (e.key === '-') { e.preventDefault(); onView(zoomAt(v, 0.8, w / 2, h / 2)) }
  }, [onMove, onOpen, onSelect, onToggle, onView])

  const onFocus = useCallback((e: React.FocusEvent<HTMLDivElement>) => {
    const name = e.target instanceof Element ? e.target.closest('[data-table]')?.getAttribute('data-table') : null
    if (name) onSelect(name)
  }, [onSelect])
  const onDoubleClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    // pointer capture (for dragging) retargets the click to the canvas, so look at what is under the pointer
    const name = document.elementFromPoint(e.clientX, e.clientY)?.closest('[data-table]')?.getAttribute('data-table')
    if (name) onOpen(name)
  }, [onOpen])

  const bounds = useMemo(() => boundsOf([...boxes.values()]), [boxes])
  return (
    <div ref={boxRef} className="er-canvas" data-testid="er-canvas" tabIndex={0} role="application" aria-label="ER diagram canvas. Arrow keys pan, plus and minus zoom, Tab moves between tables."
      onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={endDrag} onPointerCancel={endDrag} onKeyDown={onKeyDown} onFocus={onFocus} onDoubleClick={onDoubleClick}>
      <svg className="er-svg" width="100%" height="100%" role="presentation">
        <g ref={worldRef} data-testid="er-world" data-zoom={view.k.toFixed(3)} transform={`translate(${view.x} ${view.y}) scale(${view.k})`}>
          <g className="er-edges">
            {links.map(({ key, r, link }) => {
              const active = selected !== null && (r.child === selected || r.parent === selected)
              const dim = (selected !== null && !active) || (matches !== null && !(matches.has(r.child) && matches.has(r.parent)))
              return <Edge key={key} link={link} parentEnd={parentEndOf(r)} childEnd={childEndOf(r)} active={active} dim={dim} label={`${r.child}(${r.childColumns.join(', ')}) references ${r.parent}(${r.parentColumns.join(', ')})`} />
            })}
          </g>
          <g className="er-tables">
            {tables.map((t) => {
              const pos = positions[t.name]
              if (!pos) return null
              const near = neighbours.get(t.name)
              return <TableNode key={t.name} table={t} pos={pos} collapsed={collapsed.has(t.name)} comments={comments} selected={selected === t.name} dim={matches !== null && !matches.has(t.name)} match={matches?.has(t.name) ?? false} neighbours={near ? [...near].slice(0, 6).join(', ') : ''} />
            })}
          </g>
        </g>
      </svg>
      <Minimap boxes={boxes} bounds={bounds} view={view} size={size} onCenter={(cx, cy) => onView(centerOn(latest.current.view, cx, cy, size.w, size.h))} />
    </div>
  )
}

function Minimap({ boxes, bounds, view, size, onCenter }: { boxes: ReadonlyMap<string, Box>; bounds: Box; view: View; size: { w: number; h: number }; onCenter: (cx: number, cy: number) => void }) {
  if (boxes.size === 0) return null
  const vx = -view.x / view.k
  const vy = -view.y / view.k
  const vw = size.w / view.k
  const vh = size.h / view.k
  // the map shows the diagram and the window together, so the window is always visible on it
  const pad = Math.max(bounds.w, bounds.h, vw, vh) * 0.03
  const x1 = Math.min(bounds.x, vx) - pad; const y1 = Math.min(bounds.y, vy) - pad
  const x2 = Math.max(bounds.x + bounds.w, vx + vw) + pad; const y2 = Math.max(bounds.y + bounds.h, vy + vh) + pad
  const w = x2 - x1; const h = y2 - y1
  const scale = MAX_MINI / Math.max(w, h)
  const at = (e: React.PointerEvent<SVGSVGElement>): void => {
    const r = e.currentTarget.getBoundingClientRect()
    onCenter(x1 + (e.clientX - r.left) / scale, y1 + (e.clientY - r.top) / scale)
  }
  return (
    <svg className="er-mini" data-testid="er-minimap" width={Math.max(40, w * scale)} height={Math.max(30, h * scale)} viewBox={`${x1} ${y1} ${w} ${h}`} role="img" aria-label="Overview of the diagram. Click to move the view."
      onPointerDown={(e) => { e.stopPropagation(); e.currentTarget.setPointerCapture(e.pointerId); at(e) }} onPointerMove={(e) => { if (e.buttons === 1) at(e) }}>
      {[...boxes.entries()].map(([n, b]) => <rect key={n} className="er-mini-t" x={b.x} y={b.y} width={b.w} height={b.h} />)}
      <rect className="er-mini-v" x={vx} y={vy} width={vw} height={vh} vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

