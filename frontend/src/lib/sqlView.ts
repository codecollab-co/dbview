// Puts a WHERE and an ORDER BY from the result toolbar into the statement a result came from, so the
// server runs the narrowed query again (and the result keeps its source table for editing and cell values).
import { splitStatements } from './sql'
import type { ColumnFilter } from './columnFilter'

/** The typed WHERE and ORDER BY, plus the value filters picked in column headers (each one a ready, quoted condition). */
export type ViewSpec = { readonly where: string; readonly orderBy: string; readonly filters?: readonly ColumnFilter[] }
export const NO_VIEW: ViewSpec = { where: '', orderBy: '', filters: [] }
/** The typed condition and the picked ones joined; every part in parentheses once there is more than one. */
export function whereOf(v: ViewSpec): string {
  const parts = [v.where.trim(), ...(v.filters ?? []).map((f) => f.sql)].filter((p) => p !== '')
  return parts.length > 1 ? parts.map((p) => `(${p})`).join(' and ') : (parts[0] ?? '')
}

type Word = { readonly word: string; readonly at: number; readonly end: number }

/** Words outside quotes, comments and parentheses, lower-cased, with their offsets. */
function topLevelWords(sql: string): readonly Word[] {
  const out: Word[] = []
  let depth = 0
  let i = 0
  while (i < sql.length) {
    const c = sql[i] ?? ''
    const n = sql[i + 1]
    if (c === "'" || c === '"' || c === '`') {
      i++
      while (i < sql.length && !(sql[i] === c && sql[i + 1] !== c)) i += sql[i] === c ? 2 : sql[i] === '\\' && c === "'" ? 2 : 1
      i++
    } else if (c === '-' && n === '-') {
      while (i < sql.length && sql[i] !== '\n') i++
    } else if (c === '/' && n === '*') {
      const end = sql.indexOf('*/', i + 2)
      i = end < 0 ? sql.length : end + 2
    } else if (c === '(') { depth++; i++ }
    else if (c === ')') { depth = Math.max(0, depth - 1); i++ }
    else if (/[A-Za-z_]/.test(c)) {
      const start = i
      while (i < sql.length && /[A-Za-z0-9_$]/.test(sql[i] ?? '')) i++
      if (depth === 0) out.push({ word: sql.slice(start, i).toLowerCase(), at: start, end: i })
    } else i++
  }
  return out
}

/** The last `;` and trailing blanks removed: a view is always one statement. */
const trimStatement = (sql: string): string => sql.trim().replace(/[;\s]+$/, '')

/** An error text when a clause could change more than the filter (a second statement). */
export function viewProblem(v: ViewSpec): string | null {
  for (const part of [v.where, v.orderBy]) {
    if (part.trim() && splitStatements(`select 1 where ${part}`).length !== 1) return 'Remove the semicolon: this bar takes one condition, not a statement.'
  }
  return null
}

/**
 * `sql` with the condition added to its WHERE (the existing one stays, in parentheses) and the ordering replacing its
 * ORDER BY. A statement that is not a plain SELECT (WITH, UNION, ...) is wrapped as a sub-query instead.
 */
export function composeView(sql: string, v: ViewSpec): string {
  const base = trimStatement(sql)
  const where = whereOf(v)
  const order = v.orderBy.trim()
  if (!where && !order) return base
  const words = topLevelWords(base)
  const has = (w: string) => words.find((x) => x.word === w)
  const plain = words[0]?.word === 'select' && has('from') && !words.some((x) => x.word === 'union' || x.word === 'intersect' || x.word === 'except')
  if (!plain) return `select * from (${base}) as dbview_view${where ? `\nwhere ${where}` : ''}${order ? `\norder by ${order}` : ''}`
  const tailAt = words.find((x) => x.word === 'limit' || x.word === 'offset' || x.word === 'fetch' || (x.word === 'for' && x.at > (has('from')?.at ?? 0)))?.at ?? base.length
  const orderAt = words.find((x, i) => x.word === 'order' && words[i + 1]?.word === 'by')
  const afterWhere = words.find((x) => ['group', 'having', 'window', 'order'].includes(x.word) || x.at >= tailAt)?.at ?? base.length
  const whereAt = has('where')
  let text = base
  // Edits go from the end of the text to the start so earlier offsets stay valid.
  if (order) text = orderAt ? `${text.slice(0, orderAt.at)}order by ${order}\n${text.slice(tailAt)}` : `${text.slice(0, tailAt)}\norder by ${order}\n${text.slice(tailAt)}`
  if (where) {
    const stop = Math.min(afterWhere, orderAt && order ? orderAt.at : afterWhere)
    text = whereAt
      ? `${text.slice(0, whereAt.end)} (${text.slice(whereAt.end, stop).trim()}) and (${where})\n${text.slice(stop)}`
      : `${text.slice(0, stop)}\nwhere ${where}\n${text.slice(stop)}`
  }
  return text.trim()
}

/** Database types whose LIMIT and OFFSET work as written here. The others (SQL Server, Oracle) have their own paging syntax. */
const LIMIT_TYPES: ReadonlySet<string> = new Set(['postgres', 'mysql', 'mariadb', 'sqlite'])

/**
 * `sql` cut to `size` rows from row `offset` (0-based), for exporting one page or a selection.
 * A plain SELECT without its own LIMIT gets one; anything else is wrapped as a sub-query. Null when the database has no such LIMIT.
 */
export function rowWindowSql(typeId: string, sql: string, offset: number, size: number): string | null {
  if (!LIMIT_TYPES.has(typeId) || size < 1 || offset < 0) return null
  const base = trimStatement(sql)
  const words = topLevelWords(base)
  const plain = words[0]?.word === 'select' && words.some((w) => w.word === 'from') && !words.some((w) => ['limit', 'offset', 'fetch', 'for', 'union', 'intersect', 'except'].includes(w.word))
  const tail = `limit ${size}${offset > 0 ? ` offset ${offset}` : ''}`
  return plain ? `${base}\n${tail}` : `select * from (${base}\n) as dbview_window\n${tail}`
}
