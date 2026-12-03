import { describe, expect, it } from 'vitest'
import { emptyForm, nextColor, validate } from '../src/features/connections/schema'
import { parseWorkspace } from '../src/state/persist'
import type { DatabaseType } from '../src/api/types'

const pg: DatabaseType = { id: 'postgres', name: 'PostgreSQL', defaultPort: 5432, dialect: 'postgres', fileBased: false }
const sqlite: DatabaseType = { id: 'sqlite', name: 'SQLite', defaultPort: null, dialect: 'sqlite', fileBased: true }

describe('connection form', () => {
  it('asks for a name and fills in the default port', () => {
    const f = emptyForm(pg)
    expect(f.port).toBe('5432')
    const r = validate(f, pg)
    expect(r.ok).toBe(false)
    if (!r.ok) expect(r.errors.name).toBe('Give the connection a name.')
  })
  it('rejects a bad port and an empty host', () => {
    const r = validate({ ...emptyForm(pg), name: 'x', host: ' ', port: '70000' }, pg)
    expect(r.ok).toBe(false)
    if (!r.ok) expect(Object.keys(r.errors).sort()).toEqual(['host', 'port'])
  })
  it('turns a valid form into the input the core takes, secret only when typed', () => {
    const r = validate({ ...emptyForm(pg), name: 'Shop', port: '5433' }, pg)
    expect(r).toMatchObject({ ok: true, value: { name: 'Shop', port: 5433, typeId: 'postgres', mode: 'read-only' } })
    expect(r.ok && 'secret' in r.value).toBe(false)
  })
  it('needs a file path, not a host, for file databases', () => {
    expect(validate({ ...emptyForm(sqlite), name: 'f' }, sqlite).ok).toBe(false)
    expect(validate({ ...emptyForm(sqlite), name: 'f', database: '/tmp/a.db' }, sqlite).ok).toBe(true)
  })
})

describe('saved workspace', () => {
  it('accepts what the UI wrote and rejects anything else', () => {
    const good = { schemaVersion: 1, tabs: [{ kind: 'console', id: 'a', title: 'console 1', connectionId: null, sql: 'select 1' }], activeTabId: 'a', resultMode: 'streamed', explorerWidth: 260, resultsHeight: 280 }
    expect(parseWorkspace(good)?.tabs).toHaveLength(1)
    expect(parseWorkspace({ ...good, schemaVersion: 2 })).toBeNull()
    expect(parseWorkspace(null)).toBeNull()
    expect(parseWorkspace({ ...good, tabs: [{ kind: 'weird' }] })).toBeNull()
  })
})

describe('nextColor', () => {
  it('hands out an unused colour, then cycles', () => {
    expect(nextColor([])).toBe('blue')
    expect(nextColor(['blue'])).not.toBe('blue')
    expect(nextColor(['blue', 'green'])).not.toMatch(/^(blue|green)$/)
    const all = ['blue', 'green', 'teal', 'violet', 'orange', 'pink', 'amber', 'red'] as const
    expect(all).toContain(nextColor(all))
  })
})
