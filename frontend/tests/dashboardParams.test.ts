import { describe, expect, it } from 'vitest'
import type { ChartResult, ParamDef } from '../src/api/dashboards'
import { asOfText, collectParams, initialValues, missing, PRESETS, syncParams, valuesFor } from '../src/features/dashboards/params'

describe('dashboard filters', () => {
  it('merges the variables of all charts by name and reports a type clash', () => {
    const range: ParamDef = { name: 'when', type: 'daterange' }
    const { defs, clashes } = collectParams([
      { name: 'A', params: [range, { name: 'n', type: 'number' }] },
      { name: 'B', params: [range, { name: 'n', type: 'text' }] },
    ])
    expect(defs.map((d) => d.name)).toEqual(['when', 'n'])
    expect(clashes).toHaveLength(1)
    expect(clashes[0]).toMatch(/n \(number .* text in "B"\)/)
  })
  it('starts a date range at the last 30 days and a flag at false, and leaves free text unset', () => {
    const today = new Date(2026, 11, 2)
    const v = initialValues([{ name: 'w', type: 'daterange' }, { name: 'f', type: 'bool' }, { name: 's', type: 'text' }, { name: 'd', type: 'number', default: 7 }], today)
    expect(v).toEqual({ w: { from: '2026-11-03', to: '2026-12-02' }, f: false, d: 7 })
  })
  it('knows the presets', () => {
    const today = new Date(2026, 2, 15)
    const range = (id: string) => PRESETS.find((p) => p.id === id)?.range(today)
    expect(range('7d')).toEqual({ from: '2026-03-09', to: '2026-03-15' })
    expect(range('month')).toEqual({ from: '2026-03-01', to: '2026-03-15' })
    expect(range('year')).toEqual({ from: '2026-01-01', to: '2026-03-15' })
  })
  it('lists what still needs a value, including a backwards range', () => {
    const defs: ParamDef[] = [{ name: 'a', type: 'text' }, { name: 'r', type: 'daterange' }, { name: 'ok', type: 'number' }]
    expect(missing(defs, { a: '', r: { from: '2026-02-01', to: '2026-01-01' }, ok: 0 })).toEqual(['a', 'r'])
    expect(missing(defs, { a: 'x', r: { from: '2026-01-01', to: '2026-02-01' }, ok: 0 })).toEqual([])
  })
  it('hands a chart only its own variables', () => {
    expect(valuesFor([{ name: 'a', type: 'text' }], { a: 'x', b: 'y' })).toEqual({ a: 'x' })
  })
  it('finds the variables a query uses, types ranges by .from and .to, and keeps declared settings', () => {
    const sql = 'select * from t where d >= {{ span.from }} and d <= {{span.to}} and n = {{n}} and s = {{ n }}'
    const have: ParamDef[] = [{ name: 'n', type: 'number', default: 3 }, { name: 'gone', type: 'text' }]
    expect(syncParams(sql, have)).toEqual([{ name: 'span', type: 'daterange' }, { name: 'n', type: 'number', default: 3 }])
    expect(syncParams('select 1', have)).toEqual([])
  })
  it('says how old a result is', () => {
    const r = (cached: boolean): ChartResult => ({ columns: [], rows: [], rowCount: 0, rowLimit: 1, truncated: false, asOf: '2026-12-02T10:00:00Z', durationMs: 1, cached, warnings: [] })
    const at = Date.parse('2026-12-02T10:03:00Z')
    expect(asOfText(r(false), at)).toMatch(/^As of .* \(3 min ago\)$/)
    expect(asOfText(r(true), at)).toMatch(/kept result$/)
    expect(asOfText(undefined)).toBe('')
  })
})
