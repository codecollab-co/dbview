import { describe, expect, it } from 'vitest'
import type { Row } from '../src/api/types'
import { formatCopy } from '../src/lib/copyAs'

const cols = [{ name: 'a' }, { name: 'b' }]
const rows: readonly Row[] = [
  [{ kind: 'int', text: '3' }, { kind: 'text', text: "it's, \"three\"", truncated: false, size: 12 }],
  [{ kind: 'int', text: '4' }, { kind: 'null' }],
]

describe('formatCopy', () => {
  it('writes TSV with and without headers', () => {
    expect(formatCopy('tsv', cols, rows)).toBe('3\tit\'s, "three"\n4\t')
    expect(formatCopy('tsv-headers', cols, rows).split('\n')[0]).toBe('a\tb')
  })
  it('quotes CSV fields that need it', () => {
    expect(formatCopy('csv', cols, rows)).toBe('a,b\n3,"it\'s, ""three"""\n4,')
  })
  it('writes JSON objects with real nulls and numbers', () => {
    expect(JSON.parse(formatCopy('json', cols, rows))).toEqual([{ a: 3, b: 'it\'s, "three"' }, { a: 4, b: null }])
  })
  it('keeps integers beyond 2^53 exact', () => {
    const big: readonly Row[] = [[{ kind: 'int', text: '9007199254740993' }]]
    expect(JSON.parse(formatCopy('json', [{ name: 'n' }], big))).toEqual([{ n: '9007199254740993' }])
  })
  it('escapes pipes in Markdown', () => {
    expect(formatCopy('markdown', [{ name: 'x' }], [[{ kind: 'text', text: 'a|b', truncated: false, size: 3 }]])).toBe('| x |\n| --- |\n| a\\|b |')
  })
  it('builds an IN list with quoted strings and NULL', () => {
    expect(formatCopy('in-list', cols, rows)).toBe('(3, 4)')
    expect(formatCopy('in-list', [{ name: 'b' }], rows.map((r) => [r[1] ?? { kind: 'null' as const }]))).toBe("('it''s, \"three\"', NULL)")
  })
})
