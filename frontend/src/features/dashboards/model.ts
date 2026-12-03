// Turns a chart definition and a result into what the SVG renderers draw. No DOM here: every rule is unit-tested.
import type { ChartDraft, ChartOptions, ChartResult, ChartType, Mapping, Scalar } from '../../api/dashboards'

/** Most series, slices or colour slots drawn; the rest fold into "Other" (a ninth hue is never invented). */
export const MAX_SERIES = 8
export const MAX_HEAT = 40

export type Series = { readonly name: string; readonly slot: number; readonly axis: 'left' | 'right'; readonly values: readonly (number | null)[] }
export type Cartesian = { readonly kind: 'cartesian'; readonly type: 'bar' | 'line' | 'area'; readonly categories: readonly string[]; readonly series: readonly Series[]; readonly stacked: boolean; readonly notes: readonly string[] }
export type Slice = { readonly label: string; readonly value: number; readonly slot: number }
export type Pie = { readonly kind: 'pie'; readonly donut: boolean; readonly slices: readonly Slice[]; readonly total: number; readonly notes: readonly string[] }
export type Dot = { readonly x: number; readonly y: number; readonly series: number }
export type ScatterModel = { readonly kind: 'scatter'; readonly xName: string; readonly yName: string; readonly series: readonly string[]; readonly dots: readonly Dot[]; readonly notes: readonly string[] }
export type HeatModel = { readonly kind: 'heatmap'; readonly xs: readonly string[]; readonly ys: readonly string[]; readonly cells: readonly (readonly (number | null)[])[]; readonly min: number; readonly max: number; readonly valueName: string; readonly notes: readonly string[] }
export type NumberModel = { readonly kind: 'number'; readonly value: number | null; readonly label: string; readonly notes: readonly string[] }
export type TableModel = { readonly kind: 'table'; readonly columns: readonly string[]; readonly numeric: readonly boolean[]; readonly rows: readonly (readonly Scalar[])[]; readonly notes: readonly string[] }
export type Invalid = { readonly kind: 'invalid'; readonly message: string }
export type Shaped = Cartesian | Pie | ScatterModel | HeatModel | NumberModel | TableModel | Invalid

export function toNumber(v: Scalar | undefined): number | null {
  if (typeof v === 'number') return Number.isFinite(v) ? v : null
  if (typeof v === 'boolean') return v ? 1 : 0
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    return Number.isFinite(n) ? n : null
  }
  return null
}

export const label = (v: Scalar | undefined): string => (v === null || v === undefined ? '(empty)' : String(v))

type Cols = { readonly idx: (name: string | undefined) => number; readonly missing: (names: readonly (string | undefined)[]) => string | null }
function columns(result: ChartResult): Cols {
  const names = result.columns.map((c) => c.name)
  return {
    idx: (n) => (n === undefined ? -1 : names.indexOf(n)),
    missing: (list) => list.find((n) => n !== undefined && n !== '' && !names.includes(n)) ?? null,
  }
}

const invalid = (message: string): Invalid => ({ kind: 'invalid', message })

/** The slot of a series: its index, so a series keeps its colour when others are filtered out only if the caller keeps the order. */
export function shape(chart: Pick<ChartDraft, 'type' | 'mapping' | 'options'>, result: ChartResult): Shaped {
  const { type, mapping: m, options: o } = chart
  const cols = columns(result)
  const gone = cols.missing([m.x, m.series, ...(m.y ?? [])])
  if (gone) return invalid(`The column "${gone}" is not in the result. Pick the columns again.`)
  switch (type) {
    case 'bar': case 'line': case 'area': return cartesian(type, m, o, result, cols)
    case 'pie': case 'donut': return pie(type === 'donut', m, result, cols)
    case 'scatter': return scatter(m, result, cols)
    case 'heatmap': return heatmap(m, result, cols)
    case 'number': return numberTile(m, o, result, cols)
    case 'table': return table(m, result, cols)
  }
}

function cartesian(type: 'bar' | 'line' | 'area', m: Mapping, o: ChartOptions, r: ChartResult, cols: Cols): Shaped {
  const x = cols.idx(m.x)
  const ys = (m.y ?? []).map((n) => cols.idx(n))
  if (x < 0 || ys.length === 0) return invalid('Pick the X column and at least one Y column.')
  const notes: string[] = []
  const right = new Set(m.y2 ?? [])
  const stacked = Boolean(o.stacked) && type !== 'line'
  const sIdx = cols.idx(m.series)
  if (sIdx >= 0) { // long format: one series per distinct value
    const y = ys[0] ?? -1
    const cats: string[] = []
    const catAt = new Map<string, number>()
    const bySeries = new Map<string, Map<number, number>>()
    for (const row of r.rows) {
      const c = label(row[x])
      if (!catAt.has(c)) { catAt.set(c, cats.length); cats.push(c) }
      const s = label(row[sIdx])
      const v = toNumber(row[y])
      const col = bySeries.get(s) ?? new Map<number, number>()
      const at = catAt.get(c) ?? 0
      col.set(at, (col.get(at) ?? 0) + (v ?? 0))
      bySeries.set(s, col)
    }
    const ranked = [...bySeries.entries()].map(([name, vals]) => ({ name, vals, total: [...vals.values()].reduce((a, b) => a + Math.abs(b), 0) })).sort((a, b) => b.total - a.total)
    const keep = ranked.slice(0, ranked.length > MAX_SERIES ? MAX_SERIES - 1 : MAX_SERIES)
    const rest = ranked.slice(keep.length)
    const build = (name: string, parts: readonly Map<number, number>[], slot: number): Series => ({
      name, slot, axis: 'left', values: cats.map((_, i) => (parts.some((p) => p.has(i)) ? parts.reduce((a, p) => a + (p.get(i) ?? 0), 0) : null)),
    })
    const series = keep.map((s, i) => build(s.name, [s.vals], i))
    if (rest.length > 0) {
      series.push(build('Other', rest.map((s) => s.vals), MAX_SERIES - 1))
      notes.push(`${rest.length} smaller series are shown together as "Other".`)
    }
    return { kind: 'cartesian', type, categories: cats, series, stacked, notes }
  }
  const cats = r.rows.map((row) => label(row[x]))
  const series = ys.map((yi, i): Series => ({ name: m.y?.[i] ?? '', slot: i % MAX_SERIES, axis: right.has(m.y?.[i] ?? '') ? 'right' : 'left', values: r.rows.map((row) => toNumber(row[yi])) }))
  if (ys.length > MAX_SERIES) notes.push(`Only the first ${MAX_SERIES} value columns are drawn.`)
  return { kind: 'cartesian', type, categories: cats, series: series.slice(0, MAX_SERIES), stacked, notes }
}

function pie(donut: boolean, m: Mapping, r: ChartResult, cols: Cols): Shaped {
  const x = cols.idx(m.x)
  const y = cols.idx(m.y?.[0])
  if (x < 0 || y < 0) return invalid('Pick the label column and one value column.')
  const sums = new Map<string, number>()
  let dropped = 0
  for (const row of r.rows) {
    const v = toNumber(row[y])
    if (v === null || v <= 0) { if (row[y] !== null && row[y] !== undefined) dropped++; continue }
    const k = label(row[x])
    sums.set(k, (sums.get(k) ?? 0) + v)
  }
  const ranked = [...sums.entries()].sort((a, b) => b[1] - a[1])
  const keep = ranked.slice(0, ranked.length > MAX_SERIES ? MAX_SERIES - 1 : MAX_SERIES)
  const slices: Slice[] = keep.map(([name, value], i) => ({ label: name, value, slot: i }))
  const notes: string[] = []
  if (ranked.length > keep.length) {
    slices.push({ label: 'Other', value: ranked.slice(keep.length).reduce((a, [, v]) => a + v, 0), slot: MAX_SERIES - 1 })
    notes.push(`${ranked.length - keep.length} smaller slices are shown together as "Other".`)
  }
  if (dropped > 0) notes.push(`${dropped} zero or negative value(s) cannot be drawn in a pie.`)
  return { kind: 'pie', donut, slices, total: slices.reduce((a, s) => a + s.value, 0), notes }
}

function scatter(m: Mapping, r: ChartResult, cols: Cols): Shaped {
  const x = cols.idx(m.x)
  const y = cols.idx(m.y?.[0])
  const s = cols.idx(m.series)
  if (x < 0 || y < 0) return invalid('Pick the X column and one Y column.')
  const names: string[] = []
  const dots: Dot[] = []
  let dropped = 0
  for (const row of r.rows) {
    const px = toNumber(row[x])
    const py = toNumber(row[y])
    if (px === null || py === null) { dropped++; continue }
    let si = 0
    if (s >= 0) {
      const n = label(row[s])
      si = names.indexOf(n)
      if (si < 0) { names.push(n); si = names.length - 1 }
    }
    dots.push({ x: px, y: py, series: Math.min(si, MAX_SERIES - 1) })
  }
  const notes: string[] = []
  if (names.length > MAX_SERIES) notes.push(`Only ${MAX_SERIES} series have their own colour; the rest share the last one.`)
  if (dropped > 0) notes.push(`${dropped} row(s) without a number in X or Y are not drawn.`)
  return { kind: 'scatter', xName: m.x ?? '', yName: m.y?.[0] ?? '', series: s >= 0 ? names.slice(0, MAX_SERIES) : [], dots, notes }
}

function heatmap(m: Mapping, r: ChartResult, cols: Cols): Shaped {
  const x = cols.idx(m.x)
  const s = cols.idx(m.series)
  const y = cols.idx(m.y?.[0])
  if (x < 0 || s < 0 || y < 0) return invalid('Pick the two category columns and one value column.')
  const xs: string[] = []
  const ys: string[] = []
  const sums = new Map<string, number>()
  for (const row of r.rows) {
    const a = label(row[x])
    const b = label(row[s])
    if (!xs.includes(a)) xs.push(a)
    if (!ys.includes(b)) ys.push(b)
    const v = toNumber(row[y])
    if (v !== null) sums.set(`${a}\u0000${b}`, (sums.get(`${a}\u0000${b}`) ?? 0) + v)
  }
  const notes: string[] = []
  const xk = xs.slice(0, MAX_HEAT)
  const yk = ys.slice(0, MAX_HEAT)
  if (xs.length > MAX_HEAT || ys.length > MAX_HEAT) notes.push(`Only the first ${MAX_HEAT} values of each axis are drawn.`)
  const cells = yk.map((b) => xk.map((a) => sums.get(`${a}\u0000${b}`) ?? null))
  const all = cells.flat().filter((v): v is number => v !== null)
  return { kind: 'heatmap', xs: xk, ys: yk, cells, min: all.length ? Math.min(...all) : 0, max: all.length ? Math.max(...all) : 0, valueName: m.y?.[0] ?? '', notes }
}

export function aggregate(values: readonly (number | null)[], how: ChartOptions['aggregate']): number | null {
  const v = values.filter((n): n is number => n !== null)
  switch (how ?? 'first') {
    case 'count': return values.length
    case 'first': return values.find((n) => n !== null) ?? null
    case 'last': return [...values].reverse().find((n) => n !== null) ?? null
    case 'sum': return v.length ? v.reduce((a, b) => a + b, 0) : null
    case 'avg': return v.length ? v.reduce((a, b) => a + b, 0) / v.length : null
    case 'min': return v.length ? Math.min(...v) : null
    case 'max': return v.length ? Math.max(...v) : null
  }
}

function numberTile(m: Mapping, o: ChartOptions, r: ChartResult, cols: Cols): Shaped {
  const y = cols.idx(m.y?.[0])
  if (y < 0) return invalid('Pick the value column.')
  return { kind: 'number', value: aggregate(r.rows.map((row) => toNumber(row[y])), o.aggregate), label: m.y?.[0] ?? '', notes: [] }
}

function table(m: Mapping, r: ChartResult, cols: Cols): Shaped {
  const picked = (m.y ?? []).map((n) => cols.idx(n)).filter((i) => i >= 0)
  const use = picked.length > 0 ? picked : r.columns.map((_, i) => i)
  return {
    kind: 'table', columns: use.map((i) => r.columns[i]?.name ?? ''),
    numeric: use.map((i) => r.rows.length > 0 && r.rows.every((row) => row[i] === null || typeof row[i] === 'number')),
    rows: r.rows.map((row) => use.map((i) => row[i] ?? null)), notes: [],
  }
}

export const CHART_LABEL: Readonly<Record<ChartType, string>> = { bar: 'Bar', line: 'Line', area: 'Area', pie: 'Pie', donut: 'Donut', scatter: 'Scatter', heatmap: 'Heatmap', number: 'Number', table: 'Table' }

/** Picks a first mapping for a result: a text/time column for X, the numeric columns for Y. Used when a chart is built from a result. */
export function guessMapping(type: ChartType, result: Pick<ChartResult, 'columns' | 'rows'>): Mapping {
  const numeric = result.columns.map((c, i) => ({ c, i })).filter(({ c, i }) => ['int', 'float', 'decimal'].includes(c.kind) || (result.rows.length > 0 && result.rows.every((r) => r[i] === null || typeof r[i] === 'number')))
  const nonNumeric = result.columns.filter((c) => !numeric.some((n) => n.c === c))
  const firstNum = numeric.map((n) => n.c.name)
  switch (type) {
    case 'table': return {}
    case 'number': return firstNum[0] ? { y: [firstNum[0]] } : {}
    case 'scatter': return firstNum.length >= 2 ? { x: firstNum[0], y: [firstNum[1] ?? ''] } : {}
    case 'heatmap': return nonNumeric.length >= 2 && firstNum[0] ? { x: nonNumeric[0]?.name, series: nonNumeric[1]?.name, y: [firstNum[0]] } : {}
    case 'pie': case 'donut': return nonNumeric[0] && firstNum[0] ? { x: nonNumeric[0].name, y: [firstNum[0]] } : {}
    default: {
      const x = nonNumeric[0]?.name ?? result.columns[0]?.name
      const ys = firstNum.filter((n) => n !== x)
      return x && ys.length > 0 ? { x, y: ys.slice(0, 4) } : {}
    }
  }
}

/** The series colour for a palette slot (a CSS variable, so light and dark are one change in dashboards.css). */
export const slotColor = (palette: ChartOptions['palette'], slot: number): string => `var(--${palette === 'warm' ? 'vizw' : 'viz'}-${(slot % MAX_SERIES) + 1})`

export type LegendItem = { readonly name: string; readonly color: string }

/** The legend entries of a shaped chart: one per series or slice. A single series needs none (the title names it). */
export function legendItems(m: Shaped, palette: ChartOptions['palette']): readonly LegendItem[] {
  switch (m.kind) {
    case 'cartesian': return m.series.length >= 2 ? m.series.map((s) => ({ name: s.name, color: slotColor(palette, s.slot) })) : []
    case 'pie': return m.slices.map((s) => ({ name: s.label, color: slotColor(palette, s.slot) }))
    case 'scatter': return m.series.length >= 2 ? m.series.map((n, i) => ({ name: n, color: slotColor(palette, i) })) : []
    default: return []
  }
}


/** Which of the five sequential steps a heatmap cell takes. */
export const heatStep = (v: number, min: number, max: number): number => (max > min ? Math.min(4, Math.floor(((v - min) / (max - min)) * 5)) : 2)

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const ISO = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?/

/** Short axis labels: dates become "Nov 2" (with the time when there is one and the year when the data spans years); anything else stays as it is. */
export function axisLabels(values: readonly string[]): readonly string[] {
  const parsed = values.map((v) => ISO.exec(v))
  if (parsed.length === 0 || parsed.some((p) => p === null)) return values
  const years = new Set(parsed.map((p) => p?.[1]))
  const timed = parsed.some((p) => p?.[4] !== undefined && !(p[4] === '00' && p[5] === '00'))
  return parsed.map((p) => {
    if (!p) return ''
    const day = `${MONTHS[Number(p[2]) - 1] ?? p[2]} ${Number(p[3])}`
    const year = years.size > 1 ? ` '${(p[1] ?? '').slice(2)}` : ''
    return `${day}${year}${timed && p[4] !== undefined ? ` ${p[4]}:${p[5] ?? '00'}` : ''}`
  })
}
