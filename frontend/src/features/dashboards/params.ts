// Dashboard filters: one value per variable name, shared by every chart that declares it.
import type { ChartResult, Chart, ParamDef, ParamValue, ParamValues } from '../../api/dashboards'

/** The variables of all charts, by name. The first declaration wins; a later one with another type is reported. */
export function collectParams(charts: readonly Pick<Chart, 'params' | 'name'>[]): { readonly defs: readonly ParamDef[]; readonly clashes: readonly string[] } {
  const seen = new Map<string, ParamDef>()
  const clashes: string[] = []
  for (const c of charts) {
    for (const p of c.params) {
      const prev = seen.get(p.name)
      if (!prev) seen.set(p.name, p)
      else if (prev.type !== p.type) clashes.push(`${p.name} (${prev.type} in one chart, ${p.type} in "${c.name}")`)
    }
  }
  return { defs: [...seen.values()], clashes }
}

const iso = (d: Date): string => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const daysAgo = (n: number, from: Date): Date => new Date(from.getFullYear(), from.getMonth(), from.getDate() - n)

export type Preset = { readonly id: string; readonly label: string; readonly range: (today: Date) => { from: string; to: string } }
export const PRESETS: readonly Preset[] = [
  { id: '7d', label: 'Last 7 days', range: (t) => ({ from: iso(daysAgo(6, t)), to: iso(t) }) },
  { id: '30d', label: 'Last 30 days', range: (t) => ({ from: iso(daysAgo(29, t)), to: iso(t) }) },
  { id: '90d', label: 'Last 90 days', range: (t) => ({ from: iso(daysAgo(89, t)), to: iso(t) }) },
  { id: 'month', label: 'This month', range: (t) => ({ from: iso(new Date(t.getFullYear(), t.getMonth(), 1)), to: iso(t) }) },
  { id: 'year', label: 'This year', range: (t) => ({ from: iso(new Date(t.getFullYear(), 0, 1)), to: iso(t) }) },
]

export const isRange = (v: ParamValue | undefined): v is { readonly from: string; readonly to: string } => typeof v === 'object' && v !== null

/** The starting values: each variable's default, or for a date range the last 30 days. A variable with no default stays unset until the person fills it in. */
export function initialValues(defs: readonly ParamDef[], today: Date = new Date()): ParamValues {
  const out: Record<string, ParamValue> = {}
  for (const d of defs) {
    if (d.default !== undefined) out[d.name] = d.default
    else if (d.type === 'daterange') out[d.name] = PRESETS[1]?.range(today) ?? { from: iso(today), to: iso(today) }
    else if (d.type === 'bool') out[d.name] = false
  }
  return out
}

/** Names of variables that still need a value (so charts are not run to fail). */
export const missing = (defs: readonly ParamDef[], values: ParamValues): readonly string[] =>
  defs.filter((d) => {
    const v = values[d.name]
    if (v === undefined || v === '') return true
    return isRange(v) && (v.from === '' || v.to === '' || v.from > v.to)
  }).map((d) => d.name)

/** The values a chart needs: only its own variables, so one chart's cache key does not change when another chart's filter does. */
export const valuesFor = (defs: readonly ParamDef[], values: ParamValues): ParamValues => {
  const out: Record<string, ParamValue> = {}
  for (const d of defs) { const v = values[d.name]; if (v !== undefined) out[d.name] = v }
  return out
}

export const asOfText = (r: ChartResult | undefined, now: number = Date.now()): string => {
  if (!r) return ''
  const at = new Date(r.asOf)
  const s = Math.max(0, Math.round((now - at.getTime()) / 1000))
  const ago = s < 60 ? 'just now' : s < 3600 ? `${Math.floor(s / 60)} min ago` : s < 86400 ? `${Math.floor(s / 3600)} h ago` : `${Math.floor(s / 86400)} d ago`
  return `As of ${at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })} (${ago})${r.cached ? ', kept result' : ''}`
}

const REF = /\{\{\s*([A-Za-z_][A-Za-z0-9_]*)(?:\.(from|to))?\s*\}\}/g

/** The variables the SQL mentions. A name used as `.from` or `.to` is a date range; the declared ones keep their settings. */
export function syncParams(sql: string, have: readonly ParamDef[]): readonly ParamDef[] {
  const found = new Map<string, boolean>()
  for (const m of sql.matchAll(REF)) found.set(m[1] ?? '', Boolean(found.get(m[1] ?? '')) || m[2] !== undefined)
  return [...found.entries()].map(([name, range]) => have.find((d) => d.name === name) ?? { name, type: range ? 'daterange' : 'text' })
}

