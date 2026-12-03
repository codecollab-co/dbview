import { describe, expect, it } from 'vitest'
import type { Tile } from '../src/api/dashboards'
import { clampBox, nextSpot, place, settle, toUnits } from '../src/features/dashboards/layout'

const t = (id: string, x: number, y: number, w: number, h: number): Tile => ({ id, kind: 'text', text: '', x, y, w, h })
const overlap = (a: Tile, b: Tile) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
const noOverlap = (tiles: readonly Tile[]) => tiles.every((a, i) => tiles.every((b, j) => i === j || !overlap(a, b)))

describe('dashboard layout', () => {
  it('keeps a tile inside the 12 columns', () => {
    expect(clampBox({ x: 10, y: -3, w: 6, h: 2 })).toEqual({ x: 6, y: 0, w: 6, h: 2 })
    expect(clampBox({ x: 0, y: 0, w: 99, h: 99 })).toMatchObject({ w: 12, h: 40 })
  })
  it('pushes the others down when a tile is dropped on them', () => {
    const tiles = [t('a', 0, 0, 6, 3), t('b', 6, 0, 6, 3), t('c', 0, 3, 6, 3)]
    const next = place(tiles, 'c', { x: 0, y: 0 })
    expect(next.find((x) => x.id === 'c')).toMatchObject({ x: 0, y: 0 })
    expect(noOverlap(next)).toBe(true)
    expect(next.find((x) => x.id === 'a')?.y).toBeGreaterThanOrEqual(3)
  })
  it('closes the gap above a tile that is removed', () => {
    const next = settle([t('a', 0, 0, 12, 2), t('c', 0, 6, 12, 2)])
    expect(next.find((x) => x.id === 'c')?.y).toBe(2)
  })
  it('resizes without leaving the grid and without overlap', () => {
    const next = place([t('a', 0, 0, 4, 2), t('b', 4, 0, 4, 2)], 'a', { w: 8 })
    expect(next.find((x) => x.id === 'a')?.w).toBe(8)
    expect(noOverlap(next)).toBe(true)
  })
  it('puts a new tile below everything', () => {
    expect(nextSpot([t('a', 0, 0, 6, 4), t('b', 6, 2, 6, 5)], 6, 5)).toEqual({ x: 0, y: 7, w: 6, h: 5 })
    expect(nextSpot([], 6, 5)).toEqual({ x: 0, y: 0, w: 6, h: 5 })
  })
  it('turns pixels into grid units', () => {
    expect(toUnits(100, -60, 50, 30)).toEqual({ dx: 2, dy: -2 })
  })
  it('keeps the order of the tiles it was given', () => {
    expect(settle([t('z', 0, 5, 3, 1), t('a', 0, 0, 3, 1)]).map((x) => x.id)).toEqual(['z', 'a'])
  })
})
