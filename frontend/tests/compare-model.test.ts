import { describe, expect, it } from 'vitest'
import type { DdlTable, DiffItem } from '../src/api/erdiff'
import { asConnectionId } from '../src/api/types'
import {
  differenceCount, draftsOf, filterItems, groupCheck, groupItems, listRows, NO_FILTER, paramsOf, planSignature, pruneSelection,
  selectAll, selectedKeys, selectNone, tableView, toggleGroup, toggleItem, toSide,
} from '../src/features/compare/model'

const item = (over: Partial<DiffItem> & Pick<DiffItem, 'key' | 'kind' | 'name'>): DiffItem => ({ status: 'added', changes: [], plannable: true, ...over })
const users = item({ key: 'table:users', kind: 'table', name: 'users', status: 'changed' })
const posts = item({ key: 'table:posts', kind: 'table', name: 'posts' })
const old = item({ key: 'table:old_stuff', kind: 'table', name: 'old_stuff', status: 'removed' })
const v = item({ key: 'view:v_posts', kind: 'view', name: 'v_posts' })
const fn = item({ key: 'function:f(int)', kind: 'function', name: 'f', status: 'changed' })
const seq = item({ key: 'sequence:s1', kind: 'sequence', name: 's1', plannable: false })
const ALL = [seq, v, users, posts, old, fn]

describe('filters and groups', () => {
  it('filters by kind, status and text (case-insensitive, on the key)', () => {
    expect(filterItems(ALL, { ...NO_FILTER, kind: 'table' }).map((i) => i.name)).toEqual(['users', 'posts', 'old_stuff'])
    expect(filterItems(ALL, { ...NO_FILTER, status: 'removed' }).map((i) => i.name)).toEqual(['old_stuff'])
    expect(filterItems(ALL, { ...NO_FILTER, text: ' POST ' }).map((i) => i.name)).toEqual(['v_posts', 'posts'])
    expect(filterItems(ALL, { kind: 'table', status: 'changed', text: 'us' }).map((i) => i.name)).toEqual(['users'])
  })
  it('groups in the fixed kind order and leaves empty kinds out', () => {
    expect(groupItems(ALL).map((g) => [g.label, g.items.length])).toEqual([['Tables', 3], ['Views', 1], ['Functions', 1], ['Sequences', 1]])
  })
  it('lists group rows and hides the items of a collapsed group', () => {
    const groups = groupItems(ALL)
    expect(listRows(groups, new Set()).map((r) => r.key)).toEqual(['group:table', 'table:users', 'table:posts', 'table:old_stuff', 'group:view', 'view:v_posts', 'group:function', 'function:f(int)', 'group:sequence', 'sequence:s1'])
    const rows = listRows(groups, new Set(['table' as const]))
    expect(rows.map((r) => r.key)).toEqual(['group:table', 'group:view', 'view:v_posts', 'group:function', 'function:f(int)', 'group:sequence', 'sequence:s1'])
    expect(rows[0]).toMatchObject({ type: 'group', expanded: false })
  })
})

describe('selection', () => {
  it('toggles an item and never selects one without a plan', () => {
    const a = toggleItem(new Set(), users)
    expect([...a]).toEqual(['table:users'])
    expect([...toggleItem(a, users)]).toEqual([])
    expect(toggleItem(new Set(), seq).size).toBe(0)
  })
  it('reports none / some / all of a group and toggles it', () => {
    const tables = [users, posts, old]
    expect(groupCheck(new Set(), tables)).toBe('none')
    expect(groupCheck(new Set(['table:users']), tables)).toBe('some')
    const all = toggleGroup(new Set(['table:users']), tables)
    expect(groupCheck(all, tables)).toBe('all')
    expect(groupCheck(toggleGroup(all, tables), tables)).toBe('none')
  })
  it('a group of items without a plan is never checked', () => {
    expect(groupCheck(new Set(), [seq])).toBe('none')
    expect(toggleGroup(new Set(), [seq]).size).toBe(0)
  })
  it('select all takes the visible plannable items and keeps what was selected before; none clears', () => {
    const visible = filterItems(ALL, { ...NO_FILTER, kind: 'table' })
    const sel = selectAll(new Set(['view:v_posts']), visible)
    expect([...sel].sort()).toEqual(['table:old_stuff', 'table:posts', 'table:users', 'view:v_posts'])
    expect(selectAll(new Set(), [seq]).size).toBe(0)
    expect(selectNone().size).toBe(0)
  })
  it('drops keys that are gone after a new compare and orders the request by the result', () => {
    const sel = new Set(['view:v_posts', 'table:gone', 'table:users'])
    expect([...pruneSelection(sel, ALL)].sort()).toEqual(['table:users', 'view:v_posts'])
    expect(selectedKeys(sel, ALL)).toEqual(['view:v_posts', 'table:users'])
  })
  it('a plan is stale when the keys or the direction differ', () => {
    expect(planSignature(['a', 'b'], 'to_target')).toBe(planSignature(['a', 'b'], 'to_target'))
    expect(planSignature(['a', 'b'], 'to_target')).not.toBe(planSignature(['a'], 'to_target'))
    expect(planSignature(['a'], 'to_target')).not.toBe(planSignature(['a'], 'to_source'))
  })
})

const src: DdlTable = {
  name: 'users',
  columns: [{ name: 'id', native: 'integer', notNull: true }, { name: 'email', native: 'text', notNull: true }, { name: 'nick', native: 'text' }],
  primaryKey: { name: 'users_pkey', columns: ['id'] },
  indexes: [{ name: 'ix_email', columns: ['email'], unique: true }],
}
const tgt: DdlTable = {
  name: 'users',
  columns: [{ name: 'id', native: 'integer', notNull: true }, { name: 'email', native: 'varchar(50)', notNull: true }, { name: 'legacy', native: 'text' }],
  primaryKey: { name: 'users_pkey', columns: ['id'] },
}

describe('tableView', () => {
  const t = item({
    key: 'table:users', kind: 'table', name: 'users', status: 'changed', sourceTable: src, targetTable: tgt,
    changes: [
      { part: 'column', name: 'nick', op: 'added', want: 'text' },
      { part: 'column', name: 'email', op: 'changed', cur: 'varchar(50) NOT NULL', want: 'text NOT NULL' },
      { part: 'column', name: 'legacy', op: 'removed', cur: 'text' },
      { part: 'index', name: 'ix_email', op: 'added' },
      { part: 'engine', op: 'changed', cur: 'MyISAM', want: 'InnoDB' },
    ],
  })
  const view = tableView(t)
  const rowsOf = (part: string) => view.sections.find((s) => s.part === part)?.rows.map((r) => [r.key, r.mark]) ?? []

  it('marks columns from the changes and puts one-sided rows on the right side', () => {
    expect(rowsOf('column')).toEqual([['id', 'same'], ['email', 'changed'], ['nick', 'added'], ['legacy', 'removed']])
    const nick = view.sections[0]?.rows.find((r) => r.key === 'nick')
    expect(nick).toMatchObject({ left: 'nick text', right: null })
    const legacy = view.sections[0]?.rows.find((r) => r.key === 'legacy')
    expect(legacy).toMatchObject({ left: null, right: 'legacy text' })
  })
  it('shows keys and indexes, and an unchanged primary key as same', () => {
    expect(rowsOf('primary_key')).toEqual([['primary key', 'same']])
    expect(rowsOf('index')).toEqual([['ix_email', 'added']])
  })
  it('keeps changes that match no row (engine) in other, and counts every difference', () => {
    expect(view.other.map((c) => c.part)).toEqual(['engine'])
    expect(differenceCount(view)).toBe(5)
  })
  it('a table only in the source has every row added', () => {
    const only = tableView(item({ key: 'table:posts', kind: 'table', name: 'posts', sourceTable: src }))
    expect(only.sections.every((s) => s.rows.every((r) => r.mark === 'added' && r.right === null))).toBe(true)
  })
})

describe('sides and tab params', () => {
  const id = asConnectionId('c1')
  it('leaves out the database and schema the session already has', () => {
    const d = { catalog: 'app', schema: 'public' }
    expect(toSide({ connectionId: id, database: 'app', schema: 'public' }, d)).toEqual({ connectionId: id })
    expect(toSide({ connectionId: id, database: 'other', schema: 'public' }, d)).toEqual({ connectionId: id, database: 'other', schema: 'public' })
    expect(toSide({ connectionId: id, database: 'app', schema: 'sales' }, d)).toEqual({ connectionId: id, schema: 'sales' })
    expect(toSide({ connectionId: id, database: '', schema: '' }, null)).toEqual({ connectionId: id })
    expect(toSide({ connectionId: '', database: '', schema: '' }, d)).toBeNull()
  })
  it('round-trips through string tab params', () => {
    const p = paramsOf({ connectionId: id, database: 'app', schema: 'public' }, { connectionId: asConnectionId('c2') })
    expect(p).toEqual({ sc: 'c1', sd: 'app', ss: 'public', tc: 'c2' })
    expect(draftsOf(p)).toEqual({ source: { connectionId: 'c1', database: 'app', schema: 'public' }, target: { connectionId: 'c2', database: '', schema: '' } })
    expect(draftsOf({}).source.connectionId).toBe('')
  })
})
