import { describe, expect, it } from 'vitest'
import { cellNote, formatBytes, gridText, historyStatus, rowsLabel, totalText } from '../src/lib/format'

describe('rowsLabel', () => {
  it('is singular for one row only', () => {
    expect(rowsLabel(1)).toBe('1 row')
    expect(rowsLabel(0)).toBe('0 rows')
    expect(rowsLabel(1200)).toBe('1,200 rows')
  })
})

describe('historyStatus', () => {
  it('maps the core statuses to a tone', () => {
    expect(historyStatus('ok')).toEqual({ label: 'ok', tone: 'ok' })
    expect(historyStatus('failed')).toEqual({ label: 'failed', tone: 'danger' })
    expect(historyStatus('cancelled')).toEqual({ label: 'cancelled', tone: 'muted' })
  })
})

describe('large cells', () => {
  it('says how big a shortened value really is', () => {
    const cell = { kind: 'text', text: 'abc', truncated: true, size: 5_400_000 } as const
    expect(gridText(cell)).toBe('abc … [5.15 MB]')
    expect(cellNote(cell)).toMatch(/first 3 characters of a 5\.15 MB value/)
  })
  it('leaves complete values alone and describes binary ones', () => {
    expect(gridText({ kind: 'text', text: 'abc', truncated: false, size: 3 })).toBe('abc')
    expect(cellNote({ kind: 'text', text: 'abc', truncated: false, size: 3 })).toBeNull()
    expect(cellNote({ kind: 'bytes', previewHex: 'ff00', size: 400_000 })).toMatch(/Binary value of 391 KB.*first 2 bytes/)
  })
  it('formats sizes', () => { expect(formatBytes(900)).toBe('900 B'); expect(formatBytes(2048)).toBe('2.0 KB') })
})

describe('totalText', () => {
  it('says how far a total can be trusted', () => {
    expect(totalText(1, 'exact')).toBe('1 row')
    expect(totalText(1234, 'exact')).toBe('1,234 rows')
    expect(totalText(2_500_000, 'estimate')).toBe('about 2,500,000 rows (estimate)')
    expect(totalText(100_000, 'atLeast')).toBe('at least 100,000 rows')
  })
})
