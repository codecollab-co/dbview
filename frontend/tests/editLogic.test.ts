import { describe, expect, it } from 'vitest'
import type { Cell, ColumnInfo, Row } from '../src/api/types'
import { addInsert, deleteRows, DEFAULT_VALUE, diffChanges, inputToCell, NULL_VALUE, rowTone, setCell, setInsertCell, shownRow, summarize, toChange, type Staged } from '../src/features/results/editLogic'

const cols: ColumnInfo[] = [{ name: 'id', typeName: 'integer', kind: 'int' }, { name: 'name', typeName: 'text', kind: 'text' }, { name: 'ok', typeName: 'boolean', kind: 'bool' }]
const t = (s: string): Cell => ({ kind: 'text', text: s, truncated: false, size: s.length })
const rows: Row[] = [[{ kind: 'int', text: '1' }, t('ann'), { kind: 'bool', value: true }], [{ kind: 'int', text: '2' }, t('bob'), { kind: 'bool', value: false }]]
const ctx = { columns: cols, keyColumns: ['id'], rawRow: (i: number) => rows[i] }

describe('staging', () => {
  it('merges edits of one row and drops a change that restores the value', () => {
    let l: readonly Staged[] = []
    l = setCell(l, 0, 1, { kind: 'value', cell: t('anna') }, rows[0]?.[1])
    l = setCell(l, 0, 2, NULL_VALUE, rows[0]?.[2])
    expect(l).toHaveLength(1)
    expect(summarize(l)).toBe('1 update')
    l = setCell(l, 0, 1, { kind: 'value', cell: t('ann') }, rows[0]?.[1])
    l = setCell(l, 0, 2, { kind: 'value', cell: { kind: 'bool', value: true } }, rows[0]?.[2])
    expect(l).toHaveLength(0)
  })
  it('builds update, delete and insert changes with key and old values', () => {
    const l = setCell([], 1, 1, { kind: 'value', cell: t('rob') }, rows[1]?.[1])
    expect(toChange(l[0] as Staged, ctx)).toEqual({ change: { op: 'update', key: { id: '2' }, old: { name: 'bob' }, set: { name: 'rob' } } })
    expect(toChange({ kind: 'delete', row: 0 }, ctx)).toEqual({ change: { op: 'delete', key: { id: '1' } } })
    const ins = setInsertCell(addInsert([]), 0, 1, DEFAULT_VALUE)
    expect(toChange(ins[0] as Staged, ctx)).toEqual({ change: { op: 'insert', set: { name: { $default: true } } } })
  })
  it('reports a key that is not in the result and shortened key values', () => {
    expect(toChange({ kind: 'delete', row: 0 }, { ...ctx, keyColumns: ['uid'] })).toEqual({ problem: expect.stringContaining('uid') })
    expect(toChange({ kind: 'delete', row: 5 }, ctx)).toEqual({ problem: expect.stringContaining('Row 6') })
  })
  it('shows pending values, deletes and inserts in the grid rows', () => {
    let l: readonly Staged[] = setCell([], 0, 1, { kind: 'value', cell: t('zed') }, rows[0]?.[1])
    l = deleteRows(l, [1], 2)
    l = addInsert(l)
    const raw = (i: number) => rows[i]
    expect(shownRow(l, cols, 0, 2, raw)?.[1]).toEqual(t('zed'))
    expect(rowTone(l, 1, 2)).toBe('deleted')
    expect(rowTone(l, 2, 2)).toBe('inserted')
    expect(shownRow(l, cols, 2, 2, raw)?.[0]).toMatchObject({ text: 'DEFAULT' })
    l = deleteRows(l, [2], 2) // deleting the pending insert just drops it
    expect(summarize(l)).toBe('1 update, 1 delete')
  })
  it('turns typed text into cells by column kind', () => {
    expect(inputToCell(cols[2] as ColumnInfo, 'yes')).toEqual({ kind: 'bool', value: true })
    expect(inputToCell(cols[0] as ColumnInfo, ' 42 ')).toEqual({ kind: 'int', text: '42' })
    expect(inputToCell(cols[1] as ColumnInfo, ' x ')).toMatchObject({ kind: 'text', text: ' x ' })
  })
})

describe('diffChanges', () => {
  const a = { op: 'delete', key: { id: '1' } } as const
  const b = { op: 'delete', key: { id: '2' } } as const
  it('keeps the common prefix, whatever the key order', () => {
    expect(diffChanges([a, b], [a, b])).toEqual({ keep: 2, stage: [] })
    expect(diffChanges([a], [a, b])).toEqual({ keep: 1, stage: [b] })
    expect(diffChanges([a, b], [b])).toEqual({ keep: 0, stage: [b] })
    expect(diffChanges([{ op: 'update', key: { id: '1' }, set: { x: '1', y: '2' } }], [{ op: 'update', set: { y: '2', x: '1' }, key: { id: '1' } }]).keep).toBe(1)
  })
})
