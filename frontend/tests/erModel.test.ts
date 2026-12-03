import { describe, expect, it } from 'vitest'
import type { ErRelation, ErTable } from '../src/api/erdiff'
import { parseState, restrictTo } from '../src/features/er/diagramState'
import { fileNameFor, pngScale } from '../src/features/er/exportImage'
import {
  anchorY, autoLayout, boundsOf, boxOf, centerOn, childEndOf, firstSelection, fitView, HEAD_H, linkOf, markerOf, matchTables, MAX_ROWS, parentEndOf, placeBelow, ROW_H, rowDetail, rowTitle, tableSize, visibleRelations, zoomAt,
  type Box,
} from '../src/features/er/model'

const table = (name: string, cols: string[] = ['id', 'name']): ErTable => ({ name, kind: 'table', columns: cols.map((c, i) => ({ name: c, type: 'int', nullable: i > 0, ...(i === 0 ? { primaryKey: true } : {}) })) })
const rel = (child: string, parent: string, over: Partial<ErRelation> = {}): ErRelation => ({ child, childColumns: [`${parent}_id`], parent, parentColumns: ['id'], parentOptional: false, childMany: true, ...over })
const overlap = (a: Box, b: Box): boolean => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

describe('comments on cards', () => {
  const c = { name: 'email', type: 'text', nullable: false, comment: 'Login address' }
  it('shows the comment instead of the type only when asked, and keeps the type without a comment', () => {
    expect(rowDetail(c, false)).toBe('text')
    expect(rowDetail(c, true)).toBe('Login address')
    expect(rowDetail({ ...c, comment: undefined }, true)).toBe('text')
  })
  it('puts the comment in the tooltip', () => { expect(rowTitle(c)).toBe('email text not null: Login address') })
})

describe('tableSize', () => {
  it('grows with the columns and is only a header when collapsed', () => {
    expect(tableSize(table('t', ['a', 'b', 'c']), true).h).toBe(HEAD_H)
    expect(tableSize(table('t', ['a', 'b', 'c']), false).h).toBeGreaterThan(HEAD_H + 3 * ROW_H - 1)
  })
  it('shows at most MAX_ROWS columns and a "more" row', () => {
    const wide = table('wide', Array.from({ length: 200 }, (_, i) => `c${i}`))
    expect(tableSize(wide, false).h).toBe(HEAD_H + (MAX_ROWS + 1) * ROW_H + 6)
  })
  it('keeps the width within bounds for long names', () => {
    expect(tableSize(table('x'.repeat(200)), false).w).toBeLessThanOrEqual(340)
    expect(tableSize(table('a'), false).w).toBeGreaterThanOrEqual(200)
  })
})

describe('autoLayout', () => {
  const tables = ['customers', 'orders', 'order_items', 'products', 'lonely'].map((n) => table(n))
  const rels = [rel('orders', 'customers'), rel('order_items', 'orders'), rel('order_items', 'products')]
  const pos = autoLayout(tables, rels, new Set())
  it('puts parents left of their children', () => {
    expect(pos['customers']?.x).toBeLessThan(pos['orders']?.x ?? -1)
    expect(pos['orders']?.x).toBeLessThan(pos['order_items']?.x ?? -1)
    expect(pos['products']?.x).toBeLessThan(pos['order_items']?.x ?? -1)
  })
  it('puts a table without relations under the rest and never overlaps two tables', () => {
    const boxes = tables.map((t) => boxOf(t, pos[t.name] ?? { x: NaN, y: NaN }, false))
    expect(pos['lonely']?.y).toBeGreaterThan(Math.max(...boxes.filter((_, i) => i < 4).map((b) => b.y + b.h)) - 1)
    for (let i = 0; i < boxes.length; i++) for (let j = i + 1; j < boxes.length; j++) expect(overlap(boxes[i] as Box, boxes[j] as Box)).toBe(false)
  })
  it('is stable: the same input gives the same positions', () => { expect(autoLayout(tables, rels, new Set())).toEqual(pos) })
  it('survives a cycle and a self reference', () => {
    const t = ['a', 'b', 'c'].map((n) => table(n))
    const p = autoLayout(t, [rel('a', 'b'), rel('b', 'c'), rel('c', 'a'), rel('a', 'a')], new Set())
    expect(Object.keys(p).sort()).toEqual(['a', 'b', 'c'])
    const boxes = t.map((x) => boxOf(x, p[x.name] ?? { x: NaN, y: NaN }, false))
    expect(boxes.every((b) => Number.isFinite(b.x) && Number.isFinite(b.y))).toBe(true)
  })
  it('lays out 300 tables with no overlap, quickly', () => {
    const many = Array.from({ length: 300 }, (_, i) => table(`t${i}`, ['id', 'a', 'b', 'c']))
    const links = many.slice(1).map((t, i) => rel(t.name, `t${Math.floor(i / 3)}`))
    const t0 = performance.now()
    const p = autoLayout(many, links, new Set())
    expect(performance.now() - t0).toBeLessThan(1500)
    const boxes = many.map((t) => boxOf(t, p[t.name] ?? { x: NaN, y: NaN }, false))
    let bad = 0
    for (let i = 0; i < boxes.length; i++) for (let j = i + 1; j < boxes.length; j++) if (overlap(boxes[i] as Box, boxes[j] as Box)) bad++
    expect(bad).toBe(0)
  })
  it('places added tables below the placed ones and moves nothing', () => {
    const placed = [boxOf(table('a'), { x: 0, y: 0 }, false)]
    const added = placeBelow([table('b'), table('c')], [], placed, new Set())
    expect(Object.values(added).every((p) => p.y >= (placed[0]?.h ?? 0))).toBe(true)
    expect(placeBelow([], [], placed, new Set())).toEqual({})
  })
})

describe('firstSelection', () => {
  it('takes everything for a normal schema and the most connected for a huge one', () => {
    const small = { tables: [table('a'), table('b')], relations: [] }
    expect(firstSelection(small)).toEqual(['a', 'b'])
    const big = Array.from({ length: 200 }, (_, i) => table(`t${i}`))
    const sel = firstSelection({ tables: big, relations: [rel('t5', 't1'), rel('t6', 't1'), rel('t7', 't1')] })
    expect(sel).toHaveLength(40)
    expect(sel[0]).toBe('t1')
  })
})

describe('relationship lines', () => {
  const parent: Box = { x: 0, y: 0, w: 200, h: 100 }
  const child: Box = { x: 400, y: 50, w: 200, h: 100 }
  it('leaves the facing sides', () => {
    const l = linkOf(child, 70, parent, 40)
    expect(l.parentEnd).toMatchObject({ x: 200, y: 40, dir: 1 })
    expect(l.childEnd).toMatchObject({ x: 400, y: 70, dir: -1 })
    expect(linkOf(parent, 40, child, 70).parentEnd.dir).toBe(-1)
  })
  it('loops on the right side for tables above each other and for a self link', () => {
    const below: Box = { x: 0, y: 300, w: 200, h: 100 }
    const l = linkOf(below, 330, parent, 30)
    expect([l.parentEnd.dir, l.childEnd.dir]).toEqual([1, 1])
    expect(linkOf(parent, 60, parent, 30).childEnd.x).toBe(200)
  })
  it('anchors to the key column row, or the header when collapsed', () => {
    const t = table('t', ['id', 'a', 'b'])
    const b = boxOf(t, { x: 0, y: 100 }, false)
    expect(anchorY(t, b, ['b'], false)).toBe(100 + HEAD_H + 2 * ROW_H + ROW_H / 2)
    expect(anchorY(t, b, ['b'], true)).toBe(100 + HEAD_H / 2)
    expect(anchorY(t, b, ['missing'], false)).toBe(100 + HEAD_H / 2)
  })
  it("draws crow's foot ends from the relation flags", () => {
    expect(parentEndOf({ parentOptional: false })).toBe('one')
    expect(parentEndOf({ parentOptional: true })).toBe('zeroOne')
    expect(childEndOf({ childMany: true })).toBe('many')
    expect(childEndOf({ childMany: false })).toBe('zeroOne')
    expect(markerOf('many', 10, 10, 1).circle).not.toBeNull()
    expect(markerOf('one', 10, 10, 1).circle).toBeNull()
    expect(markerOf('zeroOne', 10, 10, -1).circle?.cx).toBeLessThan(10)
  })
})

describe('view maths', () => {
  it('fits a box into the viewport with room around it', () => {
    const v = fitView({ x: 0, y: 0, w: 1000, h: 500 }, 800, 600)
    expect(1000 * v.k).toBeLessThanOrEqual(800)
    expect(v.x).toBeGreaterThan(0)
  })
  it('keeps the point under the mouse in place when zooming', () => {
    const v = { x: 30, y: 20, k: 1 }
    const z = zoomAt(v, 2, 300, 200)
    expect((300 - z.x) / z.k).toBeCloseTo((300 - v.x) / v.k)
    expect((200 - z.y) / z.k).toBeCloseTo((200 - v.y) / v.k)
  })
  it('limits the zoom', () => {
    expect(zoomAt({ x: 0, y: 0, k: 1 }, 1e6, 0, 0).k).toBe(2.5)
    expect(zoomAt({ x: 0, y: 0, k: 1 }, 1e-6, 0, 0).k).toBe(0.1)
  })
  it('centres on a point', () => {
    const v = centerOn({ x: 0, y: 0, k: 2 }, 100, 50, 800, 600)
    expect(100 * 2 + v.x).toBe(400)
    expect(50 * 2 + v.y).toBe(300)
  })
  it('bounds nothing as an empty box', () => { expect(boundsOf([])).toEqual({ x: 0, y: 0, w: 0, h: 0 }) })
})

describe('search and visibility', () => {
  const ts = [table('customers', ['id', 'email']), table('orders', ['id', 'Customer_id'])]
  it('matches table and column names ignoring case; empty matches nothing', () => {
    expect(matchTables(ts, 'CUSTOMER')).toEqual(['customers', 'orders'])
    expect(matchTables(ts, 'email')).toEqual(['customers'])
    expect(matchTables(ts, '  ')).toEqual([])
  })
  it('counts the relations that reach a table that is not shown', () => {
    const r = visibleRelations([rel('orders', 'customers'), rel('items', 'orders'), rel('x', 'y')], new Set(['orders', 'customers']))
    expect(r.drawn).toHaveLength(1)
    expect(r.hidden).toBe(1)
  })
})

describe('saved diagram state', () => {
  it('reads a good document', () => {
    const s = parseState({ version: 1, tables: ['a', 'b'], positions: { a: { x: 1, y: 2 } }, collapsed: ['a'], view: { x: 0, y: 0, k: 1.5 } })
    expect(s).toEqual({ version: 1, tables: ['a', 'b'], positions: { a: { x: 1, y: 2 } }, collapsed: ['a'], view: { x: 0, y: 0, k: 1.5 } })
  })
  it('refuses what is not ours and drops bad fields', () => {
    expect(parseState(null)).toBeNull()
    expect(parseState([])).toBeNull()
    expect(parseState({ version: 2 })).toBeNull()
    const s = parseState({ version: 1, tables: ['a', 7], positions: { a: { x: 'no', y: 1 }, b: { x: 1, y: 2 } }, collapsed: 'x', view: { x: 0, y: 0, k: -1 } })
    expect(s).toEqual({ version: 1, tables: ['a'], positions: { b: { x: 1, y: 2 } }, collapsed: [], view: null })
  })
  it('forgets tables the schema no longer has', () => {
    const s = parseState({ version: 1, tables: ['a', 'gone'], positions: { a: { x: 1, y: 1 }, gone: { x: 2, y: 2 } }, collapsed: ['gone'] })
    expect(s && restrictTo(s, new Set(['a']))).toMatchObject({ tables: ['a'], collapsed: [], positions: { a: { x: 1, y: 1 } } })
  })
})

describe('export', () => {
  it('scales a large diagram down so the canvas stays valid', () => {
    expect(pngScale(1000, 800)).toBe(2)
    expect(pngScale(20000, 5000)).toBeLessThan(0.5)
    expect(20000 * pngScale(20000, 5000)).toBeLessThanOrEqual(8192)
  })
  it('makes safe file names', () => {
    expect(fileNameFor('my diagram/v2', 'png')).toBe('my_diagram_v2.png')
    expect(fileNameFor('///', 'svg')).toBe('diagram.svg')
    expect(fileNameFor('Übersicht', 'svg')).toBe('Übersicht.svg')
  })
})
