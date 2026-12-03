import { describe, expect, it } from 'vitest'
import { clip, compact, full, labelStride, niceTicks } from '../src/features/dashboards/scale'

describe('chart scales', () => {
  it('chooses round ticks that cover the data', () => {
    const t = niceTicks(0, 87, 5, true)
    expect(t.min).toBe(0)
    expect(t.max).toBeGreaterThanOrEqual(87)
    expect(t.values.every((v) => Number.isInteger(v))).toBe(true)
  })
  it('includes zero for bars and not for lines', () => {
    expect(niceTicks(40, 60, 4, true).min).toBe(0)
    expect(niceTicks(40, 60, 4, false).min).toBeGreaterThan(0)
  })
  it('opens a flat series into a range', () => {
    const t = niceTicks(5, 5, 4, false)
    expect(t.max).toBeGreaterThan(t.min)
  })
  it('handles negatives', () => {
    const t = niceTicks(-30, 12, 4, true)
    expect(t.min).toBeLessThanOrEqual(-30)
    expect(t.values).toContain(0)
  })
  it('formats numbers', () => {
    expect(compact(950)).toBe('950')
    expect(compact(1200)).toBe('1.2K')
    expect(compact(3_400_000)).toBe('3.4M')
    expect(full(1234.5, 2)).toBe('1,234.50')
    expect(full(0.1 + 0.2)).toBe('0.3')
  })
  it('clips long labels and thins crowded ones', () => {
    expect(clip('abcdefghij', 5)).toBe('abcd…')
    expect(clip('abc', 5)).toBe('abc')
    expect(labelStride(100, 10)).toBe(10)
    expect(labelStride(5, 10)).toBe(1)
  })
})
