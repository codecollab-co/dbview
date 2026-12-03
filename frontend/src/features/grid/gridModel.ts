// Pure geometry and keyboard rules of the grid, so they can be tested without a canvas.

export const ROW_HEIGHT = 24
export const HEADER_HEIGHT = 28
export const GUTTER_WIDTH = 56
export const MIN_COL_WIDTH = 48
/** Browsers cap element height (about 33M px, less in some engines); beyond this the scroll range is scaled. */
export const MAX_SCROLL_PX = 8_000_000

export type Pos = { readonly row: number; readonly col: number }
export type Selection =
  | { readonly kind: 'none' }
  | { readonly kind: 'range'; readonly anchor: Pos; readonly focus: Pos }
  | { readonly kind: 'rows'; readonly anchor: number; readonly focus: number }
  | { readonly kind: 'cols'; readonly anchor: number; readonly focus: number }

export const totalHeight = (rowCount: number): number => rowCount * ROW_HEIGHT

const maxVirtualTop = (rowCount: number, viewH: number): number => Math.max(0, totalHeight(rowCount) - (viewH - HEADER_HEIGHT))

/** Height of the scrollable area: its range is the true range, or the cap. */
export const scrollHeight = (rowCount: number, viewH: number): number => viewH + Math.min(maxVirtualTop(rowCount, viewH), MAX_SCROLL_PX)

/** Virtual pixels per real scrolled pixel (1 when the table fits under the cap). */
export function scrollScale(rowCount: number, viewH: number): number {
  const max = maxVirtualTop(rowCount, viewH)
  return max <= MAX_SCROLL_PX ? 1 : max / MAX_SCROLL_PX
}
/** Row position in virtual pixels for a real scrollTop. */
export const virtualTop = (scrollTop: number, rowCount: number, viewH: number): number => scrollTop * scrollScale(rowCount, viewH)
export const scrollTopFor = (virtual: number, rowCount: number, viewH: number): number => virtual / scrollScale(rowCount, viewH)

export function visibleRows(vTop: number, bodyH: number, rowCount: number): { first: number; last: number; frac: number } {
  const first = Math.min(Math.max(0, Math.floor(vTop / ROW_HEIGHT)), Math.max(0, rowCount - 1))
  const last = Math.min(rowCount - 1, Math.ceil((vTop + bodyH) / ROW_HEIGHT))
  return { first, last, frac: vTop - first * ROW_HEIGHT }
}

export function columnOffsets(widths: readonly number[]): readonly number[] {
  const xs: number[] = []
  let x = 0
  for (const w of widths) { xs.push(x); x += w }
  return xs
}
export const contentWidth = (widths: readonly number[]): number => widths.reduce((a, b) => a + b, 0)

/** Column index at content x (excludes the gutter), or -1. */
export function columnAt(x: number, widths: readonly number[]): number {
  let acc = 0
  for (const [i, w] of widths.entries()) { acc += w; if (x < acc) return i }
  return -1
}
/** Column whose right edge is within `slop` px of content x (resize handle), or -1. */
export function resizeHandleAt(x: number, widths: readonly number[], slop = 4): number {
  let acc = 0
  for (const [i, w] of widths.entries()) { acc += w; if (Math.abs(x - acc) <= slop) return i }
  return -1
}

export const clamp = (v: number, lo: number, hi: number): number => Math.min(Math.max(v, lo), hi)

export type NavKey = 'ArrowUp' | 'ArrowDown' | 'ArrowLeft' | 'ArrowRight' | 'PageUp' | 'PageDown' | 'Home' | 'End'
export const isNavKey = (k: string): k is NavKey => ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'PageUp', 'PageDown', 'Home', 'End'].includes(k)

/** New focus cell for a navigation key. Ctrl/Cmd with Home or End jumps to the first or last cell. */
export function move(p: Pos, key: NavKey, ctrl: boolean, rowCount: number, colCount: number, pageRows: number): Pos {
  const lastRow = Math.max(0, rowCount - 1)
  const lastCol = Math.max(0, colCount - 1)
  switch (key) {
    case 'ArrowUp': return { ...p, row: clamp(p.row - 1, 0, lastRow) }
    case 'ArrowDown': return { ...p, row: clamp(p.row + 1, 0, lastRow) }
    case 'ArrowLeft': return { ...p, col: clamp(p.col - 1, 0, lastCol) }
    case 'ArrowRight': return { ...p, col: clamp(p.col + 1, 0, lastCol) }
    case 'PageUp': return { ...p, row: clamp(p.row - pageRows, 0, lastRow) }
    case 'PageDown': return { ...p, row: clamp(p.row + pageRows, 0, lastRow) }
    case 'Home': return ctrl ? { row: 0, col: 0 } : { ...p, col: 0 }
    case 'End': return ctrl ? { row: lastRow, col: lastCol } : { ...p, col: lastCol }
  }
}

export type Rect = { readonly r0: number; readonly r1: number; readonly c0: number; readonly c1: number }
export function selectionRect(s: Selection, rowCount: number, colCount: number): Rect | null {
  switch (s.kind) {
    case 'none': return null
    case 'range': return { r0: Math.min(s.anchor.row, s.focus.row), r1: Math.max(s.anchor.row, s.focus.row), c0: Math.min(s.anchor.col, s.focus.col), c1: Math.max(s.anchor.col, s.focus.col) }
    case 'rows': return { r0: Math.min(s.anchor, s.focus), r1: Math.max(s.anchor, s.focus), c0: 0, c1: colCount - 1 }
    case 'cols': return { r0: 0, r1: rowCount - 1, c0: Math.min(s.anchor, s.focus), c1: Math.max(s.anchor, s.focus) }
  }
}
export const focusOf = (s: Selection): Pos | null => (s.kind === 'range' ? s.focus : s.kind === 'rows' ? { row: s.focus, col: 0 } : s.kind === 'cols' ? { row: 0, col: s.focus } : null)

export const MAX_FIT_WIDTH = 360
const CHAR_PX = 7.3 // 12px monospace advance
/** Column width that shows the header (plus `headerExtra` px for its icons) and the longest sampled value, within MIN_COL_WIDTH..MAX_FIT_WIDTH. */
export const fitColumnWidth = (header: string, samples: readonly string[], headerExtra = 0): number => {
  const longest = samples.reduce((n, s) => Math.max(n, s.length), 0)
  return clamp(Math.ceil(Math.max(header.length * CHAR_PX + headerExtra, longest * CHAR_PX)) + 20, MIN_COL_WIDTH, MAX_FIT_WIDTH)
}
