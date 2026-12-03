// Count, sum, average, minimum and maximum of the selected cells, for the status line under the grid.
import type { Cell } from '../../api/types'
import { cellText } from '../../lib/format'

export type Aggregate = {
  readonly count: number
  readonly nulls: number
  /** Present when at least one selected cell is a number. */
  readonly numeric: { readonly n: number; readonly sum: number; readonly avg: number; readonly min: number; readonly max: number } | null
  /** Smallest and largest by text when the selection has no numbers. */
  readonly text: { readonly min: string; readonly max: string } | null
}

const isNumberCell = (c: Cell): c is Extract<Cell, { kind: 'int' | 'float' | 'decimal' }> => c.kind === 'int' || c.kind === 'float' || c.kind === 'decimal'

export function aggregate(cells: Iterable<Cell | undefined>): Aggregate {
  let count = 0, nulls = 0, n = 0, sum = 0, min = Infinity, max = -Infinity
  let tmin: string | null = null, tmax: string | null = null
  for (const c of cells) {
    if (!c) continue
    count++
    if (c.kind === 'null') { nulls++; continue }
    if (isNumberCell(c)) {
      const v = Number(c.text)
      if (Number.isFinite(v)) { n++; sum += v; min = Math.min(min, v); max = Math.max(max, v) }
      continue
    }
    const t = cellText(c)
    if (tmin === null || t < tmin) tmin = t
    if (tmax === null || t > tmax) tmax = t
  }
  return { count, nulls, numeric: n > 0 ? { n, sum, avg: sum / n, min, max } : null, text: n === 0 && tmin !== null && tmax !== null ? { min: tmin, max: tmax } : null }
}

const fmt = (v: number): string => (Number.isInteger(v) ? v.toLocaleString('en-US') : v.toLocaleString('en-US', { maximumFractionDigits: 4 }))

/** One line for the footer: "12 cells · sum 340 · avg 28.33 · min 3 · max 90". */
export function aggregateLabel(a: Aggregate): string {
  const parts = [`${a.count.toLocaleString('en-US')} cell${a.count === 1 ? '' : 's'}`]
  if (a.nulls > 0) parts.push(`${a.nulls.toLocaleString('en-US')} NULL`)
  if (a.numeric) parts.push(`sum ${fmt(a.numeric.sum)}`, `avg ${fmt(a.numeric.avg)}`, `min ${fmt(a.numeric.min)}`, `max ${fmt(a.numeric.max)}`)
  else if (a.text) parts.push(`min ${a.text.min.slice(0, 24)}`, `max ${a.text.max.slice(0, 24)}`)
  return parts.join(' · ')
}
