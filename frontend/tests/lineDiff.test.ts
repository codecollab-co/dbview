import { describe, expect, it } from 'vitest'
import { atQuery, matchTables, withoutAt } from '../src/lib/atMention'
import { lineDiff, spliced } from '../src/lib/lineDiff'

describe('lineDiff', () => {
  it('marks kept, removed and added lines', () => {
    expect(lineDiff('select 1\nfrom a\nwhere x', 'select 1\nfrom b\nwhere x')).toEqual([
      { kind: 'same', text: 'select 1' }, { kind: 'del', text: 'from a' }, { kind: 'add', text: 'from b' }, { kind: 'same', text: 'where x' },
    ])
  })
  it('handles an empty editor and an unchanged text', () => {
    expect(lineDiff('', 'select 1')).toEqual([{ kind: 'add', text: 'select 1' }])
    expect(lineDiff('a', 'a').every((l) => l.kind === 'same')).toBe(true)
  })
  it('splices a replacement into the text', () => {
    expect(spliced('select *\nfrom t', 0, 8, 'select id')).toBe('select id\nfrom t')
  })
})

describe('@ mentions', () => {
  it('finds the word after an @ at the caret', () => {
    expect(atQuery('show @ord', 9)).toEqual({ start: 5, end: 9, query: 'ord' })
    expect(atQuery('@', 1)).toEqual({ start: 0, end: 1, query: '' })
    expect(atQuery('mail a@b', 8)).toBeNull()
    expect(atQuery('show @ord now', 13)).toBeNull()
  })
  it('removes the word and matches tables', () => {
    expect(withoutAt('show @ord now', { start: 5, end: 9, query: 'ord' })).toBe('show now')
    expect(matchTables(['users', 'orders', 'line_orders'], 'ord', [])).toEqual(['orders', 'line_orders'])
    expect(matchTables(['users', 'orders'], '', ['users'])).toEqual(['orders'])
  })
})
