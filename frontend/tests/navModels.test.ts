import { describe, expect, it } from 'vitest'
import type { HistoryRow, SavedQuery } from '../src/api/nav'
import { asConnectionId } from '../src/api/types'
import { caseKeywords } from '../src/features/settings/EditorPage'
import { menuFor, openActionFor, type MenuEntry, type MenuInput } from '../src/features/explorer/nodeMenu'
import { arrange, matches, parseQuery, type Entry } from '../src/features/palette/paletteModel'
import { tabLabel, tabMenuItems } from '../src/app/shell/TabStrip'
import { sinceIso, toRequest, NO_FILTERS } from '../src/state/history'
import { pushRecent, type Recent } from '../src/state/navPrefs'
import { groupByFolder } from '../src/state/saved'
import { credentialFromOptions, credentialOptions, driverOptions, tunnelChanged } from '../src/features/connections/tunnel'
import { qualifiedName, quoteIdent } from '../src/lib/names'

const labels = (l: readonly MenuEntry[]) => l.flatMap((e) => (e.kind === 'item' ? [e.label] : []))
const input = (over: Partial<MenuInput>): MenuInput => ({ kind: 'table', open: true, readOnly: false, reachable: true, expanded: false, ...over })

describe('node menus', () => {
  it('a table offers open, properties, DDL, copy names, refresh and the schema actions', () => {
    const l = labels(menuFor(input({})))
    for (const x of ['Open data', 'Properties', 'View DDL', 'New console with SELECT', 'Copy name', 'Copy qualified name', 'Refresh', 'Design table…', 'Rename…', 'Copy table…', 'Truncate…', 'Drop table…']) expect(l).toContain(x)
  })
  it('read-only connections keep schema actions visible but disabled, with the reason', () => {
    const drop = menuFor(input({ readOnly: true })).find((e) => e.kind === 'item' && e.action === 'drop')
    expect(drop?.kind === 'item' && drop.disabled).toMatch(/read-only/)
    const open = menuFor(input({ readOnly: true })).find((e) => e.kind === 'item' && e.action === 'open-data')
    expect(open?.kind === 'item' && open.disabled).toBeUndefined()
  })
  it('another PostgreSQL database cannot be opened here, and says why', () => {
    const e = menuFor(input({ kind: 'database', reachable: false })).find((x) => x.kind === 'item' && x.action === 'new-console')
    expect(e?.kind === 'item' && e.disabled).toMatch(/one database per connection/)
  })
  it('every node kind has a menu, with no separator at an edge or twice in a row', () => {
    for (const kind of ['group', 'connection', 'database', 'schema', 'folder', 'table', 'view', 'materialized_view', 'function', 'procedure', 'trigger', 'sequence', 'type', 'index'] as const) {
      const l = menuFor(input({ kind, objKind: 'table' }))
      expect(l.length, kind).toBeGreaterThan(0)
      expect(l[0]?.kind, kind).not.toBe('separator')
      expect(l[l.length - 1]?.kind, kind).not.toBe('separator')
      l.forEach((e, i) => { if (e.kind === 'separator') expect(l[i + 1]?.kind, kind).not.toBe('separator') })
    }
  })
  it('routines, triggers and sequences show their DDL; relations open data', () => {
    expect(openActionFor('function')).toBe('ddl')
    expect(openActionFor('trigger')).toBe('ddl')
    expect(openActionFor('table')).toBe('open-data')
    expect(openActionFor('materialized_view')).toBe('open-data')
    expect(labels(menuFor(input({ kind: 'sequence' })))).toContain('View DDL')
  })
  it('the connection menu lists close only while it is open', () => {
    expect(labels(menuFor(input({ kind: 'connection', open: true })))).toContain('Close connection')
    expect(labels(menuFor(input({ kind: 'connection', open: false })))).not.toContain('Close connection')
  })
})

describe('names', () => {
  it('quotes by database', () => {
    expect(quoteIdent('postgres', 'a"b')).toBe('"a""b"')
    expect(quoteIdent('mysql', 'a`b')).toBe('`a``b`')
    expect(qualifiedName('postgres', { schema: 'shop', name: 'orders' })).toBe('"shop"."orders"')
    expect(qualifiedName('mysql', { catalog: 'w2', schema: 'w2', name: 'pets' })).toBe('`w2`.`pets`')
  })
})

describe('recents', () => {
  const t = (name: string): Recent => ({ kind: 'table', connectionId: 'c', ref: { schema: 's', name, kind: 'table' } })
  it('newest first, no duplicates, at most 12', () => {
    let l: readonly Recent[] = []
    for (let i = 0; i < 20; i++) l = pushRecent(l, t(`t${i}`))
    expect(l).toHaveLength(12)
    expect(l[0]).toEqual(t('t19'))
    l = pushRecent(l, t('t10'))
    expect(l[0]).toEqual(t('t10'))
    expect(l.filter((x) => x.kind === 'table' && x.ref.name === 't10')).toHaveLength(1)
  })
})

describe('palette model', () => {
  const e = (id: string, group: Entry['group']): Entry => ({ id, group, title: id, run: () => undefined })
  it('reads the prefix', () => {
    expect(parseQuery('> run')).toEqual({ mode: 'commands', text: 'run' })
    expect(parseQuery('@orders')).toEqual({ mode: 'objects', text: 'orders' })
    expect(parseQuery('/ top')).toEqual({ mode: 'saved', text: 'top' })
    expect(parseQuery(' plain ')).toEqual({ mode: 'all', text: 'plain' })
  })
  it('shows only recents and commands before anything is typed, then all groups in order', () => {
    const all = [e('o', 'Objects'), e('c', 'Commands'), e('r', 'Recent'), e('s', 'Saved queries')]
    expect(arrange(all, '').map((x) => x.id)).toEqual(['r', 'c'])
    expect(arrange(all, 'x').map((x) => x.id)).toEqual(['r', 'c', 's', 'o'])
    expect(arrange(all, 'x', 2)).toHaveLength(2)
  })
  it('matches case-insensitively', () => { expect(matches('New Console', 'console')).toBe(true); expect(matches('abc', 'x')).toBe(false) })
})

describe('saved queries', () => {
  const q = (name: string, folder?: string, sql = 'select 1'): SavedQuery => ({ id: name, name, ...(folder ? { folder } : {}), sql, createdAt: '', updatedAt: '' })
  it('groups by folder (top level last), sorted by name, and filters by name or SQL', () => {
    const g = groupByFolder([q('b'), q('a', 'Reports'), q('c', 'Reports', 'select orders'), q('z', 'Admin')], '')
    expect(g.map((x) => x.folder)).toEqual(['Admin', 'Reports', ''])
    expect(g[1]?.items.map((x) => x.name)).toEqual(['a', 'c'])
    expect(groupByFolder([q('a'), q('c', undefined, 'select orders')], 'orders').flatMap((x) => x.items.map((i) => i.name))).toEqual(['c'])
  })
})

describe('history filters', () => {
  const now = new Date(2026, 11, 2, 15, 30)
  it('turns the time choice into a start time', () => {
    expect(sinceIso('any', now)).toBeUndefined()
    expect(sinceIso('hour', now)).toBe(new Date(now.getTime() - 3_600_000).toISOString())
    expect(sinceIso('today', now)).toBe(new Date(2026, 11, 2).toISOString())
    expect(sinceIso('week', now)).toBe(new Date(now.getTime() - 7 * 86_400_000).toISOString())
  })
  it('sends only the filters that are set', () => {
    expect(toRequest(NO_FILTERS, now)).toEqual({})
    expect(toRequest({ ...NO_FILTERS, search: ' x ', status: 'failed', kind: 'query', connectionId: 'c1' }, now)).toEqual({ search: 'x', status: 'failed', kind: 'query', connectionId: 'c1' })
  })
  it('types are what the core sends', () => { const r: HistoryRow['status'] = 'blocked'; expect(r).toBe('blocked') })
})

describe('editor preview and tab menu', () => {
  it('writes keywords in the chosen case and leaves comments alone', () => {
    expect(caseKeywords('select a from b', 'upper')).toBe('SELECT a FROM b')
    expect(caseKeywords('SELECT a FROM b', 'lower')).toBe('select a from b')
    expect(caseKeywords('select a', 'keep')).toBe('select a')
    expect(caseKeywords('-- select from', 'upper')).toBe('-- select from')
  })
  it('the tab menu: left and right only when something is there; pin says unpin for a pinned tab; split and copy reference are listed', () => {
    const act = { rename: () => undefined, togglePin: () => undefined, duplicate: () => undefined, copyReference: () => undefined, close: () => undefined, closeOthers: () => undefined, closeToLeft: () => undefined, closeToRight: () => undefined, closeAll: () => undefined, splitRight: () => undefined, splitDown: () => undefined }
    const tab = { kind: 'console', id: 't', title: 'x', connectionId: null, sql: '' } as const
    expect(labels(tabMenuItems(tab, 0, 3, act) as never)).toEqual(['Pin', 'Rename…', 'Close', 'Close others', 'Close to the right', 'Close all', 'Duplicate', 'Copy reference', 'Split right', 'Split down'])
    expect(labels(tabMenuItems({ ...tab, pinned: true }, 2, 3, act) as never)).toEqual(['Unpin', 'Rename…', 'Close', 'Close others', 'Close to the left', 'Close all', 'Duplicate', 'Copy reference', 'Split right', 'Split down'])
    expect(labels(tabMenuItems(tab, 1, 3, act) as never)).toContain('Close to the left')
  })
  it('a tab reads object[connection]', () => {
    expect(tabLabel('orders', 'Shop')).toBe('orders[Shop]')
    expect(tabLabel('console 1', undefined)).toBe('console 1')
  })
})

describe('connection form helpers', () => {
  it('tunnel settings: changed or not (the F8 rule)', () => {
    const saved = { 'tunnel.kind': 'ssh', 'tunnel.ssh.host': 'b', 'tunnel.ssh.user': 'me', 'tunnel.ssh.auth': 'password' }
    expect(tunnelChanged(saved, 'ssh', { 'ssh.host': 'b', 'ssh.user': 'me', 'ssh.auth': 'password' })).toBe(false)
    expect(tunnelChanged(saved, 'ssh', { 'ssh.host': 'other', 'ssh.user': 'me', 'ssh.auth': 'password' })).toBe(true)
    expect(tunnelChanged(saved, '', {})).toBe(true)
  })
  it('credential settings round-trip, and driver options are the rest', () => {
    const o = { 'credential.kind': 'aws-rds-iam', 'credential.aws.region': 'eu-west-1', 'tunnel.kind': 'ssh', applicationName: 'x' }
    expect(credentialFromOptions(o)).toEqual({ kind: 'aws-rds-iam', values: { 'aws.region': 'eu-west-1' } })
    expect(credentialOptions('aws-rds-iam', { 'aws.region': 'eu-west-1', 'aws.profile': ' ' })).toEqual({ 'credential.kind': 'aws-rds-iam', 'credential.aws.region': 'eu-west-1' })
    expect(credentialOptions('', { x: 'y' })).toEqual({})
    expect(driverOptions(o)).toEqual({ applicationName: 'x' })
  })
  it('ids stay branded', () => { expect(asConnectionId('a')).toBe('a') })
})
