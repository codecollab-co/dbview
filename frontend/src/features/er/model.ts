// The pure part of the ER diagram: sizes, automatic layered layout, relationship line geometry, crow's foot markers,
// search and the first table selection. No React and no DOM, so every rule here has a unit test (tests/erModel.test.ts).
import type { ErModel, ErRelation, ErTable } from '../../api/erdiff'

export type Pos = { readonly x: number; readonly y: number }
export type Box = { readonly x: number; readonly y: number; readonly w: number; readonly h: number }
export type Positions = Readonly<Record<string, Pos>>

export const HEAD_H = 30
export const ROW_H = 20
export const PAD_B = 6
/** A table with more columns than this shows the first ones and a "+ N more" row, so one table never fills the screen. */
export const MAX_ROWS = 30
const MIN_W = 200
const MAX_W = 340
const CHAR_W = 7
const GAP_X = 96
const GAP_Y = 28
/** Layers taller than this wrap into more columns. */
const MAX_COLUMN_H = 2200
/** More tables than this and the diagram starts with the most connected ones; the rest are one click away in the picker. */
export const FIRST_SELECTION_LIMIT = 150
export const FIRST_SELECTION_SIZE = 40

export const visibleColumns = (t: ErTable, collapsed: boolean): readonly ErTable['columns'][number][] => (collapsed ? [] : t.columns.slice(0, MAX_ROWS))
export const hiddenColumnCount = (t: ErTable, collapsed: boolean): number => (collapsed ? 0 : Math.max(0, t.columns.length - MAX_ROWS))

export function tableSize(t: ErTable, collapsed: boolean): { readonly w: number; readonly h: number } {
  const cols = visibleColumns(t, collapsed)
  const more = hiddenColumnCount(t, collapsed) > 0 ? 1 : 0
  const widest = Math.max(t.name.length + 4, ...cols.map((c) => c.name.length + c.type.length + 8))
  return { w: Math.min(MAX_W, Math.max(MIN_W, widest * CHAR_W + 40)), h: collapsed ? HEAD_H : HEAD_H + (cols.length + more) * ROW_H + PAD_B }
}

/** What a card row shows on its right: the type, or the comment when comments are on and the column has one. */
export const rowDetail = (c: ErTable['columns'][number], comments: boolean): string => (comments && c.comment ? c.comment : c.type)
export const rowTitle = (c: ErTable['columns'][number]): string => `${c.name} ${c.type}${c.nullable ? '' : ' not null'}${c.comment ? `: ${c.comment}` : ''}`

export const truncate = (text: string, max: number): string => (text.length <= max ? text : `${text.slice(0, Math.max(1, max - 1))}…`)

// ---- layout ----

type Edge = { readonly parent: string; readonly child: string }

/** One edge per pair of tables, without self links and without tables that are not in the diagram. */
function edgesOf(names: ReadonlySet<string>, relations: readonly ErRelation[]): readonly Edge[] {
  const seen = new Set<string>()
  const out: Edge[] = []
  for (const r of relations) {
    if (r.parent === r.child || !names.has(r.parent) || !names.has(r.child)) continue
    const key = `${r.parent}\u0000${r.child}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ parent: r.parent, child: r.child })
  }
  return out
}

/** Longest-path layers from the tables nothing points at. Edges that close a cycle are ignored for the layers. */
function layersOf(names: readonly string[], edges: readonly Edge[]): Readonly<Record<string, number>> {
  const parentsOf = new Map<string, string[]>()
  const childrenOf = new Map<string, string[]>()
  for (const n of names) { parentsOf.set(n, []); childrenOf.set(n, []) }
  for (const e of edges) { childrenOf.get(e.parent)?.push(e.child); parentsOf.get(e.child)?.push(e.parent) }
  // depth-first search to find the edges that close a cycle
  const state = new Map<string, 1 | 2>()
  const back = new Set<string>()
  for (const root of names) {
    if (state.has(root)) continue
    const stack: { n: string; i: number }[] = [{ n: root, i: 0 }]
    state.set(root, 1)
    while (stack.length > 0) {
      const top = stack[stack.length - 1]
      if (!top) break
      const kids = childrenOf.get(top.n) ?? []
      const next = kids[top.i]
      if (next === undefined) { state.set(top.n, 2); stack.pop(); continue }
      top.i++
      const s = state.get(next)
      if (s === 1) back.add(`${top.n}\u0000${next}`)
      else if (s === undefined) { state.set(next, 1); stack.push({ n: next, i: 0 }) }
    }
  }
  const layer: Record<string, number> = {}
  const visit = (n: string): number => {
    const known = layer[n]
    if (known !== undefined) return known
    layer[n] = 0 // a guard only: back edges were removed, so a cycle cannot reach here
    let best = 0
    for (const p of parentsOf.get(n) ?? []) if (!back.has(`${p}\u0000${n}`)) best = Math.max(best, visit(p) + 1)
    layer[n] = best
    return best
  }
  for (const n of names) visit(n)
  return layer
}

/** Orders the tables inside each layer by the average position of their neighbours, a few sweeps down and up (fewer line crossings). */
function orderLayers(layers: string[][], edges: readonly Edge[]): void {
  const neighbours = new Map<string, string[]>()
  for (const e of edges) {
    if (!neighbours.has(e.parent)) neighbours.set(e.parent, [])
    if (!neighbours.has(e.child)) neighbours.set(e.child, [])
    neighbours.get(e.parent)?.push(e.child)
    neighbours.get(e.child)?.push(e.parent)
  }
  const index = new Map<string, number>()
  const reindex = (): void => { for (const l of layers) l.forEach((n, i) => index.set(n, i)) }
  reindex()
  const sweep = (from: number, to: number, step: number): void => {
    for (let i = from; i !== to; i += step) {
      const layer = layers[i]
      const ref = layers[i - step]
      if (!layer || !ref) continue
      const inRef = new Set(ref)
      const score = (n: string): number => {
        const ns = (neighbours.get(n) ?? []).filter((x) => inRef.has(x))
        return ns.length === 0 ? (index.get(n) ?? 0) : ns.reduce((a, x) => a + (index.get(x) ?? 0), 0) / ns.length
      }
      const scored = layer.map((n) => ({ n, s: score(n) }))
      scored.sort((a, b) => a.s - b.s || (a.n < b.n ? -1 : 1))
      layers[i] = scored.map((x) => x.n)
      reindex()
    }
  }
  for (let round = 0; round < 4; round++) { sweep(1, layers.length, 1); sweep(layers.length - 2, -1, -1) }
}

/**
 * Automatic layout: parents on the left, children to their right, tables without any relation in a grid below.
 * Stable: the same input gives the same positions. Cost is about linear in tables and relations.
 */
export function autoLayout(tables: readonly ErTable[], relations: readonly ErRelation[], collapsed: ReadonlySet<string>): Positions {
  const sizeOf = new Map(tables.map((t) => [t.name, tableSize(t, collapsed.has(t.name))] as const))
  const names = new Set(tables.map((t) => t.name))
  const edges = edgesOf(names, relations)
  const linked = new Set<string>()
  for (const e of edges) { linked.add(e.parent); linked.add(e.child) }
  const connected = tables.map((t) => t.name).filter((n) => linked.has(n)).sort()
  const isolated = tables.map((t) => t.name).filter((n) => !linked.has(n)).sort()
  const out: Record<string, Pos> = {}
  let bottom = 0
  if (connected.length > 0) {
    const layerOf = layersOf(connected, edges)
    const depth = Math.max(...connected.map((n) => layerOf[n] ?? 0))
    const layers: string[][] = Array.from({ length: depth + 1 }, () => [])
    for (const n of connected) layers[layerOf[n] ?? 0]?.push(n)
    orderLayers(layers, edges)
    let x = 0
    for (const layer of layers) {
      let col: string[] = []
      let colH = 0
      const flush = (): void => {
        if (col.length === 0) return
        let y = 0
        let w = 0
        for (const n of col) { const s = sizeOf.get(n); if (!s) continue; out[n] = { x, y }; y += s.h + GAP_Y; w = Math.max(w, s.w) }
        bottom = Math.max(bottom, y - GAP_Y)
        x += w + GAP_X
        col = []
        colH = 0
      }
      for (const n of layer) {
        const h = (sizeOf.get(n)?.h ?? 0) + GAP_Y
        if (colH + h > MAX_COLUMN_H && col.length > 0) flush()
        col.push(n)
        colH += h
      }
      flush()
    }
  }
  if (isolated.length > 0) {
    const perRow = Math.max(1, Math.ceil(Math.sqrt(isolated.length * 1.6)))
    let y = connected.length > 0 ? bottom + 80 : 0
    for (let i = 0; i < isolated.length; i += perRow) {
      const row = isolated.slice(i, i + perRow)
      let x = 0
      let rowH = 0
      for (const n of row) { const s = sizeOf.get(n); if (!s) continue; out[n] = { x, y }; x += s.w + 40; rowH = Math.max(rowH, s.h) }
      y += rowH + GAP_Y
    }
  }
  return out
}

/** The tables a new diagram starts with: all of them, or the most connected ones when there are very many. */
export function firstSelection(model: Pick<ErModel, 'tables' | 'relations'>): readonly string[] {
  const names = model.tables.map((t) => t.name)
  if (names.length <= FIRST_SELECTION_LIMIT) return names
  const degree = new Map<string, number>()
  for (const r of model.relations) { degree.set(r.child, (degree.get(r.child) ?? 0) + 1); degree.set(r.parent, (degree.get(r.parent) ?? 0) + 1) }
  return [...names].sort((a, b) => (degree.get(b) ?? 0) - (degree.get(a) ?? 0) || (a < b ? -1 : 1)).slice(0, FIRST_SELECTION_SIZE)
}

// ---- geometry ----

export function boxOf(t: ErTable, pos: Pos, collapsed: boolean): Box { return { ...pos, ...tableSize(t, collapsed) } }

export function boundsOf(boxes: readonly Box[]): Box {
  if (boxes.length === 0) return { x: 0, y: 0, w: 0, h: 0 }
  const x1 = Math.min(...boxes.map((b) => b.x))
  const y1 = Math.min(...boxes.map((b) => b.y))
  const x2 = Math.max(...boxes.map((b) => b.x + b.w))
  const y2 = Math.max(...boxes.map((b) => b.y + b.h))
  return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 }
}

export type View = { readonly x: number; readonly y: number; readonly k: number }
export const MIN_ZOOM = 0.1
export const MAX_ZOOM = 2.5
export const clampZoom = (k: number): number => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, k))

/** A view that shows `box` centred in a viewport of the given size. */
export function fitView(box: Box, vw: number, vh: number, pad = 48): View {
  if (box.w <= 0 || box.h <= 0 || vw <= 0 || vh <= 0) return { x: 0, y: 0, k: 1 }
  const k = clampZoom(Math.min((vw - pad * 2) / box.w, (vh - pad * 2) / box.h, 1.25))
  return { k, x: (vw - box.w * k) / 2 - box.x * k, y: (vh - box.h * k) / 2 - box.y * k }
}

/** Zooms about a point of the viewport (the mouse), so the diagram point under it stays put. */
export function zoomAt(v: View, factor: number, px: number, py: number): View {
  const k = clampZoom(v.k * factor)
  const f = k / v.k
  return { k, x: px - (px - v.x) * f, y: py - (py - v.y) * f }
}

/** A view that has the diagram point (cx, cy) in the middle of the viewport. */
export const centerOn = (v: View, cx: number, cy: number, vw: number, vh: number): View => ({ k: v.k, x: vw / 2 - cx * v.k, y: vh / 2 - cy * v.k })

// ---- relationship lines ----

export type End = 'one' | 'zeroOne' | 'many'
export type Link = {
  /** SVG path of the line. */
  readonly d: string
  readonly parentEnd: { readonly x: number; readonly y: number; readonly dir: 1 | -1 }
  readonly childEnd: { readonly x: number; readonly y: number; readonly dir: 1 | -1 }
}

const STUB = 26

/** The row a column is drawn in (header when the table is collapsed or the column is among the hidden ones). */
export function anchorY(t: ErTable, box: Box, columns: readonly string[], collapsed: boolean): number {
  const first = columns[0]
  const i = collapsed || first === undefined ? -1 : t.columns.slice(0, MAX_ROWS).findIndex((c) => c.name === first)
  return i < 0 ? box.y + HEAD_H / 2 : box.y + HEAD_H + i * ROW_H + ROW_H / 2
}

/** A line from the child's key column to the parent's key column, leaving each table by the side that faces the other. */
export function linkOf(child: Box, childY: number, parent: Box, parentY: number): Link {
  let cdir: 1 | -1
  let pdir: 1 | -1
  if (parent.x + parent.w + 24 <= child.x) { pdir = 1; cdir = -1 } // parent is left of child
  else if (child.x + child.w + 24 <= parent.x) { pdir = -1; cdir = 1 } // parent is right of child
  else { pdir = 1; cdir = 1 } // above or below each other (or the same table): both leave on the right and loop
  const px = pdir === 1 ? parent.x + parent.w : parent.x
  const cx = cdir === 1 ? child.x + child.w : child.x
  const reach = Math.max(STUB, Math.abs(cx - px) / 2)
  const spread = pdir === cdir ? Math.max(STUB * 2, Math.abs(childY - parentY) / 4 + STUB) : reach
  const c1x = px + pdir * spread
  const c2x = cx + cdir * spread
  const d = `M${px} ${parentY}C${c1x} ${parentY} ${c2x} ${childY} ${cx} ${childY}`
  return { d, parentEnd: { x: px, y: parentY, dir: pdir }, childEnd: { x: cx, y: childY, dir: cdir } }
}

export const parentEndOf = (r: Pick<ErRelation, 'parentOptional'>): End => (r.parentOptional ? 'zeroOne' : 'one')
/** A child row has one parent; a parent has many children, or at most one when the link is one-to-one. */
export const childEndOf = (r: Pick<ErRelation, 'childMany'>): End => (r.childMany ? 'many' : 'zeroOne')

export type MarkerShape = { readonly d: string; readonly circle: { readonly cx: number; readonly cy: number; readonly r: number } | null }

/** Crow's foot notation at the table edge point (x, y); `dir` points away from the table. The line itself continues in `dir`. */
export function markerOf(end: End, x: number, y: number, dir: 1 | -1): MarkerShape {
  const at = (dx: number): number => x + dir * dx
  const bar = (dx: number): string => `M${at(dx)} ${y - 6}V${y + 6}`
  const foot = `M${at(12)} ${y}L${x} ${y - 6}M${at(12)} ${y}L${x} ${y}M${at(12)} ${y}L${x} ${y + 6}`
  switch (end) {
    case 'one': return { d: `${bar(9)}${bar(14)}`, circle: null }
    case 'zeroOne': return { d: bar(9), circle: { cx: at(17), cy: y, r: 4 } }
    case 'many': return { d: foot, circle: { cx: at(19), cy: y, r: 4 } }
  }
}

// ---- search ----

/** Tables whose name or one of whose columns contains the text (case ignored). Empty text matches nothing. */
export function matchTables(tables: readonly ErTable[], query: string): readonly string[] {
  const q = query.trim().toLowerCase()
  if (q === '') return []
  return tables.filter((t) => t.name.toLowerCase().includes(q) || t.columns.some((c) => c.name.toLowerCase().includes(q))).map((t) => t.name)
}

/** The relations whose two tables are both in the diagram, and how many point at a table that is not. */
export function visibleRelations(relations: readonly ErRelation[], shown: ReadonlySet<string>): { readonly drawn: readonly ErRelation[]; readonly hidden: number } {
  const drawn: ErRelation[] = []
  let hidden = 0
  for (const r of relations) {
    if (shown.has(r.child) && shown.has(r.parent)) drawn.push(r)
    else if (shown.has(r.child) || shown.has(r.parent)) hidden++
  }
  return { drawn, hidden }
}

/** Positions for tables that were added to a diagram: a laid-out block under everything that is already there (nothing that was placed moves). */
export function placeBelow(added: readonly ErTable[], relations: readonly ErRelation[], placed: readonly Box[], collapsed: ReadonlySet<string>): Positions {
  if (added.length === 0) return {}
  const block = autoLayout(added, relations, collapsed)
  const top = placed.length === 0 ? 0 : boundsOf(placed).y + boundsOf(placed).h + 80
  const left = placed.length === 0 ? 0 : boundsOf(placed).x
  return Object.fromEntries(Object.entries(block).map(([n, p]) => [n, { x: p.x + left, y: p.y + top }]))
}
