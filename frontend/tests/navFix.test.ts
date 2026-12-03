// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import type { ConnectionId, ObjectRef } from '../src/api/types'
import { menuFor, type MenuEntry, type MenuInput } from '../src/features/explorer/nodeMenu'
import { connectionNode, databaseNode, flatten, schemaNode, type Children, type TreeNode } from '../src/features/explorer/treeModel'
import { statsText } from '../src/app/shell/StatusBar'
import { applyAppearance, DEFAULT_APPEARANCE } from '../src/lib/appearance'
import { currentConnection } from '../src/state/currentConnection'
import { isPinned, togglePinned, type Pinned } from '../src/state/navPrefs'
import { normalizeSplit, paneOf, splitOf, useWorkspace } from '../src/state/workspace'
import { asConnectionId, type ConnectionSummary } from '../src/api/types'
import { CATALOG, grouped, statusOf } from '../src/features/connections/typeCatalog'

const labels = (l: readonly MenuEntry[]) => l.flatMap((e) => (e.kind === 'item' ? [e.label] : []))
const input = (over: Partial<MenuInput>): MenuInput => ({ kind: 'table', open: true, readOnly: false, reachable: true, expanded: false, ...over })

describe('which connection is current', () => {
  const known = ['a', 'b', 'c']
  it('prefers the active tab, then the selected tree node, then the newest open connection, then the only saved one', () => {
    expect(currentConnection({ known, activeTabConnection: 'b', selectedKey: 'c|c', open: ['a'] })).toBe('b')
    expect(currentConnection({ known, activeTabConnection: null, selectedKey: 'o|c|public|table', open: ['a', 'b'] })).toBe('c')
    expect(currentConnection({ known, activeTabConnection: null, selectedKey: null, open: ['a', 'b'] })).toBe('b')
    expect(currentConnection({ known: ['only'], activeTabConnection: null, selectedKey: null, open: [] })).toBe('only')
  })
  it('ignores a group row, a deleted connection and several unopened ones', () => {
    expect(currentConnection({ known, activeTabConnection: 'gone', selectedKey: 'g|a', open: [] })).toBeNull()
    expect(currentConnection({ known, activeTabConnection: null, selectedKey: null, open: ['gone', 'a'] })).toBe('a')
    expect(currentConnection({ known: [], activeTabConnection: null, selectedKey: null, open: [] })).toBeNull()
  })
})

describe('pinned tables', () => {
  const ref: ObjectRef = { schema: 'public', name: 'orders', kind: 'table' }
  const p: Pinned = { connectionId: 'c1', ref }
  it('pins once, unpins on the second call, and tells tables of two connections apart', () => {
    const one = togglePinned([], p)
    expect(one).toEqual([p])
    expect(isPinned(one, { connectionId: 'c2', ref })).toBe(false)
    expect(togglePinned(one, { connectionId: 'c1', ref: { ...ref } })).toEqual([])
    expect(togglePinned(one, { connectionId: 'c2', ref })).toHaveLength(2)
  })
  it('the table menu says Pin or Unpin and offers export, test data and the old entries', () => {
    expect(labels(menuFor(input({})))).toContain('Pin')
    expect(labels(menuFor(input({ pinned: true })))).toContain('Unpin')
    expect(labels(menuFor(input({ pinned: true })))).not.toContain('Pin')
    const l = labels(menuFor(input({})))
    for (const x of ['Export as SQL file', 'Generate test data…', 'Design table…', 'Truncate…']) expect(l).toContain(x)
    const gen = menuFor(input({ readOnly: true })).find((e) => e.kind === 'item' && e.action === 'generate-data')
    expect(gen?.kind === 'item' && gen.disabled).toMatch(/read-only/)
    expect(labels(menuFor(input({ kind: 'function' })))).not.toContain('Pin')
  })
})

describe('tree counts', () => {
  const c = asConnectionId('c1')
  const conn: ConnectionSummary = { id: c, name: 'Shop', typeId: 'postgres', host: 'h', port: 1, database: '', user: '', hasSecret: false, environment: 'dev', mode: 'full', color: 'blue', tls: 'prefer', options: {}, groupId: '', position: 0 }
  const root = connectionNode(conn)
  const dbs: TreeNode[] = [databaseNode(c, 'appdb'), databaseNode(c, 'template1'), databaseNode(c, 'postgres')]
  const kids: Record<string, Children> = { [root.key]: { state: 'ready', nodes: dbs } }
  it('a connection shows how many databases are listed, "n of m" while system ones are hidden', () => {
    const hidden = flatten([root], kids, new Set([root.key]), '', false)[0]
    expect(hidden).toMatchObject({ kind: 'node', count: 2, total: 3 })
    const shown = flatten([root], kids, new Set([root.key]), '', true)[0]
    expect(shown).toMatchObject({ kind: 'node', count: 3 })
    expect(shown && 'total' in shown).toBe(false)
  })
  it('a database counts its schemas but not the folders of a MySQL-style database', () => {
    const db = databaseNode(c, 'appdb')
    const withSchemas: Record<string, Children> = { [db.key]: { state: 'ready', nodes: [schemaNode(c, 'appdb', 'public', false), schemaNode(c, 'appdb', 'pg_catalog', true)] } }
    expect(flatten([db], withSchemas, new Set([db.key]), '', false)[0]).toMatchObject({ count: 1, total: 2 })
    const folders: Record<string, Children> = { [db.key]: { state: 'ready', nodes: [{ kind: 'folder', key: 'f', label: 'Tables', connectionId: c, catalog: 'appdb', schema: 'appdb', objKind: 'table' }] } }
    expect(flatten([db], folders, new Set([db.key]), '', false)[0]).toMatchObject({ count: undefined })
  })
})

describe('split work area', () => {
  const conn = 'c1' as ConnectionId
  const reset = () => useWorkspace.setState({ tabs: [], activeId: null, closed: [], split: null })
  beforeEach(reset)
  const ids = () => useWorkspace.getState().tabs.map((t) => t.id)
  const open = (n: number) => Array.from({ length: n }, () => useWorkspace.getState().newConsole(conn))

  it('split right moves the tab to a second pane; the others stay in the first', () => {
    const [a, b, c] = open(3) as [string, string, string]
    useWorkspace.getState().splitTab(b, 'right')
    const s = useWorkspace.getState().split
    expect(s).toMatchObject({ dir: 'right', second: [b] })
    expect([a, b, c].map((id) => paneOf(s, id))).toEqual(['first', 'second', 'first'])
    expect(s?.active).toEqual({ first: c, second: b })
  })
  it('splitting the only tab of a pane copies it instead of leaving an empty pane', () => {
    const [a] = open(1) as [string]
    useWorkspace.getState().splitTab(a, 'down')
    expect(ids()).toHaveLength(2)
    expect(useWorkspace.getState().split?.dir).toBe('down')
    expect(paneOf(useWorkspace.getState().split, a)).toBe('first')
  })
  it('a tab opened while the second pane has focus joins that pane', () => {
    const [, b] = open(2) as [string, string]
    useWorkspace.getState().splitTab(b, 'right')
    const n = useWorkspace.getState().newConsole(conn)
    expect(paneOf(useWorkspace.getState().split, n)).toBe('second')
    useWorkspace.getState().activate(ids()[0] as string)
    const m = useWorkspace.getState().newConsole(conn)
    expect(paneOf(useWorkspace.getState().split, m)).toBe('first')
  })
  it('drag and drop moves a tab between panes; emptying a pane ends the split', () => {
    const [a, b, c] = open(3) as [string, string, string]
    useWorkspace.getState().splitTab(b, 'right')
    useWorkspace.getState().moveToPane(a, 'second')
    expect(useWorkspace.getState().split?.second).toEqual([b, a])
    useWorkspace.getState().moveToPane(c, 'second')
    expect(useWorkspace.getState().split).toBeNull() // the first pane is empty now
  })
  it('closing the last tab of the second pane ends the split; closing the active tab picks one of the same pane', () => {
    const [a, b, c] = open(3) as [string, string, string]
    useWorkspace.getState().splitTab(c, 'right')
    useWorkspace.getState().close(c)
    expect(useWorkspace.getState().split).toBeNull()
    expect(ids()).toEqual([a, b])
  })
  it('keeps only real tabs, saves as direction plus ids, and restores', () => {
    const [a, b] = open(2) as [string, string]
    useWorkspace.getState().splitTab(b, 'down')
    const saved = splitOf(useWorkspace.getState())
    expect(saved).toEqual({ dir: 'down', second: [b] })
    useWorkspace.setState({ split: null })
    useWorkspace.getState().restoreSplit({ dir: 'down', second: [b, 'gone'] })
    expect(useWorkspace.getState().split?.second).toEqual([b])
    expect(paneOf(useWorkspace.getState().split, a)).toBe('first')
    expect(normalizeSplit([], null, { dir: 'right', second: ['x'], active: { first: null, second: null } })).toBeNull()
  })
  it('close to the left keeps the tab and those after it', () => {
    const [a, b, c] = open(3) as [string, string, string]
    useWorkspace.getState().closeToLeft(b)
    expect(ids()).toEqual([b, c])
    expect(ids()).not.toContain(a)
  })
})

describe('status bar text and appearance', () => {
  it('writes count, sum and average, leaving out what the selection does not have', () => {
    expect(statsText({ count: 4, sum: 10, avg: 2.5 })).toBe('Count 4 · Sum 10 · Average 2.5')
    expect(statsText({ count: 3 })).toBe('Count 3')
    expect(statsText({ count: 1200, sum: 1234567.891234 })).toBe('Count 1,200 · Sum 1,234,567.8912')
  })
  it('applies an accent as an attribute, blue as none, and the font as a variable', () => {
    const root = document.createElement('html')
    applyAppearance({ ...DEFAULT_APPEARANCE, accent: 'violet', font: 'serif' }, root)
    expect(root.getAttribute('data-accent')).toBe('violet')
    expect(root.style.getPropertyValue('--font-ui')).toContain('Georgia')
    applyAppearance(DEFAULT_APPEARANCE, root)
    expect(root.hasAttribute('data-accent')).toBe(false)
    expect(root.style.getPropertyValue('--font-ui')).toBe('')
    expect(root.getAttribute('lang')).toBe('en')
  })
})

describe('database type catalog', () => {
  const types = [{ id: 'postgres', name: 'PostgreSQL', defaultPort: 5432, dialect: 'postgres', fileBased: false }, { id: 'sqlite', name: 'SQLite', defaultPort: null, dialect: 'sqlite', fileBased: true }]
  it('lists about forty types; the core\'s are ready, other SQL ones need a driver, stores are not supported', () => {
    expect(CATALOG.length).toBeGreaterThanOrEqual(40)
    const find = (id: string) => { const e = CATALOG.find((c) => c.id === id); if (!e) throw new Error(`no ${id} in the catalog`); return e }
    expect(statusOf(find('postgres'), types).kind).toBe('ready')
    expect(statusOf(find('clickhouse'), types).kind).toBe('driver')
    expect(statusOf(find('redis'), types).kind).toBe('unsupported')
  })
  it('searches by name and keeps categories that still have entries; a type the catalog lacks is added', () => {
    expect(grouped(types, 'click').flatMap((g) => g.entries.map((e) => e.name))).toEqual(['ClickHouse'])
    expect(grouped(types, 'zzz')).toEqual([])
    const extra = [...types, { id: 'newdb', name: 'NewDB', defaultPort: 1, dialect: 'x', fileBased: false }]
    expect(grouped(extra, 'newdb')[0]?.entries[0]?.id).toBe('newdb')
  })
})
