// Filter and sort over the rows already loaded in a result. It never asks the core for more rows,
// so the UI says "loaded rows" wherever it shows this view.
import type { Cell, ColumnInfo, Row } from '../../api/types'
import { cellText } from '../../lib/format'

export type SortSpec = { readonly col: number; readonly dir: 'asc' | 'desc' }

const isNum = (k: ColumnInfo['kind']): boolean => k === 'int' || k === 'float' || k === 'decimal'

function compare(kind: ColumnInfo['kind'], a: Cell | undefined, b: Cell | undefined): number {
  const an = !a || a.kind === 'null', bn = !b || b.kind === 'null'
  if (an || bn) return an === bn ? 0 : an ? 1 : -1 // NULLs last
  if (isNum(kind)) {
    const x = Number(cellText(a)), y = Number(cellText(b))
    if (Number.isFinite(x) && Number.isFinite(y) && x !== y) return x < y ? -1 : 1
    if (Number.isFinite(x) && Number.isFinite(y)) return 0
  }
  return cellText(a).localeCompare(cellText(b), undefined, { numeric: true })
}

/**
 * Indexes (into `rows`) of the rows to show: those with a cell containing `filter` (case-insensitive),
 * ordered by `sort`. Returns null when neither is set, meaning "show everything as loaded".
 * Rows that are not loaded yet (undefined) are skipped.
 */
export function localView(columns: readonly ColumnInfo[], rows: readonly (Row | undefined)[], filter: string, sort: SortSpec | null): readonly number[] | null {
  const needle = filter.trim().toLowerCase()
  if (!needle && !sort) return null
  const out: number[] = []
  rows.forEach((r, i) => {
    if (!r) return
    if (needle && !r.some((c) => c.kind !== 'null' && cellText(c).toLowerCase().includes(needle))) return
    out.push(i)
  })
  if (sort) {
    const kind = columns[sort.col]?.kind ?? 'text'
    const sign = sort.dir === 'asc' ? 1 : -1
    // Array.sort is stable, so equal keys keep their original order.
    out.sort((i, j) => {
      const a = rows[i]?.[sort.col], b = rows[j]?.[sort.col]
      const nulls = (!a || a.kind === 'null' ? 1 : 0) - (!b || b.kind === 'null' ? 1 : 0)
      return nulls !== 0 ? nulls : sign * compare(kind, a, b)
    })
  }
  return out
}

export type CellPos = { readonly row: number; readonly col: number }

/**
 * Cells (row index into `rows`, position in `cols`) whose text contains `needle` (case-insensitive), row by row.
 * `cols` are the shown columns as indexes into each row. Stops after `max` hits.
 */
export function findCells(rows: readonly (Row | undefined)[], cols: readonly number[], needle: string, max = 5000): readonly CellPos[] {
  const n = needle.trim().toLowerCase()
  const out: CellPos[] = []
  if (!n) return out
  for (let r = 0; r < rows.length && out.length < max; r++) {
    const row = rows[r]
    if (!row) continue
    cols.forEach((src, col) => {
      const c = row[src]
      if (c && c.kind !== 'null' && cellText(c).toLowerCase().includes(n) && out.length < max) out.push({ row: r, col })
    })
  }
  return out
}
