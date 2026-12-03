import { describe, expect, it } from 'vitest'
import type { Task } from '../src/api/data'
import {
  asExportResult, asImportResult, asRunFileResult, durationLabel, finishedMessage, formatRate, fraction, isInterrupted, mergeLogs, outputPath, progressLabel, resultSummary, rowsPerSecond, runningCount, sortTasks,
} from '../src/features/tasks/model'

const task = (over: Partial<Task> = {}): Task => ({ id: 'a', kind: 'export', title: 'Export orders', state: 'running', progress: { rows: 0, bytes: 0 }, artifacts: [], createdAt: '2026-12-02T10:00:00Z', resumable: false, ...over })

describe('ordering and counts', () => {
  it('puts running first, then queued, paused and the finished, newest first inside a group', () => {
    const list = [
      task({ id: 'old', state: 'succeeded', createdAt: '2026-12-02T09:00:00Z' }), task({ id: 'new', state: 'failed', createdAt: '2026-12-02T11:00:00Z' }),
      task({ id: 'p', state: 'paused' }), task({ id: 'q', state: 'queued' }), task({ id: 'r', state: 'running' }),
    ]
    expect(sortTasks(list).map((t) => t.id)).toEqual(['r', 'q', 'p', 'new', 'old'])
    expect(runningCount(list)).toBe(2)
  })
})

describe('interrupted tasks', () => {
  it('counts a paused task and one that failed because the app closed, only when resumable', () => {
    expect(isInterrupted(task({ state: 'paused', resumable: true }))).toBe(true)
    expect(isInterrupted(task({ state: 'failed', resumable: true, error: { code: 'TASK_FAILED', message: 'The app closed while the task was running' } }))).toBe(true)
    expect(isInterrupted(task({ state: 'failed', resumable: true, error: { code: 'CONSTRAINT_VIOLATION', message: 'Duplicate key' } }))).toBe(false)
    expect(isInterrupted(task({ state: 'paused', resumable: false }))).toBe(false)
  })
})

describe('progress', () => {
  it('computes rows per second from the start, or over the whole run once finished', () => {
    const start = '2026-12-02T10:00:00Z'
    const now = Date.parse(start) + 10_000
    expect(rowsPerSecond(task({ startedAt: start, progress: { rows: 5000, bytes: 0 } }), now)).toBe(500)
    expect(rowsPerSecond(task({ startedAt: start, progress: { rows: 5000, bytes: 0 } }), Date.parse(start) + 500)).toBeNull()
    expect(rowsPerSecond(task({ startedAt: start, finishedAt: '2026-12-02T10:00:05Z', progress: { rows: 5000, bytes: 0 } }), now)).toBe(1000)
    expect(rowsPerSecond(task(), now)).toBeNull()
    expect(formatRate(1234.4)).toBe('1,234 rows/s')
    expect(formatRate(null)).toBe('')
  })
  it('words the progress and clamps the bar', () => {
    expect(progressLabel(task({ progress: { rows: 12000, bytes: 2048, totalRows: 50000, percent: 24 } }))).toBe('12,000 of 50,000 rows (24%) · 2.0 KB')
    expect(progressLabel(task({ progress: { rows: 3, bytes: 0 } }))).toBe('3 rows')
    expect(fraction(task({ progress: { rows: 1, bytes: 0, percent: 250 } }))).toBe(1)
    expect(fraction(task({ progress: { rows: 1, bytes: 0 } }))).toBeNull()
    expect(fraction(task({ state: 'succeeded' }))).toBe(1)
  })
})

describe('messages', () => {
  it('toasts on the end states only', () => {
    expect(finishedMessage(task({ state: 'running' }))).toBeNull()
    expect(finishedMessage(task({ state: 'succeeded' }))).toEqual({ text: 'Export finished: Export orders', tone: 'info' })
    expect(finishedMessage(task({ state: 'failed', kind: 'import', error: { code: 'X', message: 'Row 7: bad date' } }))).toEqual({ text: 'Import failed: Row 7: bad date', tone: 'danger' })
  })
  it('joins log lines without repeating one and keeps the last 500', () => {
    const l = (n: number) => ({ seq: n, at: `t${n}`, level: 'info' as const, line: `l${n}` })
    expect(mergeLogs([l(1), l(2)], [l(2), l(3)]).map((x) => x.seq)).toEqual([1, 2, 3])
    expect(mergeLogs(Array.from({ length: 600 }, (_, i) => l(i)), []).length).toBe(500)
  })
})

describe('results', () => {
  it('reads an export, an import and a SQL file result, and nothing from other shapes', () => {
    expect(asExportResult({ path: '/a.csv', rows: 3, bytes: 20, sha256: 'x', truncated: false, warnings: ['w'] })).toMatchObject({ path: '/a.csv', rows: 3, warnings: ['w'] })
    expect(asExportResult({ rows: 3 })).toBeNull()
    expect(asImportResult({ rows: 10, written: 8, skipped: 1, bad: 1, mode: 'copy', casts: [{ column: 'a', target: 'a', type: 'int', nulls: 0, failed: 1, example: 'x' }] })).toMatchObject({ written: 8, casts: [{ failed: 1, example: 'x' }] })
    expect(asImportResult('nope')).toBeNull()
    expect(asRunFileResult({ statements: 5, failed: 1, errors: [{ statement: 3, line: 9, code: 'SYNTAX_ERROR', message: 'bad', sql: 'x' }] })?.errors[0]?.line).toBe(9)
  })
  it('summarises each kind in one line', () => {
    expect(resultSummary(task({ result: { path: '/a', rows: 2000, bytes: 4096, sha256: '', truncated: false, warnings: [] } }))).toBe('2,000 rows written (4.0 KB)')
    expect(resultSummary(task({ kind: 'import', result: { rows: 10, written: 0, skipped: 0, bad: 0, dryRun: true } }))).toBe('Dry run: 10 rows read, nothing written')
    expect(resultSummary(task({ kind: 'import', result: { rows: 10, written: 8, skipped: 1, bad: 1 } }))).toBe('8 of 10 rows written, 1 skipped, 1 rejected')
    expect(resultSummary(task({ kind: 'run-file', result: { statements: 40, failed: 2, skipped: 0 } }))).toBe('40 statements, 2 failed')
    expect(resultSummary(task())).toBe('')
  })
  it('finds the output file', () => {
    expect(outputPath(task({ artifacts: [{ kind: 'rejects', path: '/r' }, { kind: 'output', path: '/o' }] }))).toBe('/o')
    expect(outputPath(task())).toBeNull()
  })
})

describe('durationLabel', () => {
  const at = (ms: number): string => new Date(Date.parse('2026-12-03T10:00:00Z') + ms).toISOString()
  const start = at(0)
  it('is empty before the task started', () => { expect(durationLabel({}, Date.now())).toBe('') })
  it('reads milliseconds, seconds, minutes and hours', () => {
    expect(durationLabel({ startedAt: start, finishedAt: at(850) }, 0)).toBe('850 ms')
    expect(durationLabel({ startedAt: start, finishedAt: at(12_400) }, 0)).toBe('12 s')
    expect(durationLabel({ startedAt: start, finishedAt: at(185_000) }, 0)).toBe('3 min 5 s')
    expect(durationLabel({ startedAt: start, finishedAt: at(3_720_000) }, 0)).toBe('1 h 2 min')
  })
  it('counts up to now while the task runs', () => { expect(durationLabel({ startedAt: start }, Date.parse(start) + 7000)).toBe('7 s') })
})
