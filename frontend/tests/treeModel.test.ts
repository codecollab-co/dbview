import { describe, expect, it } from 'vitest'
import { asConnectionId, type ConnectionSummary } from '../src/api/types'
import type { GroupView } from '../src/api/nav'
import { databaseNode, descendantKeys, flatten, folderNode, kindsFor, nodeKey, objectNode, schemaNode, treeRoots, type Children, type TreeNode } from '../src/features/explorer/treeModel'

const base: ConnectionSummary = { id: asConnectionId('c1'), name: 'Shop', typeId: 'postgres', host: 'h', port: 1, database: '', user: '', hasSecret: false, environment: 'prod', mode: 'read-only', color: 'red', tls: 'prefer', options: {}, groupId: '', position: 0 }
const conn = (id: string, over: Partial<ConnectionSummary> = {}): ConnectionSummary => ({ ...base, id: asConnectionId(id), name: id, ...over })
const group = (id: string, position: number): GroupView => ({ id, name: id, color: 'blue', collapsed: false, position, connections: 0 })
const root: TreeNode = { kind: 'connection', key: 'c:c1', label: 'Shop', conn: base }
const orders = objectNode(base.id, { schema: 'public', name: 'orders', kind: 'table' })
const users = objectNode(base.id, { schema: 'public', name: 'users', kind: 'table' })
const kids: Record<string, Children> = { 'c:c1': { state: 'ready', nodes: [orders, users] } }
const text = (rows: ReturnType<typeof flatten>) => rows.map((r) => (r.kind === 'node' ? r.node.label : r.text))

describe('flatten', () => {
  it('hides children of a collapsed node', () => {
    expect(flatten([root], kids, new Set(), '').map((r) => r.kind)).toEqual(['node'])
  })
  it('shows children, loading and error rows', () => {
    expect(flatten([root], kids, new Set(['c:c1']), '')).toHaveLength(3)
    expect(flatten([root], { 'c:c1': { state: 'loading' } }, new Set(['c:c1']), '')[1]).toMatchObject({ kind: 'status', tone: 'loading' })
    expect(flatten([root], { 'c:c1': { state: 'error', message: 'boom' } }, new Set(['c:c1']), '')[1]).toMatchObject({ kind: 'status', tone: 'error', text: 'boom' })
  })
  it('filters by name and keeps ancestors of matches', () => {
    expect(text(flatten([root], kids, new Set(), 'ord'))).toEqual(['Shop', 'orders'])
  })
  it('drops a connection with no match', () => {
    expect(flatten([root], {}, new Set(), 'zzz')).toEqual([])
  })
  it('says what an empty folder or group holds', () => {
    const f = folderNode(base.id, 'shop', 'public', 'view')
    expect(text(flatten([f], { [f.key]: { state: 'ready', nodes: [] } }, new Set([f.key]), ''))).toEqual(['Views', 'No views'])
    const g: TreeNode = { kind: 'group', key: 'g|a', label: 'a', group: group('a', 0) }
    expect(text(flatten([g], { 'g|a': { state: 'ready', nodes: [] } }, new Set(['g|a']), ''))).toEqual(['a', 'No connections in this group'])
  })
  it('hides system databases and schemas unless asked', () => {
    const user = databaseNode(base.id, 'shop')
    const sys = databaseNode(base.id, 'template1')
    const k: Record<string, Children> = { 'c:c1': { state: 'ready', nodes: [user, sys] } }
    expect(text(flatten([root], k, new Set(['c:c1']), '', false))).toEqual(['Shop', 'shop'])
    expect(text(flatten([root], k, new Set(['c:c1']), '', true))).toEqual(['Shop', 'shop', 'template1'])
    const s = schemaNode(base.id, 'shop', 'pg_catalog', true)
    expect(text(flatten([s], {}, new Set(), '', false))).toEqual(['pg_catalog']) // only children are hidden, not a root
  })
  it('counts the objects of a folder and survives 100000 rows', () => {
    const f = folderNode(base.id, undefined, 'public', 'table')
    const many = Array.from({ length: 100_000 }, (_, i) => objectNode(base.id, { schema: 'public', name: `t${i}`, kind: 'table' }))
    const rows = flatten([f], { [f.key]: { state: 'ready', nodes: many } }, new Set([f.key]), '')
    expect(rows).toHaveLength(100_001)
    expect(rows[0]).toMatchObject({ kind: 'node', count: 100_000 })
  })
})

describe('treeRoots', () => {
  it('puts groups first with their connections in stored order, then the loose ones', () => {
    const { roots, inGroup } = treeRoots([group('g2', 1), group('g1', 0)], [conn('a', { groupId: 'g1', position: 2 }), conn('b', { groupId: 'g1', position: 1 }), conn('c', { position: 0 }), conn('d', { groupId: 'gone', position: 3 })])
    expect(roots.map((r) => r.label)).toEqual(['g1', 'g2', 'c', 'd'])
    const kidsOf = inGroup[nodeKey('g', 'g1')]
    expect(kidsOf?.state === 'ready' && kidsOf.nodes.map((n) => n.label)).toEqual(['b', 'a'])
    expect(inGroup[nodeKey('g', 'g2')]).toEqual({ state: 'ready', nodes: [] })
  })
})

describe('keys and kinds', () => {
  it('keeps keys of different objects apart', () => {
    const a = objectNode(base.id, { schema: 's', name: 'f', kind: 'function', args: 'integer' })
    const b = objectNode(base.id, { schema: 's', name: 'f', kind: 'function', args: 'text' })
    const t = objectNode(base.id, { schema: 's', name: 'trg', kind: 'trigger', table: 'x' })
    expect(new Set([a.key, b.key, t.key]).size).toBe(3)
  })
  it('lists what each database can hold', () => {
    expect(kindsFor('postgres')).toContain('materialized_view')
    expect(kindsFor('mysql')).not.toContain('sequence')
    expect(kindsFor('mariadb')).toContain('sequence')
    expect(kindsFor('unknown')).toEqual(['table', 'view'])
  })
  it('finds every loaded key below a node', () => {
    const k: Record<string, Children> = { ...kids, [orders.key]: { state: 'ready', nodes: [] } }
    expect(descendantKeys(root, k)).toEqual(['c:c1', orders.key])
  })
})
