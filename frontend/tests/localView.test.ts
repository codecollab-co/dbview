import { describe, expect, it } from 'vitest'
import type { ColumnInfo, Row } from '../src/api/types'
import { findCells, localView } from '../src/features/results/localView'

const cols: readonly ColumnInfo[] = [{ name: 'n', typeName: 'int4', kind: 'int' }, { name: 's', typeName: 'text', kind: 'text' }]
const t = (text: string) => ({ kind: 'text', text, truncated: false, size: text.length }) as const
const rows: readonly (Row | undefined)[] = [
  [{ kind: 'int', text: '10' }, t('beta')],
  [{ kind: 'int', text: '9' }, t('Alpha')],
  [{ kind: 'null' }, t('gamma')],
  undefined,
  [{ kind: 'int', text: '100' }, { kind: 'null' }],
]

describe('localView', () => {
  it('is null when nothing is set', () => { expect(localView(cols, rows, '  ', null)).toBeNull() })
  it('filters case-insensitively across every column and skips unloaded rows', () => {
    expect(localView(cols, rows, 'ALPHA', null)).toEqual([1])
    expect(localView(cols, rows, '10', null)).toEqual([0, 4])
  })
  it('sorts numbers by value, not text, with NULLs last in both directions', () => {
    expect(localView(cols, rows, '', { col: 0, dir: 'asc' })).toEqual([1, 0, 4, 2])
    expect(localView(cols, rows, '', { col: 0, dir: 'desc' })).toEqual([4, 0, 1, 2])
  })
  it('sorts text and combines with a filter', () => {
    expect(localView(cols, rows, 'a', { col: 1, dir: 'asc' })).toEqual([1, 0, 2])
  })
})

describe('findCells', () => {
  const t = (s: string): Row[number] => ({ kind: 'text', text: s, truncated: false, size: s.length })
  const rows: Row[] = [[t('apple'), t('x')], [t('pear'), t('Apple pie')], [t('plum'), { kind: 'null' }]]
  it('lists the cells that contain the text, row by row', () => {
    expect(findCells(rows, [0, 1], 'APPLE')).toEqual([{ row: 0, col: 0 }, { row: 1, col: 1 }])
    expect(findCells(rows, [1, 0], 'apple')).toEqual([{ row: 0, col: 1 }, { row: 1, col: 0 }]) // positions follow the shown order
    expect(findCells(rows, [0, 1], '  ')).toEqual([])
    expect(findCells(rows, [0, 1], 'p', 2)).toHaveLength(2)
  })
})
