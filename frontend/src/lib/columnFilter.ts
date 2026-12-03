// The WHERE and ORDER BY fragments of a column header: a value list and a sort direction become SQL the core runs again.
// Values never travel as typed text: they are quoted here for the database type, and numbers are only written bare when they are plain numbers.
import type { CellKind } from '../api/types'
import { quote } from './sql'

export type SortDir = 'asc' | 'desc'
/** One picked set of values of one column. A `null` value stands for SQL NULL. */
/** A value as the core reports it: numbers, booleans and text keep their type; NULL is `null`. */
export type Scalar = string | number | boolean
/** `picked` is what the person ticked (to show it again); `sql` is the condition it became. */
export type ColumnFilter = { readonly column: string; readonly sql: string; readonly label: string; readonly picked: readonly (Scalar | null)[] }

const NUMBER = /^-?\d+(\.\d+)?$/
const backslash = (typeId: string): boolean => typeId === 'mysql' || typeId === 'mariadb'

/** A text as an SQL string literal: quotes doubled, and backslashes too where the database reads them as escapes. */
export function quoteLiteral(typeId: string, text: string): string {
  if (text.includes('\0')) throw new Error('A value with a NUL character cannot be used as a filter.')
  const body = text.replaceAll("'", "''")
  return `'${backslash(typeId) ? body.replaceAll('\\', '\\\\') : body}'`
}

const isNumeric = (kind: CellKind): boolean => kind === 'int' || kind === 'decimal' || kind === 'float'

/** The condition for "the column is one of these values" (NULL means IS NULL). Empty picks give no condition. */
export function filterClause(typeId: string, column: { readonly name: string; readonly kind: CellKind }, picked: readonly (Scalar | null)[]): ColumnFilter | null {
  if (picked.length === 0) return null
  const name = quote(typeId, column.name)
  const values = picked.filter((v): v is Scalar => v !== null).map(String)
  const literal = (v: string) => (isNumeric(column.kind) && NUMBER.test(v)) || (column.kind === 'bool' && (v === 'true' || v === 'false')) ? v : quoteLiteral(typeId, v)
  const parts: string[] = []
  if (values.length === 1) parts.push(`${name} = ${literal(values[0] ?? '')}`)
  else if (values.length > 1) parts.push(`${name} in (${values.map(literal).join(', ')})`)
  if (picked.includes(null)) parts.push(`${name} is null`)
  const sql = parts.length === 1 ? (parts[0] ?? '') : `(${parts.join(' or ')})`
  const shown = picked.map((v) => (v === null ? 'NULL' : String(v)))
  const label = `${column.name}: ${shown.length > 3 ? `${shown.slice(0, 3).join(', ')} and ${shown.length - 3} more` : shown.join(', ')}`
  return { column: column.name, sql, label, picked }
}

/** `col asc` for the ORDER BY box; the same text is used to read the active sort back from a view. */
export const orderByOf = (typeId: string, column: string, dir: SortDir): string => `${quote(typeId, column)} ${dir}`

/** The next state when the sort icon of a column is clicked: ascending, then descending, then none. */
export function nextSort(current: SortDir | null): SortDir | null {
  return current === null ? 'asc' : current === 'asc' ? 'desc' : null
}

/** The sort a view's ORDER BY text stands for, when it is exactly one of the texts `orderByOf` writes. */
export function sortOfOrderBy(typeId: string, orderBy: string, columns: readonly { readonly name: string }[]): { readonly col: number; readonly dir: SortDir } | null {
  const text = orderBy.trim().toLowerCase()
  if (text === '') return null
  for (const [col, c] of columns.entries()) {
    for (const dir of ['asc', 'desc'] as const) if (orderByOf(typeId, c.name, dir).toLowerCase() === text) return { col, dir }
  }
  return null
}
