import { describe, expect, it } from 'vitest'
import { lineDiff, rowMarker, sideBySide, splitLines } from '../src/features/compare/lineDiff'

const sides = (a: string, b: string) => lineDiff(splitLines(a), splitLines(b)).map((o) => `${o.side[0]}:${o.text}`)

describe('lineDiff', () => {
  it('marks equal text as common lines only', () => {
    expect(sides('a\nb', 'a\nb')).toEqual(['b:a', 'b:b'])
  })
  it('finds a line only on the left and a line only on the right', () => {
    expect(sides('a\nb\nc', 'a\nc\nd')).toEqual(['b:a', 'l:b', 'b:c', 'r:d'])
  })
  it('keeps the longest common subsequence in the middle', () => {
    expect(sides('x\na\ny\nb\nz', 'a\nb')).toEqual(['l:x', 'b:a', 'l:y', 'b:b', 'l:z'])
  })
  it('handles empty sides', () => {
    expect(sides('', 'a')).toEqual(['r:a'])
    expect(sides('a', '')).toEqual(['l:a'])
    expect(sides('', '')).toEqual([])
  })
  it('treats CRLF like LF', () => {
    expect(sides('a\r\nb', 'a\nb')).toEqual(['b:a', 'b:b'])
  })
  it('does not blow up on large unrelated texts', () => {
    const a = Array.from({ length: 3000 }, (_, i) => `a${i}`)
    const b = Array.from({ length: 3000 }, (_, i) => `b${i}`)
    const ops = lineDiff(a, b)
    expect(ops).toHaveLength(6000)
    expect(ops.every((o) => o.side !== 'both')).toBe(true)
  })
})

describe('sideBySide', () => {
  it('pairs a replaced line as changed', () => {
    const rows = sideBySide('create view v as\nselect 1', 'create view v as\nselect 2')
    expect(rows.map((r) => r.kind)).toEqual(['same', 'changed'])
    expect(rows[1]).toEqual({ kind: 'changed', left: 'select 1', right: 'select 2' })
  })
  it('leaves extra lines of the longer side unpaired', () => {
    const rows = sideBySide('a\nb\nc', 'a\nx')
    expect(rows.map((r) => r.kind)).toEqual(['same', 'changed', 'left'])
    expect(rows[2]).toEqual({ kind: 'left', left: 'c', right: null })
  })
  it('a line only in the target has no left text', () => {
    expect(sideBySide('', 'only')).toEqual([{ kind: 'right', left: null, right: 'only' }])
  })
  it('uses a text marker for every kind', () => {
    expect(['same', 'left', 'right', 'changed'].map((k) => rowMarker(k as 'same'))).toEqual([' ', '+', '-', '~'])
  })
})
