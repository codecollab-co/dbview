import { describe, expect, it } from 'vitest'
import type { ddl } from '../src/api/data'
import {
  addColumn, convertKey, emptyDraft, fromTable, guessType, isDirty, keySummary, moveColumn, newIndex, removeColumn, sameType, setKeyColumn, splitList, toSpec, toTable, updateColumn, validate,
} from '../src/features/designer/model'

const types: ddl.TypeOption[] = [
  { id: 'integer', label: 'Integer', native: 'integer' },
  { id: 'varchar', label: 'Text', native: 'character varying', takes: ['length'] },
  { id: 'decimal', label: 'Decimal', native: 'numeric', takes: ['precision', 'scale'] },
  { id: 'timestamptz', label: 'Timestamp', native: 'timestamp with time zone' },
]

const loaded: ddl.Table = {
  name: 'orders', columns: [
    { name: 'id', native: 'integer', notNull: true, default: "nextval('s'::regclass)" },
    { name: 'note', native: 'character varying(40)', notNull: true },
    { name: 'total', native: 'numeric(10,2)' },
    { name: 'weird', native: 'citext' },
  ],
  primaryKey: { name: 'orders_pkey', columns: ['id'] },
  indexes: [{ name: 'orders_total', columns: ['total'] }, { raw: 'CREATE INDEX x ON orders (lower(note))', columns: [] }],
}

describe('guessType', () => {
  it('reads a native type and its size as a portable type', () => {
    expect(guessType('character varying(40)', types)).toEqual({ type: 'varchar', length: '40', precision: '', scale: '' })
    expect(guessType('numeric(10,2)', types)).toEqual({ type: 'decimal', length: '', precision: '10', scale: '2' })
    expect(guessType('timestamp with time zone', types)?.type).toBe('timestamptz')
  })
  it('gives up on a type it cannot match exactly, so it stays native', () => {
    expect(guessType('citext', types)).toBeNull()
    expect(guessType('integer(4)', types)).toBeNull()
  })
})

describe('draft round trip', () => {
  it('sends a table that was only loaded back as it was read (an empty plan depends on it)', () => {
    const d = fromTable(loaded, 'public', types)
    const t = toTable(d)
    expect(t.columns?.map((c) => c.native)).toEqual(['integer', 'character varying(40)', 'numeric(10,2)', 'citext'])
    expect(t.columns?.every((c) => c.type === undefined && c.from === undefined)).toBe(true)
    expect(t.indexes).toEqual([{ name: 'orders_total', columns: ['total'] }, loaded.indexes?.[1]])
    expect(isDirty(d, fromTable(loaded, 'public', types))).toBe(false)
  })
  it('drops the old native text once the type or size changes', () => {
    const d = fromTable(loaded, 'public', types)
    const note = d.columns[1]
    expect(note).toBeDefined()
    const changed = updateColumn(d, note?.key ?? '', { typ: { ...(note?.typ ?? { type: '', length: '', precision: '', scale: '' }), length: '80' } })
    const col = toTable(changed).columns?.[1]
    expect(col).toMatchObject({ type: 'varchar', length: 80 })
    expect(col?.native).toBeUndefined()
    expect(isDirty(changed, d)).toBe(true)
  })
  it('sends a native type the person typed for a column with no portable match', () => {
    const d = updateColumn(addColumn(emptyDraft('public')), 'nope', {})
    const added = d.columns[1]
    const withNative = updateColumn(d, added?.key ?? '', { name: 'ci', native: ' citext ' })
    expect(toTable(withNative).columns?.[1]).toEqual({ name: 'ci', native: 'citext' })
  })
})

describe('column operations', () => {
  it('renames a column and every list that names it, and sends `from`', () => {
    const d = fromTable({ ...loaded, indexes: [{ name: 'i', columns: ['total'] }] }, 'public', types)
    const id = d.columns[0]
    const r = updateColumn(d, id?.key ?? '', { name: 'order_id' })
    expect(r.primaryKey).toEqual(['order_id'])
    expect(toTable(r).columns?.[0]).toMatchObject({ name: 'order_id', from: 'id' })
    const total = d.columns[2]
    expect(updateColumn(d, total?.key ?? '', { name: 'amount' }).indexes[0]?.columns).toEqual(['amount'])
  })
  it('removes a column from keys and drops an index that is left with none', () => {
    const d = fromTable({ ...loaded, indexes: [{ name: 'i', columns: ['total'] }] }, 'public', types)
    const r = removeColumn(removeColumn(d, d.columns[2]?.key ?? ''), d.columns[0]?.key ?? '')
    expect(r.indexes).toEqual([])
    expect(r.primaryKey).toEqual([])
    expect(r.columns.map((c) => c.name)).toEqual(['note', 'weird'])
  })
  it('moves a column within bounds', () => {
    const d = addColumn(emptyDraft('public'))
    const [a, b] = d.columns
    expect(moveColumn(d, b?.key ?? '', -1).columns.map((c) => c.key)).toEqual([b?.key, a?.key])
    expect(moveColumn(d, a?.key ?? '', -1)).toBe(d)
  })
})

describe('validate', () => {
  const ok = (): ReturnType<typeof emptyDraft> => ({ ...emptyDraft('public'), name: 'people' })
  it('accepts the starter table once it has a name', () => {
    expect(validate(ok(), types)).toEqual([])
    expect(validate(emptyDraft('public'), types).map((i) => i.text)).toEqual(['The table needs a name.'])
  })
  it('finds duplicate names, missing types, a size that does not apply and keys on missing columns', () => {
    const base = ok()
    const first = base.columns[0]
    if (!first) throw new Error('the base draft has a column')
    const d = {
      ...base,
      columns: [...base.columns, { ...first, key: 'x', name: 'ID' }, { ...first, key: 'y', name: 'z', typ: { type: '', length: '', precision: '', scale: '' } }, { ...first, key: 'w', name: 'w', typ: { type: 'integer', length: '5', precision: '', scale: '' } }],
      primaryKey: ['ghost'],
    }
    const text = validate(d, types).map((i) => i.text).join('|')
    expect(text).toContain('Two columns are called "ID"')
    expect(text).toContain('Column "z" needs a type')
    expect(text).toContain('length does not apply')
    expect(text).toContain('primary key names a column that does not exist')
  })
  it('checks a foreign key has as many referenced columns as columns', () => {
    const d = { ...ok(), foreignKeys: [{ key: 'f', name: '', columns: ['id'], refSchema: '', refTable: 'other', refColumns: [], onDelete: '', onUpdate: '' }] }
    expect(validate(d, types).map((i) => i.text).join()).toContain('as many referenced columns')
  })
})

describe('toSpec', () => {
  it('builds create and alter specs; the core takes the table name from the table, not a separate field', () => {
    const d = { ...emptyDraft('public'), name: 'people' }
    expect(toSpec(d, { kind: 'create' })).toMatchObject({ action: 'create_table', schema: 'public', table: { name: 'people' } })
    expect(toSpec(d, { kind: 'edit', originalName: 'people' })).toMatchObject({ action: 'alter_table', table: { name: 'people' } })
    expect(toSpec(d, { kind: 'edit', originalName: 'people' })).not.toHaveProperty('name')
  })
  it('sends only what was set', () => {
    const t = toTable({ ...emptyDraft(''), name: ' t ' })
    expect(t).toEqual({ name: 't', columns: [{ name: 'id', type: 'integer', notNull: true }], primaryKey: { columns: ['id'] } })
  })
})

describe('the starter table (audit item 5: the first integer column silently became an identity column)', () => {
  it('has a visible key and NO auto-increment', () => {
    const d = emptyDraft('public')
    expect(d.columns[0]?.identity).toBe(false)
    expect(toSpec({ ...d, name: 't' }, { kind: 'create' }).table?.columns?.[0]?.identity).toBeUndefined()
    expect(keySummary(d)).toEqual({ kind: 'key', text: 'Primary key: id' })
  })
  it('the same clicks as the audit (untick the key on id) leave a plan with no key and say so', () => {
    const d0 = { ...emptyDraft('public'), name: 't' }
    const d = setKeyColumn(d0, d0.columns[0]?.key ?? '', false)
    expect(toSpec(d, { kind: 'create' }).table?.primaryKey).toBeUndefined()
    expect(keySummary(d).kind).toBe('none')
    expect(keySummary(d).text).toMatch(/No primary key/)
  })
  it('ticking the key of a column also ticks Not null, and unticking leaves it', () => {
    const d0 = addColumn(emptyDraft('public'))
    const c = d0.columns[1]
    const on = setKeyColumn(d0, c?.key ?? '', true)
    expect(on.primaryKey).toEqual(['id', 'column_2'])
    expect(on.columns[1]?.notNull).toBe(true)
    const off = setKeyColumn(on, c?.key ?? '', false)
    expect(off.primaryKey).toEqual(['id'])
    expect(off.columns[1]?.notNull).toBe(true)
  })
  it('auto-increment needs an integer type, and on the MySQL family and SQLite a key', () => {
    const base = { ...emptyDraft('public'), name: 't' }
    const text = (d: typeof base, dialect = ''): string => validate(d, types, dialect).map((i) => i.text).join('|')
    const withTypeAndIdentity = (type: string, key: readonly string[]): typeof base => ({ ...base, primaryKey: key, columns: [{ ...(base.columns[0] ?? newColumnFallback()), identity: true, typ: { type, length: '', precision: '', scale: '' } }] })
    expect(text(withTypeAndIdentity('varchar', ['id']))).toContain('needs an integer type')
    expect(text(withTypeAndIdentity('integer', ['id']), 'mysql')).toBe('')
    expect(text(withTypeAndIdentity('integer', []), 'mysql')).toContain('must be part of the primary key')
    expect(text(withTypeAndIdentity('integer', []), 'sqlite')).toContain('must be part of the primary key')
    expect(text(withTypeAndIdentity('integer', []), 'postgres')).toBe('')
  })
})

const newColumnFallback = (): ReturnType<typeof emptyDraft>['columns'][number] => { throw new Error('the starter has a column') }

describe('index rows', () => {
  it('rejects an empty index row with its number and what to do, never drops it silently', () => {
    const d = { ...emptyDraft('public'), name: 't', indexes: [{ ...newIndex(), name: 'ix_a' }] }
    const msgs = validate(d, types).map((i) => i.text)
    expect(msgs).toEqual(['Index 1 (ix_a) has no columns: pick at least one, or remove the row.'])
    expect(validate(d, types)[0]?.tab).toBe('indexes')
    expect(toTable(d).indexes).toEqual([{ name: 'ix_a', columns: [] }]) // still sent: the issue blocks the plan, nothing disappears
  })
  it('converts between normal, unique and foreign key keeping name and columns', () => {
    const d0 = { ...emptyDraft('public'), name: 't', indexes: [{ ...newIndex(), name: 'ix', columns: ['id'] }] }
    const key = d0.indexes[0]?.key ?? ''
    const u = convertKey(d0, key, 'unique')
    expect(u.indexes[0]).toMatchObject({ name: 'ix', columns: ['id'], unique: true })
    const f = convertKey(u, key, 'foreign')
    expect(f.indexes).toEqual([])
    expect(f.foreignKeys[0]).toMatchObject({ name: 'ix', columns: ['id'], refTable: '' })
    // an unfinished foreign key is rejected by validate until it has a target
    expect(validate(f, types).map((i) => i.text).join()).toContain('needs a table to point at')
    const back = convertKey(f, f.foreignKeys[0]?.key ?? '', 'normal')
    expect(back.foreignKeys).toEqual([])
    expect(back.indexes[0]).toMatchObject({ name: 'ix', columns: ['id'], unique: false })
  })
})

describe('small helpers', () => {
  it('splits a typed list', () => { expect(splitList(' a, b ,,c')).toEqual(['a', 'b', 'c']) })
  it('compares types by every field', () => {
    expect(sameType({ type: 'a', length: '1', precision: '', scale: '' }, { type: 'a', length: '2', precision: '', scale: '' })).toBe(false)
  })
})
