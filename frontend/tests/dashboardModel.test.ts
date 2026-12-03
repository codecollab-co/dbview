import { describe, expect, it } from 'vitest'
import type { ChartDraft, ChartResult, Scalar } from '../src/api/dashboards'
import { aggregate, axisLabels, guessMapping, heatStep, legendItems, MAX_SERIES, shape, slotColor, toNumber } from '../src/features/dashboards/model'

const result = (columns: [string, string][], rows: Scalar[][]): ChartResult => ({ columns: columns.map(([name, kind]) => ({ name, kind })), rows, rowCount: rows.length, rowLimit: 5000, truncated: false, asOf: '2026-12-02T10:00:00Z', durationMs: 3, cached: false, warnings: [] })
const chart = (type: ChartDraft['type'], mapping: ChartDraft['mapping'], options: ChartDraft['options'] = {}) => ({ name: 'c', type, mapping, options })

const sales = result([['day', 'text'], ['region', 'text'], ['total', 'int'], ['orders', 'int']], [
  ['Mon', 'N', 10, 1], ['Mon', 'S', 5, 1], ['Tue', 'N', 20, 2], ['Tue', 'S', 15, 3],
])

describe('shaping a result for a chart', () => {
  it('draws one series per Y column', () => {
    const m = shape(chart('bar', { x: 'day', y: ['total', 'orders'] }), sales)
    expect(m.kind).toBe('cartesian')
    if (m.kind !== 'cartesian') return
    expect(m.categories).toEqual(['Mon', 'Mon', 'Tue', 'Tue'])
    expect(m.series.map((s) => s.name)).toEqual(['total', 'orders'])
    expect(m.series.map((s) => s.slot)).toEqual([0, 1])
  })
  it('splits long data into series by a column and keeps the categories once', () => {
    const m = shape(chart('line', { x: 'day', y: ['total'], series: 'region' }), sales)
    if (m.kind !== 'cartesian') throw new Error('not cartesian')
    expect(m.categories).toEqual(['Mon', 'Tue'])
    expect(m.series.map((s) => [s.name, s.values])).toEqual([['N', [10, 20]], ['S', [5, 15]]])
  })
  it('folds series past the eighth into Other and says so', () => {
    const rows: Scalar[][] = Array.from({ length: 12 }, (_, i) => ['Mon', `s${i}`, i + 1, 0])
    const m = shape(chart('bar', { x: 'day', y: ['total'], series: 'region' }), result([['day', 'text'], ['region', 'text'], ['total', 'int'], ['orders', 'int']], rows))
    if (m.kind !== 'cartesian') throw new Error('not cartesian')
    expect(m.series).toHaveLength(MAX_SERIES)
    expect(m.series.at(-1)?.name).toBe('Other')
    expect(m.notes.join(' ')).toMatch(/Other/)
    // a series keeps the slot of its rank: the colour follows the entity, not the filter
    expect(new Set(m.series.map((s) => s.slot)).size).toBe(MAX_SERIES)
  })
  it('puts chosen columns on the right axis', () => {
    const m = shape(chart('line', { x: 'day', y: ['total', 'orders'], y2: ['orders'] }), sales)
    if (m.kind !== 'cartesian') throw new Error('not cartesian')
    expect(m.series.map((s) => s.axis)).toEqual(['left', 'right'])
  })
  it('stacks bars and areas but never lines', () => {
    const o = { stacked: true }
    const s = (type: 'bar' | 'area' | 'line') => { const m = shape(chart(type, { x: 'day', y: ['total', 'orders'] }, o), sales); return m.kind === 'cartesian' && m.stacked }
    expect([s('bar'), s('area'), s('line')]).toEqual([true, true, false])
  })
  it('sums pie slices by label, ranks them and drops zero or negative values with a note', () => {
    const r = result([['k', 'text'], ['v', 'int']], [['a', 3], ['b', 5], ['a', 4], ['c', 0], ['d', -2]])
    const m = shape(chart('pie', { x: 'k', y: ['v'] }), r)
    if (m.kind !== 'pie') throw new Error('not pie')
    expect(m.slices.map((s) => [s.label, s.value])).toEqual([['a', 7], ['b', 5]])
    expect(m.total).toBe(12)
    expect(m.notes.join(' ')).toMatch(/zero or negative/)
  })
  it('keeps scatter points that have numbers and counts the rest', () => {
    const r = result([['x', 'float'], ['y', 'float']], [[1, 2], [null, 3], ['4', '5'], ['n/a', 1]])
    const m = shape(chart('scatter', { x: 'x', y: ['y'] }), r)
    if (m.kind !== 'scatter') throw new Error('not scatter')
    expect(m.dots).toHaveLength(2)
    expect(m.notes.join(' ')).toMatch(/2 row/)
  })
  it('builds a heatmap grid with empty cells and a value range', () => {
    const r = result([['hour', 'int'], ['day', 'text'], ['n', 'int']], [[1, 'Mon', 4], [2, 'Mon', 8], [1, 'Tue', 2]])
    const m = shape(chart('heatmap', { x: 'hour', series: 'day', y: ['n'] }), r)
    if (m.kind !== 'heatmap') throw new Error('not heatmap')
    expect(m.cells).toEqual([[4, 8], [2, null]])
    expect([m.min, m.max]).toEqual([2, 8])
    expect([heatStep(2, 2, 8), heatStep(8, 2, 8), heatStep(5, 5, 5)]).toEqual([0, 4, 2])
  })
  it('reduces a number tile with the chosen aggregate', () => {
    const r = result([['v', 'int']], [[4], [null], [8]])
    const value = (a: ChartDraft['options']['aggregate']) => { const m = shape(chart('number', { y: ['v'] }, { aggregate: a }), r); return m.kind === 'number' ? m.value : 'x' }
    expect(['first', 'last', 'sum', 'avg', 'min', 'max', 'count'].map((a) => value(a as never))).toEqual([4, 8, 12, 6, 4, 8, 3])
    expect(aggregate([], 'sum')).toBeNull()
  })
  it('lists table columns, marks numeric ones and keeps nulls', () => {
    const m = shape(chart('table', {}), sales)
    if (m.kind !== 'table') throw new Error('not table')
    expect(m.columns).toEqual(['day', 'region', 'total', 'orders'])
    expect(m.numeric).toEqual([false, false, true, true])
  })
  it('says which column is gone when a mapping no longer fits the result', () => {
    const m = shape(chart('bar', { x: 'day', y: ['revenue'] }), sales)
    expect(m).toEqual({ kind: 'invalid', message: expect.stringContaining('"revenue"') })
    expect(shape(chart('bar', {}), sales).kind).toBe('invalid')
  })
  it('reads numbers from numbers, numeric text and booleans only', () => {
    expect([toNumber(3), toNumber('2.5'), toNumber(' '), toNumber('x'), toNumber(true), toNumber(null), toNumber(Infinity)]).toEqual([3, 2.5, null, null, 1, null, null])
  })
})

describe('legend and colour', () => {
  it('has no legend for one series and one entry per series for two or more', () => {
    const one = shape(chart('bar', { x: 'day', y: ['total'] }), sales)
    const two = shape(chart('bar', { x: 'day', y: ['total', 'orders'] }), sales)
    expect(legendItems(one, 'default')).toEqual([])
    expect(legendItems(two, 'default').map((i) => i.name)).toEqual(['total', 'orders'])
  })
  it('maps a slot to the palette variable and never past the eighth hue', () => {
    expect(slotColor('default', 0)).toBe('var(--viz-1)')
    expect(slotColor('warm', 7)).toBe('var(--vizw-8)')
    expect(slotColor(undefined, 8)).toBe('var(--viz-1)')
  })
})

describe('first mapping for a result', () => {
  const r = result([['day', 'text'], ['total', 'int'], ['orders', 'int']], [['Mon', 1, 2], ['Tue', 3, 4]])
  it('puts text on X and numbers on Y', () => { expect(guessMapping('line', r)).toEqual({ x: 'day', y: ['total', 'orders'] }) })
  it('picks the first number for a number tile and a pie', () => {
    expect(guessMapping('number', r)).toEqual({ y: ['total'] })
    expect(guessMapping('pie', r)).toEqual({ x: 'day', y: ['total'] })
  })
  it('leaves the mapping empty when the result cannot fit the type', () => {
    expect(guessMapping('heatmap', r)).toEqual({})
    expect(guessMapping('table', r)).toEqual({})
  })
})

describe('axis labels', () => {
  it('shortens dates, adds the time only when there is one, and the year only across years', () => {
    expect(axisLabels(['2026-11-01', '2026-11-02'])).toEqual(['Nov 1', 'Nov 2'])
    expect(axisLabels(['2026-11-01T00:00:00Z', '2026-11-01T14:30:00Z'])).toEqual(['Nov 1 00:00', 'Nov 1 14:30'])
    expect(axisLabels(['2025-12-31', '2026-01-01'])).toEqual(["Dec 31 '25", "Jan 1 '26"])
  })
  it('leaves other text alone, also when only some of it is a date', () => {
    expect(axisLabels(['north', 'south'])).toEqual(['north', 'south'])
    expect(axisLabels(['2026-11-01', 'n/a'])).toEqual(['2026-11-01', 'n/a'])
    expect(axisLabels([])).toEqual([])
  })
})
