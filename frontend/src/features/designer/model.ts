// Pure logic of the table designer: the editable draft, its conversion to the core's Table, and the checks
// that run before a plan is asked for. No React here, so it is all unit-tested.
import type { ddl } from '../../api/data'

export type TypeSpec = { readonly type: string; readonly length: string; readonly precision: string; readonly scale: string }
export type ColumnDraft = {
  readonly key: string
  /** The name in the database; null for a column added in this session. */
  readonly original: string | null
  readonly name: string
  readonly typ: TypeSpec
  /** The server's own type text: what is sent when `typ.type` is empty. */
  readonly native: string
  /** The native text read from the database, kept while the type fields still match `guess`. */
  readonly nativeOriginal: string
  readonly guess: TypeSpec | null
  readonly notNull: boolean
  readonly default: string
  readonly identity: boolean
  readonly comment: string
}
export type UniqueDraft = { readonly key: string; readonly name: string; readonly columns: readonly string[] }
export type CheckDraft = { readonly key: string; readonly name: string; readonly expr: string }
export type IndexDraft = { readonly key: string; readonly name: string; readonly columns: readonly string[]; readonly unique: boolean; readonly method: string }
export type ForeignKeyDraft = {
  readonly key: string; readonly name: string; readonly columns: readonly string[]
  readonly refSchema: string; readonly refTable: string; readonly refColumns: readonly string[]; readonly onDelete: string; readonly onUpdate: string
}
export type TableDraft = {
  readonly name: string
  readonly schema: string
  readonly comment: string
  readonly engine: string
  readonly charset: string
  readonly collation: string
  readonly columns: readonly ColumnDraft[]
  readonly primaryKeyName: string
  readonly primaryKey: readonly string[]
  readonly uniques: readonly UniqueDraft[]
  readonly checks: readonly CheckDraft[]
  readonly foreignKeys: readonly ForeignKeyDraft[]
  readonly indexes: readonly IndexDraft[]
  /** Indexes DBView cannot model: shown, sent back unchanged. */
  readonly rawIndexes: readonly ddl.Index[]
}

export const NO_TYPE: TypeSpec = { type: '', length: '', precision: '', scale: '' }
export const FK_ACTIONS = ['', 'NO ACTION', 'RESTRICT', 'CASCADE', 'SET NULL', 'SET DEFAULT'] as const

let seq = 0
const nextKey = (p: string): string => `${p}${++seq}`

const baseOf = (native: string): string => native.replace(/\(.*\)/, '').trim().toLowerCase()

/** Reads a native type such as "character varying(40)" as a portable type with its size, or null when no portable type matches exactly. */
export function guessType(native: string, types: readonly ddl.TypeOption[]): TypeSpec | null {
  const base = baseOf(native)
  const t = types.find((x) => baseOf(x.native) === base)
  if (!t) return null
  const nums = /\(([^)]*)\)/.exec(native)?.[1]?.split(',').map((n) => n.trim()) ?? []
  const takes = t.takes ?? []
  if (nums.length > 0 && takes.length === 0) return null // e.g. tinyint(1): the size matters, keep it native
  const length = takes.includes('length') ? (nums[0] ?? '') : ''
  const hasPrecision = takes.includes('precision')
  return { type: t.id, length, precision: hasPrecision ? (nums[0] ?? '') : '', scale: takes.includes('scale') ? (nums[1] ?? '') : '' }
}

export const sameType = (a: TypeSpec, b: TypeSpec): boolean => a.type === b.type && a.length === b.length && a.precision === b.precision && a.scale === b.scale

export function newColumn(over: Partial<ColumnDraft> = {}): ColumnDraft {
  return { key: nextKey('c'), original: null, name: '', typ: NO_TYPE, native: '', nativeOriginal: '', guess: null, notNull: false, default: '', identity: false, comment: '', ...over }
}

export function emptyDraft(schema: string): TableDraft {
  return {
    // The key is visible in the grid and can be unticked; auto-increment is never switched on for the person.
    name: '', schema, comment: '', engine: '', charset: '', collation: '', columns: [newColumn({ name: 'id', typ: { ...NO_TYPE, type: 'integer' }, notNull: true })],
    primaryKeyName: '', primaryKey: ['id'], uniques: [], checks: [], foreignKeys: [], indexes: [], rawIndexes: [],
  }
}

export function fromTable(t: ddl.Table, schema: string, types: readonly ddl.TypeOption[]): TableDraft {
  return {
    name: t.name, schema, comment: t.comment ?? '', engine: t.engine ?? '', charset: t.charset ?? '', collation: t.collation ?? '',
    columns: (t.columns ?? []).map((c) => {
      const native = c.native ?? ''
      const guess = native ? guessType(native, types) : null
      const typ = guess ?? (c.type ? { type: c.type, length: String(c.length ?? ''), precision: String(c.precision ?? ''), scale: String(c.scale ?? '') } : NO_TYPE)
      return newColumn({ original: c.name, name: c.name, typ, native, nativeOriginal: native, guess, notNull: c.notNull ?? false, default: c.default ?? '', identity: c.identity ?? false, comment: c.comment ?? '' })
    }),
    primaryKeyName: t.primaryKey?.name ?? '', primaryKey: t.primaryKey?.columns ?? [],
    uniques: (t.uniques ?? []).map((u) => ({ key: nextKey('u'), name: u.name ?? '', columns: u.columns ?? [] })),
    checks: (t.checks ?? []).map((c) => ({ key: nextKey('k'), name: c.name ?? '', expr: c.expr })),
    foreignKeys: (t.foreignKeys ?? []).map((f) => ({
      key: nextKey('f'), name: f.name ?? '', columns: f.columns ?? [], refSchema: f.refSchema ?? '', refTable: f.refTable, refColumns: f.refColumns ?? [], onDelete: f.onDelete ?? '', onUpdate: f.onUpdate ?? '',
    })),
    indexes: (t.indexes ?? []).filter((i) => !i.raw).map((i) => ({ key: nextKey('i'), name: i.name ?? '', columns: i.columns ?? [], unique: i.unique ?? false, method: i.method ?? '' })),
    rawIndexes: (t.indexes ?? []).filter((i) => i.raw),
  }
}

const num = (s: string): number | undefined => { const n = Number.parseInt(s, 10); return Number.isFinite(n) ? n : undefined }
const opt = (s: string): string | undefined => (s === '' ? undefined : s)

export function toColumn(c: ColumnDraft): ddl.Column {
  const keepNative = c.nativeOriginal !== '' && c.guess !== null && sameType(c.typ, c.guess)
  const out: ddl.Column = { name: c.name }
  if (c.original !== null && c.original !== c.name) out.from = c.original
  if (keepNative) out.native = c.nativeOriginal
  else if (c.typ.type === '') { if (c.native.trim() !== '') out.native = c.native.trim() }
  else {
    out.type = c.typ.type
    const length = num(c.typ.length), precision = num(c.typ.precision), scale = num(c.typ.scale)
    if (length !== undefined) out.length = length
    if (precision !== undefined) out.precision = precision
    if (scale !== undefined) out.scale = scale
  }
  if (c.notNull) out.notNull = true
  if (c.default.trim() !== '') out.default = c.default
  if (c.identity) out.identity = true
  if (c.comment !== '') out.comment = c.comment
  return out
}

export function toTable(d: TableDraft): ddl.Table {
  const t: ddl.Table = { name: d.name.trim(), columns: d.columns.map(toColumn) }
  const comment = opt(d.comment); if (comment) t.comment = comment
  const engine = opt(d.engine); if (engine) t.engine = engine
  const charset = opt(d.charset); if (charset) t.charset = charset
  const collation = opt(d.collation); if (collation) t.collation = collation
  if (d.primaryKey.length > 0) t.primaryKey = { ...(d.primaryKeyName ? { name: d.primaryKeyName } : {}), columns: [...d.primaryKey] }
  if (d.uniques.length > 0) t.uniques = d.uniques.map((u) => ({ ...(u.name ? { name: u.name } : {}), columns: [...u.columns] }))
  if (d.checks.length > 0) t.checks = d.checks.map((c) => ({ ...(c.name ? { name: c.name } : {}), expr: c.expr }))
  if (d.foreignKeys.length > 0) {
    t.foreignKeys = d.foreignKeys.map((f) => ({
      ...(f.name ? { name: f.name } : {}), columns: [...f.columns], ...(f.refSchema ? { refSchema: f.refSchema } : {}), refTable: f.refTable, refColumns: [...f.refColumns],
      ...(f.onDelete ? { onDelete: f.onDelete } : {}), ...(f.onUpdate ? { onUpdate: f.onUpdate } : {}),
    }))
  }
  const indexes: ddl.Index[] = [
    ...d.indexes.map((i) => ({ ...(i.name ? { name: i.name } : {}), columns: [...i.columns], ...(i.unique ? { unique: true } : {}), ...(i.method ? { method: i.method } : {}) })),
    ...d.rawIndexes,
  ]
  if (indexes.length > 0) t.indexes = indexes
  return t
}

export type DesignerMode = { readonly kind: 'create' } | { readonly kind: 'edit'; readonly originalName: string }

export function toSpec(d: TableDraft, mode: DesignerMode): ddl.Spec {
  const base = { ...(d.schema ? { schema: d.schema } : {}), table: toTable(d) }
  return mode.kind === 'create' ? { action: 'create_table', ...base } : { action: 'alter_table', ...base }
}

export type Issue = { readonly tab: DesignerTab; readonly text: string }
export type DesignerTab = 'columns' | 'indexes' | 'foreign-keys' | 'constraints' | 'options' | 'sql'

const INTEGER_TYPES: readonly string[] = ['smallint', 'integer', 'bigint']
/** Engines where an auto-increment column must be a key (MySQL family) or the whole primary key (SQLite). */
const KEYED_IDENTITY: readonly string[] = ['mysql', 'mariadb', 'sqlite']

/** What is wrong with the draft before a plan is worth asking for; the core still has the last word. */
export function validate(d: TableDraft, types: readonly ddl.TypeOption[], dialect = ''): readonly Issue[] {
  const out: Issue[] = []
  if (d.name.trim() === '') out.push({ tab: 'options', text: 'The table needs a name.' })
  if (d.columns.length === 0) out.push({ tab: 'columns', text: 'A table needs at least one column.' })
  const seen = new Set<string>()
  d.columns.forEach((c, i) => {
    const n = c.name.trim()
    if (n === '') out.push({ tab: 'columns', text: `Column ${i + 1} has no name.` })
    else if (seen.has(n.toLowerCase())) out.push({ tab: 'columns', text: `Two columns are called "${n}".` })
    seen.add(n.toLowerCase())
    if (c.identity && c.typ.type !== '' && !INTEGER_TYPES.includes(c.typ.type)) out.push({ tab: 'columns', text: `Column "${n}": auto-increment needs an integer type.` })
    if (c.identity && KEYED_IDENTITY.includes(dialect) && !d.primaryKey.includes(c.name)) out.push({ tab: 'columns', text: `Column "${n}": on this database an auto-increment column must be part of the primary key.` })
    if (c.typ.type === '' && c.native.trim() === '' && !(c.nativeOriginal !== '' && c.guess !== null)) out.push({ tab: 'columns', text: `Column "${n || i + 1}" needs a type.` })
    const takes = types.find((t) => t.id === c.typ.type)?.takes ?? []
    for (const [field, label] of [['length', 'length'], ['precision', 'precision'], ['scale', 'scale']] as const) {
      const v = c.typ[field]
      if (v !== '' && !takes.includes(field)) out.push({ tab: 'columns', text: `Column "${n}": ${label} does not apply to this type.` })
      else if (v !== '' && !/^\d+$/.test(v)) out.push({ tab: 'columns', text: `Column "${n}": ${label} must be a whole number.` })
    }
  })
  const names = new Set(d.columns.map((c) => c.name))
  const known = (cols: readonly string[]): boolean => cols.every((c) => names.has(c))
  if (!known(d.primaryKey)) out.push({ tab: 'constraints', text: 'The primary key names a column that does not exist.' })
  d.uniques.forEach((u) => { if (u.columns.length === 0 || !known(u.columns)) out.push({ tab: 'constraints', text: 'A unique constraint needs existing columns.' }) })
  d.checks.forEach((c) => { if (c.expr.trim() === '') out.push({ tab: 'constraints', text: 'A check constraint needs a condition.' }) })
  d.indexes.forEach((i, k) => {
    if (i.columns.length === 0) out.push({ tab: 'indexes', text: `Index ${k + 1}${i.name ? ` (${i.name})` : ''} has no columns: pick at least one, or remove the row.` })
    else if (!known(i.columns)) out.push({ tab: 'indexes', text: `Index ${k + 1} names a column that does not exist.` })
  })
  d.foreignKeys.forEach((f, k) => {
    const where = `Foreign key ${k + 1}`
    if (f.columns.length === 0) out.push({ tab: 'foreign-keys', text: `${where} has no columns: pick at least one, or remove the row.` })
    else if (!known(f.columns)) out.push({ tab: 'foreign-keys', text: `${where} names a column that does not exist.` })
    else if (f.refTable.trim() === '') out.push({ tab: 'foreign-keys', text: `${where} needs a table to point at.` })
    else if (f.refColumns.length !== f.columns.length) out.push({ tab: 'foreign-keys', text: `${where} to ${f.refTable} needs as many referenced columns as it has columns.` })
  })
  return out
}

// Column operations. Each returns a new draft; a rename or a removal also fixes every list that names the column.
const rename = (list: readonly string[], from: string, to: string | null): readonly string[] => (to === null ? list.filter((c) => c !== from) : list.map((c) => (c === from ? to : c)))

function renameEverywhere(d: TableDraft, from: string, to: string | null): TableDraft {
  const drop = <T extends { readonly columns: readonly string[] }>(l: readonly T[]): readonly T[] => l.map((x) => ({ ...x, columns: rename(x.columns, from, to) })).filter((x) => x.columns.length > 0)
  return {
    ...d, primaryKey: rename(d.primaryKey, from, to), uniques: drop(d.uniques), indexes: drop(d.indexes), foreignKeys: drop(d.foreignKeys),
  }
}

export const addColumn = (d: TableDraft): TableDraft => ({ ...d, columns: [...d.columns, newColumn({ name: `column_${d.columns.length + 1}` })] })

export function updateColumn(d: TableDraft, key: string, patch: Partial<ColumnDraft>): TableDraft {
  const old = d.columns.find((c) => c.key === key)
  if (!old) return d
  const next = { ...d, columns: d.columns.map((c) => (c.key === key ? { ...c, ...patch } : c)) }
  return patch.name !== undefined && patch.name !== old.name && old.name !== '' ? renameEverywhere(next, old.name, patch.name) : next
}

export function removeColumn(d: TableDraft, key: string): TableDraft {
  const old = d.columns.find((c) => c.key === key)
  if (!old) return d
  return renameEverywhere({ ...d, columns: d.columns.filter((c) => c.key !== key) }, old.name, null)
}

/** Moves a column; the caller only offers it for a new table, because the core cannot reorder existing columns. */
export function moveColumn(d: TableDraft, key: string, delta: -1 | 1): TableDraft {
  const i = d.columns.findIndex((c) => c.key === key)
  const j = i + delta
  const a = d.columns[i], b = d.columns[j]
  if (!a || !b) return d
  const cols = [...d.columns]
  cols[i] = b
  cols[j] = a
  return { ...d, columns: cols }
}

/** Ticks or unticks the key box of one column. A key column cannot be NULL, so ticking also ticks Not null (the box stays visible and can be unticked again). */
export function setKeyColumn(d: TableDraft, key: string, on: boolean): TableDraft {
  const col = d.columns.find((c) => c.key === key)
  if (!col || col.name === '') return d
  const primaryKey = on ? (d.primaryKey.includes(col.name) ? d.primaryKey : [...d.primaryKey, col.name]) : d.primaryKey.filter((n) => n !== col.name)
  return { ...d, primaryKey, columns: on ? d.columns.map((c) => (c.key === key ? { ...c, notNull: true } : c)) : d.columns }
}

/** The line the SQL preview shows above the statements, so a missing key is never a surprise. */
export function keySummary(d: TableDraft): { readonly kind: 'key' | 'none'; readonly text: string } {
  return d.primaryKey.length > 0
    ? { kind: 'key', text: `Primary key: ${d.primaryKey.join(', ')}` }
    : { kind: 'none', text: 'No primary key: rows of this table cannot be edited in the grid, and imports cannot resume exactly.' }
}

/** The three things the index tab can hold. A foreign key is offered here too, as the reference tool does; it stays one list with the foreign keys tab. */
export type KeyKind = 'normal' | 'unique' | 'foreign'

/** Changes the type of one index or foreign key row, keeping its name and columns. */
export function convertKey(d: TableDraft, key: string, to: KeyKind): TableDraft {
  const ix = d.indexes.find((x) => x.key === key)
  const fk = d.foreignKeys.find((x) => x.key === key)
  if (ix) {
    if (to === 'foreign') return { ...d, indexes: d.indexes.filter((x) => x.key !== key), foreignKeys: [...d.foreignKeys, { ...newForeignKey(), name: ix.name, columns: ix.columns }] }
    return { ...d, indexes: d.indexes.map((x) => (x.key === key ? { ...x, unique: to === 'unique' } : x)) }
  }
  if (fk && to !== 'foreign') return { ...d, foreignKeys: d.foreignKeys.filter((x) => x.key !== key), indexes: [...d.indexes, { ...newIndex(), name: fk.name, columns: fk.columns, unique: to === 'unique' }] }
  return d
}

export const toggleIn = (list: readonly string[], name: string): readonly string[] => (list.includes(name) ? list.filter((c) => c !== name) : [...list, name])
export const splitList = (s: string): readonly string[] => s.split(',').map((x) => x.trim()).filter((x) => x !== '')

export const newUnique = (): UniqueDraft => ({ key: nextKey('u'), name: '', columns: [] })
export const newCheck = (): CheckDraft => ({ key: nextKey('k'), name: '', expr: '' })
export const newIndex = (): IndexDraft => ({ key: nextKey('i'), name: '', columns: [], unique: false, method: '' })
export const newForeignKey = (): ForeignKeyDraft => ({ key: nextKey('f'), name: '', columns: [], refSchema: '', refTable: '', refColumns: [], onDelete: '', onUpdate: '' })

/** Which engines and charsets apply: only the MySQL family has them. */
export const hasEngineOptions = (typeId: string): boolean => typeId === 'mysql' || typeId === 'mariadb'

/** True when anything differs from what was loaded, so the dialog can warn before it closes. */
export const isDirty = (a: TableDraft, b: TableDraft): boolean => JSON.stringify(toTable(a)) !== JSON.stringify(toTable(b))
