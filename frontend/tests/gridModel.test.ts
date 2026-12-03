import { describe, expect, it } from 'vitest'
import { columnAt, fitColumnWidth, HEADER_HEIGHT, MAX_FIT_WIDTH, MIN_COL_WIDTH, MAX_SCROLL_PX, move, resizeHandleAt, scrollScale, scrollTopFor, selectionRect, virtualTop, visibleRows } from '../src/features/grid/gridModel'

describe('scroll scaling', () => {
  it('is 1 when the table fits under the cap', () => {
    expect(scrollScale(1000, 500)).toBe(1)
    expect(virtualTop(240, 1000, 500)).toBe(240)
  })
  it('maps the scrollbar end to the last row for 1M rows', () => {
    const viewH = 600
    const maxScroll = MAX_SCROLL_PX
    const v = virtualTop(maxScroll, 1_000_000, viewH)
    expect(v + (viewH - HEADER_HEIGHT)).toBeCloseTo(1_000_000 * 24, -1)
    expect(scrollTopFor(v, 1_000_000, viewH)).toBeCloseTo(maxScroll, 0)
  })
  it('finds visible rows with the sub-row offset', () => {
    expect(visibleRows(50, 240, 1000)).toEqual({ first: 2, last: 13, frac: 2 })
  })
})

describe('columns', () => {
  const w = [100, 50, 200]
  it('finds the column and the resize handle', () => {
    expect(columnAt(120, w)).toBe(1)
    expect(columnAt(400, w)).toBe(-1)
    expect(resizeHandleAt(101, w)).toBe(0)
    expect(resizeHandleAt(75, w)).toBe(-1)
  })
})

describe('keyboard movement', () => {
  it('clamps at the edges', () => {
    expect(move({ row: 0, col: 0 }, 'ArrowUp', false, 10, 3, 5)).toEqual({ row: 0, col: 0 })
    expect(move({ row: 9, col: 2 }, 'ArrowDown', false, 10, 3, 5)).toEqual({ row: 9, col: 2 })
  })
  it('pages and jumps', () => {
    expect(move({ row: 2, col: 1 }, 'PageDown', false, 100, 3, 10)).toEqual({ row: 12, col: 1 })
    expect(move({ row: 2, col: 1 }, 'End', true, 100, 3, 10)).toEqual({ row: 99, col: 2 })
    expect(move({ row: 2, col: 1 }, 'Home', false, 100, 3, 10)).toEqual({ row: 2, col: 0 })
  })
  it('builds selection rectangles', () => {
    expect(selectionRect({ kind: 'range', anchor: { row: 4, col: 2 }, focus: { row: 1, col: 0 } }, 10, 3)).toEqual({ r0: 1, r1: 4, c0: 0, c1: 2 })
    expect(selectionRect({ kind: 'rows', anchor: 2, focus: 2 }, 10, 3)).toEqual({ r0: 2, r1: 2, c0: 0, c1: 2 })
  })
})

describe('fitColumnWidth', () => {
  it('fits a timestamp and a hash that the old fixed widths cut off', () => {
    expect(fitColumnWidth('created_at', ['2026-01-01 10:00:00.123456+00'])).toBeGreaterThanOrEqual(30 * 7)
    expect(fitColumnWidth('md5', ['a'.repeat(32)])).toBeGreaterThanOrEqual(32 * 7)
  })
  it('keeps short columns narrow and long text capped', () => {
    expect(fitColumnWidth('id', ['1', '22'])).toBeLessThan(80)
    expect(fitColumnWidth('a', ['x'.repeat(5000)])).toBe(MAX_FIT_WIDTH)
    expect(fitColumnWidth('', [])).toBe(MIN_COL_WIDTH)
  })
})
