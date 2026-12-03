// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { mcpConfigText } from '../src/api/ext'
import { applyAppearance, DEFAULT_APPEARANCE } from '../src/lib/appearance'
import { filterObjects } from '../src/features/explorer/ObjectListView'
import { objectFromKey } from '../src/features/explorer/InfoPanel'
import { menuFor } from '../src/features/explorer/nodeMenu'
import { driverActions, driverPathProblem, driverSize } from '../src/features/settings/DriversPage'
import { fieldOfError, proxyInput, testText, type ProxyForm } from '../src/features/settings/NetworkPage'
import { CoreError } from '../src/api/types'
import { navSchema } from '../src/state/navPrefs'

const form: ProxyForm = { mode: 'manual', host: '', port: '', user: '', password: '', clearPassword: false, bypass: '' }
const labels = (kind: Parameters<typeof menuFor>[0]['kind'], extra: object = {}) => menuFor({ kind, open: true, readOnly: false, reachable: true, expanded: false, ...extra }).flatMap((e) => (e.kind === 'item' ? [e.label] : []))

describe('proxy form', () => {
  const bad = (f: ProxyForm) => { const r = proxyInput(f); if (r.ok) throw new Error('expected a refusal'); return r }
  const good = (f: ProxyForm) => { const r = proxyInput(f); if (!r.ok) throw new Error(r.error); return r.input }
  it('system and off send only the mode and the bypass list', () => {
    expect(good({ ...form, mode: 'system', host: 'ignored', port: '9' })).toEqual({ mode: 'system', bypass: '' })
    expect(good({ ...form, mode: 'off', bypass: ' a.test, b.test ' })).toEqual({ mode: 'off', bypass: 'a.test, b.test' })
  })
  it('a manual proxy needs a host and a port from 1 to 65535, and names the field', () => {
    expect(bad(form)).toMatchObject({ field: 'host' })
    expect(bad({ ...form, host: 'p.test' })).toMatchObject({ field: 'port' })
    for (const port of ['0', '65536', 'x', '1.5', '-1']) expect(bad({ ...form, host: 'p.test', port }), port).toMatchObject({ field: 'port' })
    expect(good({ ...form, host: ' p.test ', port: '8080', user: ' me ' })).toEqual({ mode: 'manual', bypass: '', host: 'p.test', port: 8080, user: 'me' })
  })
  it('refuses a host with a scheme, a path or a user, and a bypass list over 2000 bytes', () => {
    for (const host of ['http://p.test', 'p.test/x', 'me@p.test', 'a b']) expect(bad({ ...form, host, port: '1' }), host).toMatchObject({ field: 'host' })
    expect(bad({ ...form, host: 'p.test', port: '1', bypass: 'é'.repeat(1001) })).toMatchObject({ field: 'bypass' })
    expect(good({ ...form, host: 'p.test', port: '1', bypass: 'a'.repeat(2000) }).bypass).toHaveLength(2000)
  })
  it('sends the password only when typed, never empty; clearPassword is its own flag; a password needs a user', () => {
    const m: ProxyForm = { ...form, host: 'p.test', port: '1', user: 'me' }
    expect('password' in good(m) || 'clearPassword' in good(m)).toBe(false)
    expect(good({ ...m, password: 'pw' }).password).toBe('pw')
    expect(good({ ...m, clearPassword: true, password: 'pw' })).toMatchObject({ clearPassword: true })
    expect('password' in good({ ...m, clearPassword: true, password: 'pw' })).toBe(false)
    expect(bad({ ...m, user: '', password: 'pw' })).toMatchObject({ field: 'user' })
  })
  it('reads the field out of a core error and words a test answer', () => {
    expect(fieldOfError(new CoreError({ code: 'INVALID_ARGUMENT', message: 'x', detail: 'field: proxy.port' }))).toBe('port')
    expect(fieldOfError(new CoreError({ code: 'INVALID_ARGUMENT', message: 'x', detail: 'field: password' }))).toBe('password')
    expect(fieldOfError(new CoreError({ code: 'INVALID_ARGUMENT', message: 'x', detail: 'field: other' }))).toBeNull()
    expect(fieldOfError(new Error('x'))).toBeNull()
    const base = { ok: true, stage: 'ok', message: '', mode: 'manual', viaProxy: true, proxy: 'p.test:3128', target: 'https://repo1.maven.org/maven2/', status: 200, durationMs: 40 } as const
    expect(testText(base)).toBe('Reached https://repo1.maven.org/maven2/ (HTTP 200) through the proxy p.test:3128 in 40 ms.')
    expect(testText({ ...base, viaProxy: false })).toContain('directly')
    expect(testText({ ...base, ok: false, stage: 'proxy_unreachable', message: 'Cannot reach the proxy at p.test:3128 (connection refused)' })).toBe('Cannot reach the proxy at p.test:3128 (connection refused)')
  })
})

describe('object list', () => {
  const t = (name: string) => ({ kind: 'table' as const, schema: 's', name })
  it('filters by name or comment, ignoring case', () => {
    const refs = [t('orders'), t('customers'), t('log')]
    const details = { customers: { comment: 'People who BUY' }, log: {} }
    expect(filterObjects(refs, details, '').map((r) => r.name)).toEqual(['orders', 'customers', 'log'])
    expect(filterObjects(refs, details, 'ORD').map((r) => r.name)).toEqual(['orders'])
    expect(filterObjects(refs, details, 'buy').map((r) => r.name)).toEqual(['customers'])
    expect(filterObjects(refs, details, 'zzz')).toEqual([])
  })
  it('the folder menu offers the list for tables and views only', () => {
    expect(labels('folder', { objKind: 'table' })[0]).toBe('Open table list')
    expect(labels('folder', { objKind: 'view' })[0]).toBe('Open view list')
    expect(labels('folder', { objKind: 'sequence' })).not.toContain('Open table list')
  })
})

describe('Copy MCP config', () => {
  it('is on the connection, schema and table menus, with both tool snippets', () => {
    for (const k of ['connection', 'schema', 'table'] as const) expect(labels(k), k).toContain('Copy MCP config')
    const text = mcpConfigText('http://127.0.0.1:7777/mcp')
    expect(text).toContain('claude mcp add --transport http dbview http://127.0.0.1:7777/mcp')
    expect(text).toContain('[mcp_servers.dbview]\nurl = "http://127.0.0.1:7777/mcp"')
  })
})

describe('appearance extras', () => {
  it('dimmed dark is an attribute that comes and goes', () => {
    const root = document.createElement('html')
    applyAppearance({ ...DEFAULT_APPEARANCE, dim: true }, root)
    expect(root.hasAttribute('data-dim')).toBe(true)
    applyAppearance(DEFAULT_APPEARANCE, root)
    expect(root.hasAttribute('data-dim')).toBe(false)
  })
  it('older saved appearance without dim, and the new start page and rail group, parse', () => {
    const r = navSchema.safeParse({ appearance: { accent: 'teal', font: 'system', language: 'en' }, startPage: 'chat', railMore: false })
    expect(r.success && r.data.appearance?.dim).toBe(false)
    expect(navSchema.safeParse({ startPage: 'elsewhere' }).success).toBe(false)
  })
})

describe('driver size', () => {
  it('reads as KB or MB', () => {
    expect(driverSize(undefined)).toBe('')
    expect(driverSize(10)).toBe('1 KB')
    expect(driverSize(2 * 1048576)).toBe('2.0 MB')
  })
})

describe('driver file and info panel', () => {
  it('a driver file is a .jar with a path', () => {
    expect(driverPathProblem('')).toMatch(/path/)
    expect(driverPathProblem('/x/driver.zip')).toMatch(/jar/)
    expect(driverPathProblem(' /x/Driver.JAR ')).toBeNull()
  })
  it('reads the object out of a tree key, and nothing from other nodes', () => {
    expect(objectFromKey('o|c1|cat|shop|table||orders|')).toEqual({ connectionId: 'c1', ref: { kind: 'table', schema: 'shop', name: 'orders', catalog: 'cat' } })
    expect(objectFromKey('o|c1||public|function||add|int')?.ref).toEqual({ kind: 'function', schema: 'public', name: 'add', args: 'int' })
    for (const k of [null, '', 'c|c1', 'd|c1|x', 'f|c1||s|table', 'o|c1||s|bogus||n|', 'o||||table||n|']) expect(objectFromKey(k), String(k)).toBeNull()
  })
})

describe('driver rows', () => {
  const d = (over: object) => ({ id: 'x', name: 'X', category: 'c', kind: 'jdbc', license: '', state: 'ready', reason: '', canDownload: false, canUpload: false, files: [], ...over }) as Parameters<typeof driverActions>[0]
  it('downloads a missing one, removes a ready jar driver, and leaves built-in and unsupported ones alone', () => {
    expect(driverActions(d({ state: 'driver_missing', canDownload: true, canUpload: true }))).toEqual({ download: true, upload: true, remove: false })
    expect(driverActions(d({ files: [{ name: 'a.jar', size: 1, sha256: '' }], canUpload: true }))).toEqual({ download: false, upload: true, remove: true })
    expect(driverActions(d({ kind: 'native' }))).toEqual({ download: false, upload: false, remove: false })
    expect(driverActions(d({ state: 'not_supported' }))).toEqual({ download: false, upload: false, remove: false })
  })
})
