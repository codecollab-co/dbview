import { formatDuration, rowsLabel } from '../../lib/format'
import type { ResultModel } from './resultModel'

export type OutputStatus = 'waiting' | 'running' | 'done' | 'failed' | 'cancelled'
/** One line of a console's output log: what a statement did, as text a person can scan. */
export type OutputRow = {
  readonly id: string
  readonly index: string
  readonly sql: string
  readonly status: OutputStatus
  /** Rows of a query (with "+" while more are on the server) or rows affected by a change. */
  readonly rows: string
  readonly time: string
  readonly error: string
}

const STATUS: Readonly<Record<ResultModel['state']['status'], OutputStatus>> = { queued: 'waiting', running: 'running', done: 'done', failed: 'failed', cancelled: 'cancelled' }

/** A paged result shows the rows of its first page (more wait on the server); a streamed one the rows it received. */
export function outputRow(m: ResultModel): OutputRow {
  const st = m.state
  const base = { id: m.id, index: String(m.info?.statementIndex ?? ''), sql: (m.info?.sql ?? '').replace(/\s+/g, ' ').trim(), status: STATUS[st.status] }
  if (st.status === 'done') {
    const rows = m.hasRows ? `${rowsLabel(m.mode === 'paged' ? m.rowCount : (st.rowCount ?? m.rowCount))}${m.hasMore ? '+' : ''}` : st.rowsAffected !== null ? `${st.rowsAffected.toLocaleString('en-US')} affected` : ''
    return { ...base, rows, time: formatDuration(st.durationMs), error: '' }
  }
  if (st.status === 'failed') return { ...base, rows: '', time: '', error: `${st.error.code}: ${st.error.message}` }
  return { ...base, rows: m.hasRows ? rowsLabel(m.rowCount) : '', time: '', error: '' }
}
