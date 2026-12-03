import type { Cell } from '../api/types'

export function cellText(c: Cell): string {
  switch (c.kind) {
    case 'null': return 'NULL'
    case 'bool': return c.value ? 'true' : 'false'
    case 'int': case 'float': case 'decimal': case 'text': case 'time': case 'json': case 'other': return c.text
    case 'bytes': return `\\x${c.previewHex}${c.size > c.previewHex.length / 2 ? '…' : ''}`
  }
}

/** Text that may be shortened by the core, so the cell viewer fetches the full value. */
export const isLarge = (c: Cell): boolean => (c.kind === 'text' && c.truncated) || (c.kind === 'text' && c.text.length > 200) || c.kind === 'json' || c.kind === 'bytes'

export const isNumeric = (c: Cell): boolean => c.kind === 'int' || c.kind === 'float' || c.kind === 'decimal'

export function formatDuration(ms: number): string {
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`
  return `${(n / (1024 * 1024)).toFixed(n < 10 * 1024 * 1024 ? 2 : 1)} MB`
}

/** What the grid draws: the text, and for a value the core shortened, its real size so it is not mistaken for the whole value. */
export const gridText = (c: Cell): string => (c.kind === 'text' && c.truncated ? `${c.text} … [${formatBytes(c.size)}]` : cellText(c))

/** Banner for the cell viewer when the shown text is not the whole value; null when it is complete. */
export function cellNote(c: Cell): string | null {
  const n = (v: number) => v.toLocaleString('en-US')
  if (c.kind === 'text' && c.truncated) return `Showing the first ${n(c.text.length)} characters of a ${formatBytes(c.size)} value. The core sends a shortened copy and the full value cannot be fetched yet.`
  if (c.kind === 'bytes') return `Binary value of ${formatBytes(c.size)}. ${c.size > c.previewHex.length / 2 ? `Showing the first ${n(c.previewHex.length / 2)} bytes as hex.` : 'Shown as hex.'}`
  return null
}

/** "1 row", "2 rows". */
export const rowsLabel = (n: number): string => `${n.toLocaleString('en-US')} row${n === 1 ? '' : 's'}`

export type HistoryTone = 'ok' | 'danger' | 'muted'
/** The core records `ok`, `failed` and `cancelled`; a stopped statement is not an error, so it stays grey. */
export function historyStatus(status: string): { readonly label: string; readonly tone: HistoryTone } {
  if (status === 'ok' || status === 'done') return { label: 'ok', tone: 'ok' }
  if (status === 'cancelled') return { label: 'cancelled', tone: 'muted' }
  return { label: status, tone: 'danger' }
}

export function tsv(rows: readonly (readonly Cell[])[]): string {
  return rows.map((r) => r.map((c) => (c.kind === 'null' ? '' : cellText(c)).replace(/[\t\r\n]+/g, ' ')).join('\t')).join('\n')
}

/** The total of a counted result: exact, an estimate or a lower bound. */
/** The "Total" of a table toolbar: exact, an estimate (~) or a lower bound (+). */
export function totalLabel(count: number, precision: 'exact' | 'estimate' | 'atLeast'): string {
  const n = count.toLocaleString('en-US')
  return `Total: ${precision === 'exact' ? n : precision === 'estimate' ? `~${n}` : `${n}+`}`
}

export function totalText(count: number, precision: 'exact' | 'estimate' | 'atLeast'): string {
  const n = count.toLocaleString('en-US')
  const rows = `${count === 1 ? 'row' : 'rows'}`
  return precision === 'exact' ? `${n} ${rows}` : precision === 'estimate' ? `about ${n} rows (estimate)` : `at least ${n} rows`
}
