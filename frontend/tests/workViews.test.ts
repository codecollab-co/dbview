import { describe, expect, it } from 'vitest'
import { aggregate, aggregateLabel } from '../src/features/results/aggregate'
import { hexDump, imageMime, prettyXml, viewsFor } from '../src/features/results/cellView'
import { identityLayout, moveColumn, pinnedCount, toggleHidden, togglePinned, visibleColumns } from '../src/features/results/columnLayout'
import type { Cell } from '../src/api/types'

const int = (t: string): Cell => ({ kind: 'int', text: t })
describe('aggregate', () => {
  it('sums, averages and ranges numbers and counts NULLs', () => {
    const a = aggregate([int('3'), int('7'), { kind: 'null' }, { kind: 'decimal', text: '2.5' }])
    expect(a.count).toBe(4)
    expect(a.nulls).toBe(1)
    expect(a.numeric).toEqual({ n: 3, sum: 12.5, avg: 12.5 / 3, min: 2.5, max: 7 })
    expect(aggregateLabel(a)).toBe('4 cells · 1 NULL · sum 12.5 · avg 4.1667 · min 2.5 · max 7')
  })
  it('falls back to min and max by text', () => {
    const a = aggregate([{ kind: 'text', text: 'pear', truncated: false, size: 4 }, { kind: 'text', text: 'apple', truncated: false, size: 5 }])
    expect(a.numeric).toBeNull()
    expect(a.text).toEqual({ min: 'apple', max: 'pear' })
    expect(aggregateLabel(aggregate([]))).toBe('0 cells')
  })
})

describe('columnLayout', () => {
  it('hides, pins and moves columns', () => {
    let l = identityLayout(4)
    l = toggleHidden(l, 1)
    expect(visibleColumns(l)).toEqual([0, 2, 3])
    l = togglePinned(l, 3)
    expect(visibleColumns(l)).toEqual([3, 0, 2])
    expect(pinnedCount(l)).toBe(1)
    expect(moveColumn(l, 0, 1)).toMatchObject({ order: [2, 1, 0, 3] })
    expect(moveColumn(l, 3, -1)).toBe(l) // a pinned column does not cross into the scrolling ones
  })
})

describe('cell views', () => {
  it('detects images by their first bytes', () => {
    expect(imageMime('\\x89504e470d0a1a0a0000')).toBe('image/png')
    expect(imageMime('ffd8ffe0')).toBe('image/jpeg')
    expect(imageMime('00112233')).toBeNull()
    expect(imageMime('52494646aaaaaaaa00000000')).toBeNull() // RIFF but not WEBP
  })
  it('dumps hex like a hex editor', () => {
    expect(hexDump('48656c6c6f')).toBe('00000000  48 65 6c 6c 6f                                   Hello')
  })
  it('chooses views for the value', () => {
    expect(viewsFor('bytes', '89504e470d0a1a0a')).toEqual(['image', 'hex', 'text'])
    expect(viewsFor('text', '{"a":1}')).toEqual(['json', 'text'])
    expect(viewsFor('text', '<a><b>1</b></a>')).toEqual(['xml', 'text'])
    expect(viewsFor('text', 'plain')).toEqual(['text'])
  })
  it('indents xml', () => {
    expect(prettyXml('<a><b>1</b><c/></a>')).toBe('<a>\n  <b>1</b>\n  <c/>\n</a>')
  })
})
