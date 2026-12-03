// The dashboard grid: 12 columns, any number of rows. Pure functions, so the rules (no overlap, tiles pushed down,
// nothing outside the grid) are unit-tested. A tile that moves wins its place; the others make way and rise to fill gaps.
import type { Tile } from '../../api/dashboards'

export const COLS = 12
export const MAX_ROWS = 1000
export const MAX_H = 40
export const MIN_W = 2
export const MIN_H = 2

type Box = Pick<Tile, 'x' | 'y' | 'w' | 'h'>
const overlaps = (a: Box, b: Box): boolean => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

export const clampBox = (b: Box): Box => {
  const w = Math.min(COLS, Math.max(1, Math.round(b.w)))
  const h = Math.min(MAX_H, Math.max(1, Math.round(b.h)))
  return { w, h, x: Math.min(COLS - w, Math.max(0, Math.round(b.x))), y: Math.min(MAX_ROWS, Math.max(0, Math.round(b.y))) }
}

/** Settles every tile: `fixed` keeps its place, the others go down until nothing overlaps, then rise while the row above is free. */
export function settle(tiles: readonly Tile[], fixedId?: string): readonly Tile[] {
  const fixed = tiles.find((t) => t.id === fixedId)
  const rest = tiles.filter((t) => t.id !== fixedId).sort((a, b) => a.y - b.y || a.x - b.x)
  const placed: Tile[] = fixed ? [fixed] : []
  for (const t of rest) {
    let y = t.y
    while (placed.some((p) => overlaps({ ...t, y }, p))) y++
    // rise: take the highest row where it fits, so deleting a tile closes the gap
    while (y > 0 && !placed.some((p) => overlaps({ ...t, y: y - 1 }, p))) y--
    placed.push({ ...t, y })
  }
  const order = new Map(tiles.map((t, i) => [t.id, i]))
  return placed.sort((a, b) => (order.get(a.id) ?? 0) - (order.get(b.id) ?? 0))
}

/** Moves or resizes one tile (box values are rounded and kept inside the grid), then settles the rest. */
export function place(tiles: readonly Tile[], id: string, to: Partial<Box>): readonly Tile[] {
  const next = tiles.map((t) => (t.id === id ? { ...t, ...clampBox({ ...t, ...to }) } : t))
  return settle(next, id)
}

/** The first free spot for a new tile of `w` x `h`: below everything, at the left. */
export function nextSpot(tiles: readonly Tile[], w: number, h: number): Box {
  const bottom = tiles.reduce((m, t) => Math.max(m, t.y + t.h), 0)
  return { x: 0, y: bottom, w: Math.min(COLS, w), h }
}

export const bottomOf = (tiles: readonly Tile[]): number => tiles.reduce((m, t) => Math.max(m, t.y + t.h), 0)

/** Grid units for a pointer move of (dx, dy) pixels, given the pixel size of one column and one row (gap included). */
export const toUnits = (dx: number, dy: number, col: number, row: number): { readonly dx: number; readonly dy: number } => ({ dx: Math.round(dx / col), dy: Math.round(dy / row) })
