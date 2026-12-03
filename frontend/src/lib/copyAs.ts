// Text formats for copying a block of grid cells. Pure so they can be tested without a canvas.
import type { Cell, ColumnInfo, Row } from '../api/types'
import { cellText, tsv } from './format'

export type CopyFormat = 'tsv' | 'tsv-headers' | 'csv' | 'json' | 'markdown' | 'in-list'

export const COPY_FORMATS: readonly { readonly id: CopyFormat; readonly label: string }[] = [
  { id: 'tsv', label: 'Copy' },
  { id: 'tsv-headers', label: 'Copy with headers' },
  { id: 'csv', label: 'Copy as CSV' },
  { id: 'json', label: 'Copy as JSON' },
  { id: 'markdown', label: 'Copy as Markdown table' },
  { id: 'in-list', label: 'Copy first column as IN (…) list' },
]

const plain = (c: Cell | undefined): string => (!c || c.kind === 'null' ? '' : cellText(c))
const csvField = (s: string): string => (/[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s)

function jsonValue(c: Cell | undefined): unknown {
  if (!c || c.kind === 'null') return null
  if (c.kind === 'bool') return c.value
  if (c.kind === 'int') { const n = Number(c.text); return Number.isSafeInteger(n) ? n : c.text } // big integers stay exact as text
  if (c.kind === 'float') { const n = Number(c.text); return Number.isFinite(n) ? n : c.text }
  if (c.kind === 'json') { try { return JSON.parse(c.text) as unknown } catch { return c.text } }
  return cellText(c)
}

const sqlLiteral = (c: Cell | undefined): string => {
  if (!c || c.kind === 'null') return 'NULL'
  if (c.kind === 'int' || c.kind === 'float' || c.kind === 'decimal') return Number.isFinite(Number(c.text)) ? c.text : `'${c.text.replaceAll("'", "''")}'`
  if (c.kind === 'bool') return c.value ? 'TRUE' : 'FALSE'
  return `'${cellText(c).replaceAll("'", "''")}'`
}

export function formatCopy(format: CopyFormat, columns: readonly Pick<ColumnInfo, 'name'>[], rows: readonly Row[]): string {
  switch (format) {
    case 'tsv': return tsv(rows)
    case 'tsv-headers': return `${columns.map((c) => c.name).join('\t')}\n${tsv(rows)}`
    case 'csv': return [columns.map((c) => csvField(c.name)).join(','), ...rows.map((r) => columns.map((_, i) => csvField(plain(r[i]))).join(','))].join('\n')
    case 'json': return JSON.stringify(rows.map((r) => Object.fromEntries(columns.map((c, i) => [c.name, jsonValue(r[i])]))), null, 2)
    case 'markdown': {
      const esc = (s: string) => s.replaceAll('|', '\\|').replace(/[\r\n]+/g, ' ')
      return [`| ${columns.map((c) => esc(c.name)).join(' | ')} |`, `| ${columns.map(() => '---').join(' | ')} |`, ...rows.map((r) => `| ${columns.map((_, i) => esc(plain(r[i]))).join(' | ')} |`)].join('\n')
    }
    case 'in-list': return `(${rows.map((r) => sqlLiteral(r[0])).join(', ')})`
  }
}
