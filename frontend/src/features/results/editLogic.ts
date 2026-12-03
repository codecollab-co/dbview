// The pure part of editing a result: what the user changed (`Staged`), how it becomes the core's changes,
// and how to bring the core's staged list in line with ours. The class that talks to the core is editModel.ts.
import type { Cell, ColumnInfo, Row } from '../../api/types'
import type { EditChange, JsonValue } from '../../api/work'
import { cellText } from '../../lib/format'

export type NewValue = { readonly kind: 'value'; readonly cell: Cell } | { readonly kind: 'default' }
export type Staged =
  | { readonly kind: 'update'; readonly row: number; readonly set: ReadonlyMap<number, NewValue> }
  | { readonly kind: 'delete'; readonly row: number }
  | { readonly kind: 'insert'; readonly values: ReadonlyMap<number, NewValue> }

export const DEFAULT_VALUE: NewValue = { kind: 'default' }
export const NULL_VALUE: NewValue = { kind: 'value', cell: { kind: 'null' } }

/** A cell as the core wants it in a change: NULL, a boolean, JSON, `\x` hex for bytes, otherwise text (the core types it). */
export function cellToJson(c: Cell): JsonValue {
  switch (c.kind) {
    case 'null': return null
    case 'bool': return c.value
    case 'json': { try { return JSON.parse(c.text) as JsonValue } catch { return c.text } }
    case 'bytes': return `\\x${c.previewHex}`
    case 'int': case 'float': case 'decimal': case 'text': case 'time': case 'other': return c.text
  }
}
/** Whether the cell holds the whole value (a shortened copy cannot be compared or sent back). */
export const isWhole = (c: Cell): boolean => (c.kind === 'text' ? !c.truncated : c.kind === 'bytes' ? c.size <= c.previewHex.length / 2 : true)

const newValueJson = (v: NewValue): JsonValue => (v.kind === 'default' ? { $default: true } : cellToJson(v.cell))

/** What the user typed in a cell of this column, as a cell. `NULL` is a separate action, so empty text stays empty text. */
export function inputToCell(col: Pick<ColumnInfo, 'kind' | 'typeName'>, text: string): Cell {
  const t = text.trim()
  switch (col.kind) {
    case 'bool': return { kind: 'bool', value: /^(true|t|yes|y|1)$/i.test(t) }
    case 'int': case 'float': case 'decimal': return { kind: col.kind, text: t }
    case 'json': return { kind: 'json', text }
    case 'time': return { kind: 'time', text: t }
    case 'bytes': return { kind: 'bytes', previewHex: t.replace(/^\\x/, ''), size: t.replace(/^\\x/, '').length / 2 }
    default: return col.typeName.endsWith('[]') ? { kind: 'json', text } : { kind: 'text', text, truncated: false, size: text.length }
  }
}

const sourceName = (c: ColumnInfo | undefined): string => c?.sourceName || c?.name || ''

/** Stable JSON text of a value, for comparing changes whatever the key order. */
export function stable(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(stable).join(',')}]`
  if (v !== null && typeof v === 'object') return `{${Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, x]) => `${JSON.stringify(k)}:${stable(x)}`).join(',')}}`
  return JSON.stringify(v) ?? 'null'
}

export type ChangeContext = {
  readonly columns: readonly ColumnInfo[]
  readonly keyColumns: readonly string[]
  /** The row as the core sent it (no edits applied), by absolute row number. */
  readonly rawRow: (abs: number) => Row | undefined
}
export type ChangeOrProblem = { readonly change: EditChange } | { readonly problem: string }

/** The core's change for one staged item; a problem when the row or its key is not available. */
export function toChange(s: Staged, ctx: ChangeContext): ChangeOrProblem {
  if (s.kind === 'insert') return { change: { op: 'insert', set: Object.fromEntries([...s.values].map(([c, v]) => [sourceName(ctx.columns[c]), newValueJson(v)])) } }
  const row = ctx.rawRow(s.row)
  if (!row) return { problem: `Row ${s.row + 1} is not loaded any more.` }
  const key: Record<string, JsonValue> = {}
  for (const name of ctx.keyColumns) {
    const i = ctx.columns.findIndex((c) => sourceName(c) === name)
    const cell = row[i]
    if (i < 0 || !cell) return { problem: `The key column ${name} is not in the result. Select it too (or select * from the table) to edit rows.` }
    if (!isWhole(cell)) return { problem: `The key column ${name} holds a shortened value, so the row cannot be found again.` }
    key[name] = cellToJson(cell)
  }
  if (s.kind === 'delete') return { change: { op: 'delete', key } }
  const old: Record<string, JsonValue> = {}
  for (const c of s.set.keys()) {
    const cell = row[c]
    if (cell && isWhole(cell)) old[sourceName(ctx.columns[c])] = cellToJson(cell)
  }
  return { change: { op: 'update', key, old, set: Object.fromEntries([...s.set].map(([c, v]) => [sourceName(ctx.columns[c]), newValueJson(v)])) } }
}

/** Changes to send so the core's staged list `server` becomes `want`: unstage from the end down to `keep`, then stage `stage`. */
export function diffChanges(server: readonly EditChange[], want: readonly EditChange[]): { readonly keep: number; readonly stage: readonly EditChange[] } {
  let keep = 0
  while (keep < server.length && keep < want.length && stable(server[keep]) === stable(want[keep])) keep++
  return { keep, stage: want.slice(keep) }
}

// ---- edits of the staged list (each returns a new list) ----
const sameValue = (a: NewValue, orig: Cell | undefined): boolean => a.kind === 'value' && orig !== undefined && stable(cellToJson(a.cell)) === stable(cellToJson(orig))

/** Sets one cell of a loaded row. Setting it back to what it was removes the change; a deleted row ignores it. */
export function setCell(list: readonly Staged[], row: number, col: number, value: NewValue, orig: Cell | undefined): readonly Staged[] {
  const at = list.findIndex((s) => s.kind !== 'insert' && s.row === row)
  const cur = list[at]
  if (cur?.kind === 'delete') return list
  const set = new Map(cur?.kind === 'update' ? cur.set : [])
  if (sameValue(value, orig)) set.delete(col)
  else set.set(col, value)
  const next: Staged | null = set.size === 0 ? null : { kind: 'update', row, set }
  if (at < 0) return next ? [...list, next] : list
  return next ? list.map((s, i) => (i === at ? next : s)) : list.filter((_, i) => i !== at)
}

/** Sets one cell of the k-th pending insert (0-based among inserts). */
export function setInsertCell(list: readonly Staged[], k: number, col: number, value: NewValue): readonly Staged[] {
  let n = -1
  return list.map((s) => {
    if (s.kind !== 'insert') return s
    n++
    return n === k ? { kind: 'insert', values: new Map(s.values).set(col, value) } : s
  })
}

export const addInsert = (list: readonly Staged[], values: ReadonlyMap<number, NewValue> = new Map()): readonly Staged[] => [...list, { kind: 'insert', values }]
export const insertCount = (list: readonly Staged[]): number => list.filter((s) => s.kind === 'insert').length

/** Marks loaded rows for deletion; a pending insert (a row at or after `baseCount`) is simply dropped. */
export function deleteRows(list: readonly Staged[], rows: readonly number[], baseCount: number): readonly Staged[] {
  const loaded = rows.filter((r) => r < baseCount)
  const drop = new Set(rows.filter((r) => r >= baseCount).map((r) => r - baseCount))
  let k = -1
  const kept = list.filter((s) => {
    if (s.kind === 'insert') { k++; return !drop.has(k) }
    return !loaded.includes(s.row)
  })
  return [...kept, ...loaded.filter((r) => !list.some((s) => s.kind === 'delete' && s.row === r)).map((row): Staged => ({ kind: 'delete', row }))]
}

/** Row `i` of the shown rows: a loaded row with its pending values, or a pending insert (rows past `baseCount`). */
export function shownRow(list: readonly Staged[], columns: readonly ColumnInfo[], i: number, baseCount: number, raw: (i: number) => Row | undefined): Row | undefined {
  if (i < baseCount) {
    const r = raw(i)
    const u = list.find((s) => s.kind === 'update' && s.row === i)
    if (!r || u?.kind !== 'update') return r
    return r.map((cell, c) => { const v = u.set.get(c); return v ? (v.kind === 'default' ? defaultCell() : v.cell) : cell })
  }
  const ins = list.filter((s) => s.kind === 'insert')[i - baseCount]
  if (ins?.kind !== 'insert') return undefined
  return columns.map((_, c) => { const v = ins.values.get(c); return v ? (v.kind === 'default' ? defaultCell() : v.cell) : defaultCell() })
}
export const defaultCell = (): Cell => ({ kind: 'other', text: 'DEFAULT', typeName: 'default' })

export type RowTone = 'deleted' | 'inserted'
export function rowTone(list: readonly Staged[], i: number, baseCount: number): RowTone | undefined {
  if (i >= baseCount) return 'inserted'
  return list.some((s) => s.kind === 'delete' && s.row === i) ? 'deleted' : undefined
}
export function isCellEdited(list: readonly Staged[], row: number, col: number, baseCount: number): boolean {
  if (row < baseCount) return list.some((s) => s.kind === 'update' && s.row === row && s.set.has(col))
  const ins = list.filter((s) => s.kind === 'insert')[row - baseCount]
  return ins?.kind === 'insert' && ins.values.has(col)
}

/** One line for the staged list: "2 updates, 1 insert, 1 delete". */
export function summarize(list: readonly Staged[]): string {
  const n = (k: Staged['kind']) => list.filter((s) => s.kind === k).length
  const part = (k: Staged['kind'], word: string) => (n(k) > 0 ? [`${n(k)} ${word}${n(k) === 1 ? '' : 's'}`] : [])
  return [...part('update', 'update'), ...part('insert', 'insert'), ...part('delete', 'delete')].join(', ') || 'no changes'
}

/** A short description of one staged item for the changes list. */
export function describe(s: Staged, columns: readonly ColumnInfo[]): string {
  const cols = (m: ReadonlyMap<number, NewValue>) => [...m].map(([c, v]) => `${columns[c]?.name ?? c} = ${v.kind === 'default' ? 'DEFAULT' : cellText(v.cell)}`).join(', ')
  if (s.kind === 'delete') return `Delete row ${s.row + 1}`
  if (s.kind === 'update') return `Update row ${s.row + 1}: ${cols(s.set)}`
  return `Insert row: ${cols(s.values) || 'all defaults'}`
}
