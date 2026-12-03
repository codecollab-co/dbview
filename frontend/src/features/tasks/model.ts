// Pure logic of the task center: ordering, what counts as interrupted, rates, and reading the free-form result.
import type { Task, TaskLogLine, TaskState } from '../../api/data'
import { formatBytes } from '../../lib/format'

const LIVE: readonly TaskState[] = ['queued', 'running']
export const isLive = (t: Task): boolean => LIVE.includes(t.state)
export const isEnded = (t: Task): boolean => t.state === 'succeeded' || t.state === 'failed' || t.state === 'cancelled'

/** Left behind when the app closed: paused by the quit action, or failed because the process died. These get a Resume button on restart. */
export const isInterrupted = (t: Task): boolean => t.resumable && (t.state === 'paused' || (t.state === 'failed' && /app closed/i.test(t.error?.message ?? '')))

/** Running first, then queued and paused, then the finished ones, newest first inside each group. */
export function sortTasks(items: readonly Task[]): readonly Task[] {
  const rank = (t: Task): number => (t.state === 'running' ? 0 : t.state === 'queued' ? 1 : t.state === 'paused' ? 2 : 3)
  return [...items].sort((a, b) => rank(a) - rank(b) || b.createdAt.localeCompare(a.createdAt))
}

export const runningCount = (items: readonly Task[]): number => items.filter(isLive).length

/** Rows per second since the task started (or over its whole run once it ended); null while it is too early to say. */
export function rowsPerSecond(t: Task, now: number): number | null {
  if (!t.startedAt) return null
  const end = t.finishedAt ? Date.parse(t.finishedAt) : now
  const secs = (end - Date.parse(t.startedAt)) / 1000
  return secs >= 1 && t.progress.rows > 0 ? t.progress.rows / secs : null
}

/** How long a task ran: "850 ms", "12 s", "3 min 5 s", "1 h 2 min"; for one that still runs, up to `now`. Empty before it started. */
export function durationLabel(t: Pick<Task, 'startedAt' | 'finishedAt'>, now: number): string {
  if (!t.startedAt) return ''
  const ms = Math.max(0, (t.finishedAt ? Date.parse(t.finishedAt) : now) - Date.parse(t.startedAt))
  if (ms < 1000) return `${Math.round(ms)} ms`
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`
}

export const formatRate = (r: number | null): string => (r === null ? '' : `${Math.round(r).toLocaleString('en-US')} rows/s`)

/** "12,000 of 50,000 rows (24%)", or just the rows when the total is not known. */
export function progressLabel(t: Task): string {
  const { rows, bytes, totalRows, percent } = t.progress
  const rowsText = totalRows ? `${rows.toLocaleString('en-US')} of ${totalRows.toLocaleString('en-US')} rows` : `${rows.toLocaleString('en-US')} rows`
  const pct = percent !== undefined ? ` (${Math.round(percent)}%)` : ''
  return `${rowsText}${pct}${bytes > 0 ? ` · ${formatBytes(bytes)}` : ''}`
}

/** The bar fraction 0..1, or null when the task has no known total (the bar then shows motion only while it runs). */
export const fraction = (t: Task): number | null => (t.state === 'succeeded' ? 1 : t.progress.percent !== undefined ? Math.min(1, Math.max(0, t.progress.percent / 100)) : null)

export const STATE_LABEL: Readonly<Record<TaskState, string>> = { queued: 'Queued', running: 'Running', paused: 'Paused', succeeded: 'Done', failed: 'Failed', cancelled: 'Cancelled' }
export const KIND_LABEL: Readonly<Record<string, string>> = { export: 'Export', import: 'Import', 'run-file': 'SQL file', testdata: 'Test data' }

/** The toast for a task that just ended; null for the states that need no message. */
export function finishedMessage(t: Task): { readonly text: string; readonly tone: 'info' | 'danger' } | null {
  const what = KIND_LABEL[t.kind] ?? 'Task'
  if (t.state === 'succeeded') return { text: `${what} finished: ${t.title}`, tone: 'info' }
  if (t.state === 'failed') return { text: `${what} failed: ${t.error?.message ?? t.title}`, tone: 'danger' }
  if (t.state === 'cancelled') return { text: `${what} cancelled: ${t.title}`, tone: 'info' }
  return null
}

/** Joins log lines from the log call and from live events without repeating one; keeps the last 500. */
export function mergeLogs(a: readonly TaskLogLine[], b: readonly TaskLogLine[]): readonly TaskLogLine[] {
  const seen = new Set(a.map((l) => `${l.at}|${l.line}`))
  const out = [...a, ...b.filter((l) => !seen.has(`${l.at}|${l.line}`))]
  return out.slice(-500)
}

const rec = (v: unknown): Record<string, unknown> | null => (typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : null)
const strs = (v: unknown): readonly string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])

export type ExportResult = { readonly path: string; readonly rows: number; readonly bytes: number; readonly sha256: string; readonly truncated: boolean; readonly warnings: readonly string[] }
export type CastRow = { readonly column: string; readonly target: string; readonly type: string; readonly nulls: number; readonly failed: number; readonly example?: string }
export type ImportResult = {
  readonly rows: number; readonly written: number; readonly skipped: number; readonly bad: number; readonly dryRun: boolean; readonly created: boolean
  readonly createSql?: string; readonly mode: string; readonly casts: readonly CastRow[]; readonly rejectsPath?: string; readonly warnings: readonly string[]
}
export type RunFileError = { readonly statement: number; readonly line: number; readonly code: string; readonly message: string; readonly sql: string }
export type RunFileResult = { readonly statements: number; readonly failed: number; readonly skipped: number; readonly rowsAffected: number; readonly errors: readonly RunFileError[]; readonly warnings: readonly string[] }

export function asExportResult(v: unknown): ExportResult | null {
  const r = rec(v)
  if (!r || typeof r['path'] !== 'string') return null
  return { path: r['path'], rows: Number(r['rows'] ?? 0), bytes: Number(r['bytes'] ?? 0), sha256: String(r['sha256'] ?? ''), truncated: Boolean(r['truncated']), warnings: strs(r['warnings']) }
}

/** The result of a test data task: how many rows were asked for and how many are written. */
export function asGenerateResult(v: unknown): { readonly rows: number; readonly written: number } | null {
  const r = rec(v)
  return r && typeof r['rows'] === 'number' && typeof r['written'] === 'number' ? { rows: r['rows'], written: r['written'] } : null
}

export function asImportResult(v: unknown): ImportResult | null {
  const r = rec(v)
  if (!r || typeof r['rows'] !== 'number' || typeof r['written'] !== 'number') return null
  const casts = Array.isArray(r['casts']) ? r['casts'].flatMap((c): CastRow[] => {
    const x = rec(c)
    return x ? [{ column: String(x['column'] ?? ''), target: String(x['target'] ?? ''), type: String(x['type'] ?? ''), nulls: Number(x['nulls'] ?? 0), failed: Number(x['failed'] ?? 0), ...(typeof x['example'] === 'string' ? { example: x['example'] } : {}) }] : []
  }) : []
  return {
    rows: r['rows'], written: r['written'], skipped: Number(r['skipped'] ?? 0), bad: Number(r['bad'] ?? 0), dryRun: Boolean(r['dryRun']), created: Boolean(r['created']),
    ...(typeof r['createSql'] === 'string' ? { createSql: r['createSql'] } : {}), mode: String(r['mode'] ?? ''), casts, ...(typeof r['rejectsPath'] === 'string' ? { rejectsPath: r['rejectsPath'] } : {}), warnings: strs(r['warnings']),
  }
}

export function asRunFileResult(v: unknown): RunFileResult | null {
  const r = rec(v)
  if (!r || typeof r['statements'] !== 'number') return null
  const errors = Array.isArray(r['errors']) ? r['errors'].flatMap((e): RunFileError[] => {
    const x = rec(e)
    return x ? [{ statement: Number(x['statement'] ?? 0), line: Number(x['line'] ?? 0), code: String(x['code'] ?? ''), message: String(x['message'] ?? ''), sql: String(x['sql'] ?? '') }] : []
  }) : []
  return { statements: r['statements'], failed: Number(r['failed'] ?? 0), skipped: Number(r['skipped'] ?? 0), rowsAffected: Number(r['rowsAffected'] ?? 0), errors, warnings: strs(r['warnings']) }
}

/** One line about the outcome of a finished task, from its result. */
export function resultSummary(t: Task): string {
  if (t.kind === 'export') { const r = asExportResult(t.result); return r ? `${r.rows.toLocaleString('en-US')} rows written (${formatBytes(r.bytes)})` : '' }
  if (t.kind === 'import') {
    const r = asImportResult(t.result)
    if (!r) return ''
    const head = r.dryRun ? `Dry run: ${r.rows.toLocaleString('en-US')} rows read, nothing written` : `${r.written.toLocaleString('en-US')} of ${r.rows.toLocaleString('en-US')} rows written`
    return [head, r.skipped > 0 ? `${r.skipped} skipped` : '', r.bad > 0 ? `${r.bad} rejected` : ''].filter(Boolean).join(', ')
  }
  if (t.kind === 'testdata') { const r = asGenerateResult(t.result); return r ? `${r.written.toLocaleString('en-US')} of ${r.rows.toLocaleString('en-US')} rows written` : '' }
  const r = asRunFileResult(t.result)
  return r ? `${r.statements.toLocaleString('en-US')} statements, ${r.failed} failed${r.skipped > 0 ? `, ${r.skipped} skipped` : ''}` : ''
}

/** The path of the file a finished task is about: the export output, or the SQL file itself is not stored, so only artifacts count. */
export const outputPath = (t: Task): string | null => t.artifacts.find((a) => a.kind === 'output')?.path ?? null
