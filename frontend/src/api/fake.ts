// In-memory stand-in for the core. Used by unit tests, the grid spike page and
// UI work without a backend. It mimics the contract's shapes and errors, not its speed.
import { looksLikeWrite, splitStatements } from '../lib/sql'
import { createFakeAi } from './fakeAi'
import { noDataApi } from './data'
import { unsupportedNav } from './fakeNav'
import type { NavApi } from './nav'
import { unsupportedWork } from './fakeWork'
import {
  asConnectionId, asExecutionId, asSessionId, AccessMode, CoreError, DEFAULT_SETTINGS, ErrorCode,
  type Api, type Cell, type ColumnInfo, type ConnectionId, type ConnectionInput, type ConnectionSummary, type CoreEvent,
  type DatabaseType, type ExecuteMode, type ExecutionId, type ExecutionInfo,
  type HistoryItem, type ObjectRef, type Page, type Row, type SessionId, type SessionInfo,
  type Settings, type TableColumn, type TestReport, type TestStep, type CellKind,
} from './types'

const TYPES: readonly DatabaseType[] = [
  { id: 'postgres', name: 'PostgreSQL', dialect: 'postgres', defaultPort: 5432, fileBased: false },
  { id: 'mysql', name: 'MySQL', dialect: 'mysql', defaultPort: 3306, fileBased: false },
  { id: 'mariadb', name: 'MariaDB', dialect: 'mysql', defaultPort: 3306, fileBased: false },
  { id: 'sqlite', name: 'SQLite', dialect: 'sqlite', defaultPort: null, fileBased: true },
]


const text = (s: string): Cell => ({ kind: 'text', text: s, truncated: false, size: s.length })
const int = (n: number): Cell => ({ kind: 'int', text: String(n) })
const nul: Cell = { kind: 'null' }

type FakeTable = {
  readonly name: string
  readonly rows: number
  readonly columns: readonly TableColumn[]
  readonly gen: (i: number) => Row
}
const col = (name: string, typeName: string, primaryKey = false): TableColumn => ({ name, typeName, primaryKey, nullable: !primaryKey })
const kindOf = (typeName: string): CellKind => (typeName === 'bigint' || typeName === 'integer' ? 'int' : typeName === 'numeric' ? 'decimal' : typeName === 'timestamptz' ? 'time' : 'text')
const info = (c: TableColumn): ColumnInfo => ({ name: c.name, typeName: c.typeName, kind: kindOf(c.typeName) })

export const BIG_ROWS = 1_000_000
const TABLES: readonly FakeTable[] = [
  {
    name: 'big_table', rows: BIG_ROWS,
    columns: [col('id', 'bigint', true), col('name', 'text'), col('value', 'numeric'), col('created', 'timestamptz'), col('note', 'text')],
    gen: (i) => [int(i + 1), text(`item-${i + 1}`), { kind: 'decimal', text: (((i * 7919) % 100000) / 100).toFixed(2) },
      { kind: 'time', text: new Date(Date.UTC(2024, 0, 1) + i * 1000).toISOString() }, i % 5 === 0 ? nul : text(`note ${i}`)],
  },
  {
    name: 'orders', rows: 1200,
    columns: [col('id', 'integer', true), col('customer', 'text'), col('total', 'numeric'), col('status', 'text')],
    gen: (i) => [int(i + 1), text(`customer ${i % 50}`), { kind: 'decimal', text: ((i * 37) % 900 + 10).toFixed(2) }, text(['new', 'paid', 'shipped'][i % 3] ?? 'new')],
  },
  {
    name: 'users', rows: 50,
    columns: [col('id', 'integer', true), col('email', 'text'), col('name', 'text'), col('bio', 'text')],
    gen: (i) => [int(i + 1), text(`user${i + 1}@example.test`), text(`User ${i + 1}`), i === 2 ? { kind: 'text', text: 'long bio '.repeat(60), truncated: false, size: 540 } : nul],
  },
]
const VIEWS = ['order_totals']

type Exec = {
  readonly info: ExecutionInfo
  readonly sessionId: SessionId
  readonly table: FakeTable | null
  readonly columns: readonly TableColumn[]
  readonly total: number
  readonly rowAt: (i: number) => Row
  timer: ReturnType<typeof setTimeout> | undefined
  finished: boolean
}

const load = <T>(key: string, fallback: T): T => {
  try {
    const raw = localStorage.getItem(key)
    return raw === null ? fallback : (JSON.parse(raw) as T)
  } catch {
    return fallback
  }
}
const save = (key: string, v: unknown) => {
  try { localStorage.setItem(key, JSON.stringify(v)) } catch { /* private mode: the fake just forgets */ }
}

export type FakeOptions = { readonly persist?: boolean; readonly latencyMs?: number }

export function createFakeApi(options: FakeOptions = {}): Api {
  const persist = options.persist ?? false
  const latency = options.latencyMs ?? 0
  const handlers = new Set<(e: CoreEvent) => void>()
  const emit = (e: CoreEvent) => handlers.forEach((h) => h(e))
  const wait = <T>(v: T): Promise<T> => (latency ? new Promise((r) => setTimeout(() => r(v), latency)) : Promise.resolve(v))

  let connections: ConnectionSummary[] = persist ? load('dbview.fake.connections', []) : []
  let settings: Settings = persist ? load('dbview.fake.settings', DEFAULT_SETTINGS) : DEFAULT_SETTINGS
  let workspace: unknown = persist ? load<unknown>('dbview.fake.workspace', null) : null
  const history: HistoryItem[] = persist ? load('dbview.fake.history', []) : []
  const sessions = new Map<SessionId, SessionInfo>()
  const execs = new Map<ExecutionId, Exec>()
  const overrides = new Map<string, Cell>() // `${table}:${row}:${col}`
  let seq = 0
  const trusted = new Set<string>()
  const unknownSshHost = (o: Readonly<Record<string, string>>): string | false => {
    const host = `${o['tunnel.ssh.host'] ?? 'bastion'}:${o['tunnel.ssh.port'] ?? '22'}`
    return trusted.has(host) ? false : host
  }
  const hostKeyError = (host: string): CoreError => new CoreError({ code: 'TUNNEL_FAILED', message: 'The SSH server is not known yet.', detail: `${host} ssh-ed25519 SHA256:FAKEfingerprint0123456789abcdefghijklmnopqrs`, nextAction: 'trust_host_key' })
  const nextId = (p: string) => `${p}-${++seq}-${Math.random().toString(36).slice(2, 8)}`

  const persistAll = () => {
    if (!persist) return
    save('dbview.fake.connections', connections); save('dbview.fake.settings', settings)
    save('dbview.fake.workspace', workspace); save('dbview.fake.history', history.slice(0, 200))
  }

  const connOf = (id: ConnectionId): ConnectionSummary => {
    const c = connections.find((x) => x.id === id)
    if (!c) throw new CoreError({ code: ErrorCode.NotFound, message: 'Connection not found' })
    return c
  }
  const sessionOf = (id: SessionId): SessionInfo => {
    const s = sessions.get(id)
    if (!s) throw new CoreError({ code: ErrorCode.SessionClosed, message: 'Session closed', hint: 'Reopen the connection.' })
    return s
  }
  const tableOf = (name: string): FakeTable | undefined => TABLES.find((t) => t.name === name.replace(/^"?public"?\./, '').replace(/"/g, ''))

  function testSteps(input: ConnectionInput): readonly TestStep[] {
    const steps: TestStep[] = []
    const ok = (name: string): void => { steps.push({ name, ok: true, durationMs: 3 }) }
    const fail = (name: string, message: string): readonly TestStep[] => { steps.push({ name, ok: false, durationMs: 4, message }); return steps }
    if (input.host.includes('invalid')) return fail('Resolve host name', `Cannot resolve ${input.host}`)
    ok('Resolve host name')
    if (input.port === 1) return fail('Open network connection', 'Connection refused')
    ok('Open network connection'); ok('Negotiate TLS')
    if (input.secret === 'wrong') return fail('Authenticate', 'Password authentication failed')
    ok('Authenticate'); ok('Run test query')
    return steps
  }

  function buildExec(sessionId: SessionId, sql: string, index: number, count: number, mode: ExecuteMode, pageSize: number): { exec: Exec; delayMs: number } {
    const info: ExecutionInfo = { executionId: asExecutionId(nextId('exec')), sessionId, statementIndex: index + 1, statementCount: count, sql, mode, pageSize }
    const s = sql.replace(/;\s*$/, '').trim()
    const base = { info, sessionId, timer: undefined, finished: false } as const
    const single = (name: string, value: Cell): Exec => ({ ...base, table: null, columns: [col(name, 'text')], total: 1, rowAt: () => [value] })
    let m: RegExpExecArray | null
    if ((m = /^select\s+pg_sleep\(\s*([\d.]+)\s*\)$/i.exec(s))) return { exec: single('pg_sleep', text('')), delayMs: Number(m[1]) * 1000 }
    if ((m = /^select\s+generate_series\(\s*1\s*,\s*(\d+)\s*\)$/i.exec(s))) {
      const n = Number(m[1])
      return { exec: { ...base, table: null, columns: [col('generate_series', 'integer')], total: n, rowAt: (i) => [int(i + 1)] }, delayMs: 0 }
    }
    if ((m = /^select\s+(.+?)\s+from\s+([\w."]+)(?:\s+limit\s+(\d+))?$/i.exec(s))) {
      const t = tableOf(m[2] ?? '')
      if (!t) throw new CoreError({ code: ErrorCode.DatabaseError, message: `relation "${m[2]}" does not exist`, detail: 'SQLSTATE 42P01', hint: 'Check the table name and schema.' })
      const wanted = (m[1] ?? '*').split(',').map((x) => x.trim())
      const idx = wanted[0] === '*' ? t.columns.map((_, i) => i) : wanted.map((w) => t.columns.findIndex((c) => c.name === w))
      if (idx.includes(-1)) throw new CoreError({ code: ErrorCode.DatabaseError, message: 'column does not exist', detail: 'SQLSTATE 42703' })
      const limit = m[3] ? Math.min(Number(m[3]), t.rows) : t.rows
      const rowAt = (i: number): Row => {
        const raw = t.gen(i)
        return idx.map((ci) => overrides.get(`${t.name}:${i}:${ci}`) ?? raw[ci] ?? nul)
      }
      return { exec: { ...base, table: wanted[0] === '*' ? t : null, columns: idx.map((ci) => t.columns[ci] ?? col('?', 'text')), total: limit, rowAt }, delayMs: 0 }
    }
    if ((m = /^select\s+(.+)$/i.exec(s)) && !/\bfrom\b/i.test(s)) return { exec: single('?column?', text((m[1] ?? '').replace(/^'|'$/g, ''))), delayMs: 0 }
    if (looksLikeWrite(s)) return { exec: { ...base, table: null, columns: [], total: 0, rowAt: () => [] }, delayMs: 0 }
    throw new CoreError({ code: ErrorCode.SyntaxError, message: 'syntax error at or near "' + (s.split(/\s+/)[0] ?? '') + '"', detail: 'SQLSTATE 42601' })
  }

  function run(exec: Exec, conn: ConnectionSummary, delayMs: number, mode: ExecuteMode, pageSize: number): void {
    const started = Date.now()
    const log = (ok: boolean, rows: number | null) => {
      history.unshift({ id: nextId('h'), sql: exec.info.sql, connectionName: conn.name, at: new Date().toISOString(), durationMs: Date.now() - started, status: ok ? 'done' : 'failed', rows })
      persistAll()
    }
    const fail = (error: CoreError) => {
      exec.finished = true; log(false, null); emit({ type: 'query.failed', executionId: exec.info.executionId, error })
    }
    exec.timer = setTimeout(() => {
      if (exec.columns.length === 0) { // write statement
        if (conn.mode === AccessMode.ReadOnly) return fail(new CoreError({ code: ErrorCode.ReadonlyBlocked, message: 'This connection is read-only', hint: 'Switch the connection to Full access, or run on a replica.' }))
        exec.finished = true; log(true, null)
        return emit({ type: 'query.done', executionId: exec.info.executionId, rowCount: null, rowsAffected: 1, durationMs: Date.now() - started, hasMore: false })
      }
      emit({ type: 'query.started', executionId: exec.info.executionId })
      emit({ type: 'query.columns', executionId: exec.info.executionId, columns: exec.columns.map(info) })
      const first = Math.min(exec.total, mode === 'paged' ? pageSize : 200)
      emit({ type: 'query.rows', executionId: exec.info.executionId, firstRow: 0, rows: Array.from({ length: first }, (_, i) => exec.rowAt(i)), hasMore: first < exec.total })
      exec.timer = setTimeout(() => {
        exec.finished = true; log(true, exec.total)
        emit({ type: 'query.done', executionId: exec.info.executionId, rowCount: exec.total, rowsAffected: null, durationMs: Date.now() - started, hasMore: false })
      }, exec.total > 100_000 ? 200 : 0)
    }, delayMs)
  }

  // The in-memory core has one schema with tables and views: the tree and the detail view read those.
  const nav: NavApi = {
    ...unsupportedNav,
    listSchemaItems: (sid) => { sessionOf(sid); return wait([{ name: 'public', system: false }]) },
    listObjectsIn: (sid, req) => {
      sessionOf(sid)
      const names = req.kind === 'table' ? TABLES.map((t) => t.name) : req.kind === 'view' ? VIEWS : []
      return wait(names.map((name): ObjectRef => ({ schema: req.schema ?? 'public', name, kind: req.kind })))
    },
    getTableInfo: (sid, ref) => {
      sessionOf(sid)
      const t = tableOf(ref.name)
      const cols = t?.columns ?? [col('id', 'integer', true), col('total', 'numeric')]
      return wait({
        ref, primaryKey: cols.filter((c) => c.primaryKey).map((c) => c.name), indexes: [], foreignKeys: [], uniques: [], checks: [],
        columns: cols.map((c, i) => ({ position: i + 1, name: c.name, typeName: c.typeName, nullable: c.nullable })),
      })
    },
  }

  return {
    name: 'fake',
    data: noDataApi,
    nav,
    listDatabaseTypes: () => wait(TYPES),
    listConnections: () => wait(connections),
    saveConnection: (input) => {
      const { secret, ...rest } = input
      const saved: ConnectionSummary = { ...rest, groupId: rest.groupId ?? '', position: connections.length, options: rest.options ?? {}, id: input.id ?? asConnectionId(nextId('conn')), hasSecret: Boolean(secret) }
      connections = connections.some((c) => c.id === saved.id) ? connections.map((c) => (c.id === saved.id ? saved : c)) : [...connections, saved]
      persistAll()
      return wait(saved)
    },
    deleteConnection: (id) => { connections = connections.filter((c) => c.id !== id); persistAll(); return wait(undefined) },
    testConnection: (input) => {
      const steps = testSteps(input)
      const hostKey = input.options?.['tunnel.kind'] === 'ssh' && unknownSshHost(input.options)
      if (hostKey && steps.every((s) => s.ok)) return wait<TestReport>({ ok: false, steps: [...steps, { name: 'Authenticate SSH', ok: false, durationMs: 5, message: 'Unknown SSH server' }], error: hostKeyError(hostKey) })
      return wait<TestReport>({ ok: steps.every((s) => s.ok), steps })
    },
    setTunnelSecret: () => wait(undefined),
    trustHostKey: (req) => {
      if (!req.fingerprint.startsWith('SHA256:')) return Promise.reject(new CoreError({ code: ErrorCode.InvalidArgument, message: 'Give the SHA256 fingerprint that was shown.' }))
      trusted.add(req.host)
      if (req.connectionId) emit({ type: 'tunnel.state', connectionId: req.connectionId, kind: 'ssh', state: 'up' })
      return wait(undefined)
    },
    ...createFakeAi(emit),
    openConnection: (id) => {
      const c = connOf(id)
      const key = c.options['tunnel.kind'] === 'ssh' && unknownSshHost(c.options)
      if (key) return Promise.reject(hostKeyError(key))
      if (c.options['tunnel.kind'] === 'ssh') emit({ type: 'tunnel.state', connectionId: c.id, kind: 'ssh', state: 'up' })
      const s: SessionInfo = { sessionId: asSessionId(nextId('sess')), connectionId: c.id, serverVersion: 'fake 1.0', schema: 'public', catalog: '' }
      sessions.set(s.sessionId, s)
      emit({ type: 'connection.state', connectionId: id, state: 'open' })
      return wait(s)
    },
    closeConnection: (id) => { emit({ type: 'connection.state', connectionId: id, state: 'closed' }); return wait(undefined) },
    openSession: (id) => {
      const c = connOf(id)
      const s: SessionInfo = { sessionId: asSessionId(nextId('sess')), connectionId: c.id, serverVersion: 'fake 1.0', schema: 'public', catalog: '' }
      sessions.set(s.sessionId, s)
      return wait(s)
    },
    closeSession: (id) => { sessions.delete(id); return wait(undefined) },
    listSchemas: (s) => { sessionOf(s); return wait(['public']) },
    listObjects: (s, schema, kind) => {
      sessionOf(s)
      const names = kind === 'table' ? TABLES.map((t) => t.name) : VIEWS
      return wait(names.map((name): ObjectRef => ({ schema, name, kind })))
    },
    getTable: (s, ref) => {
      sessionOf(s)
      const t = tableOf(ref.name)
      return wait({ ref, columns: t?.columns ?? [col('id', 'integer', true), col('total', 'numeric')] })
    },
    execute: ({ sessionId, sql, mode, pageSize, approved }) => {
      const sess = sessionOf(sessionId)
      const conn = connOf(sess.connectionId)
      const statements = splitStatements(sql)
      if (conn.mode === AccessMode.ReadOnly && statements.some((s) => looksLikeWrite(s.text))) {
        return Promise.reject(new CoreError({ code: ErrorCode.ReadonlyBlocked, message: 'This connection is read-only', hint: 'Switch the connection to Full access, or run on a replica.', nextAction: 'change_mode' }))
      }
      if (conn.mode === AccessMode.Ask && !approved && statements.some((s) => looksLikeWrite(s.text))) {
        return Promise.reject(new CoreError({ code: ErrorCode.NeedsApproval, message: 'This connection asks before running writes', nextAction: 'confirm' }))
      }
      if (statements.length === 0) return Promise.reject(new CoreError({ code: ErrorCode.InvalidArgument, message: 'Nothing to run' }))
      const infos: ExecutionInfo[] = []
      for (const [i, st] of statements.entries()) {
        let built: { exec: Exec; delayMs: number }
        try { built = buildExec(sessionId, st.text, i, statements.length, mode, pageSize) } catch (e) {
          if (!(e instanceof CoreError)) throw e
          // Failure surfaces as an event, like the real core, so the result tab shows the error.
          const failed: ExecutionInfo = { executionId: asExecutionId(nextId('exec')), sessionId, statementIndex: i + 1, statementCount: statements.length, sql: st.text, mode, pageSize }
          infos.push(failed)
          setTimeout(() => emit({ type: 'query.failed', executionId: failed.executionId, error: e }), 0)
          continue
        }
        execs.set(built.exec.info.executionId, built.exec)
        infos.push(built.exec.info)
        run(built.exec, conn, built.delayMs, mode, pageSize)
      }
      return wait(infos)
    },
    fetchPage: (e, from, count) => {
      const x = execs.get(e)
      if (!x) return Promise.reject(new CoreError({ code: ErrorCode.NotFound, message: 'Result was closed' }))
      const n = Math.max(0, Math.min(count, x.total - from))
      return wait<Page>({ firstRow: from, rows: Array.from({ length: n }, (_, i) => x.rowAt(from + i)), hasMore: from + n < x.total })
    },
    getPage: (e, page) => {
      const x = execs.get(e)
      if (!x) return Promise.reject(new CoreError({ code: ErrorCode.NotFound, message: 'Result was closed' }))
      const size = x.info.pageSize
      const from = (page - 1) * size
      const n = Math.max(0, Math.min(size, x.total - from))
      return wait<Page>({ firstRow: from, rows: Array.from({ length: n }, (_, i) => x.rowAt(from + i)), hasMore: from + n < x.total, page })
    },
    cancel: (e) => {
      const x = execs.get(e)
      if (x && !x.finished) {
        clearTimeout(x.timer); x.finished = true
        emit({ type: 'query.failed', executionId: e, error: new CoreError({ code: ErrorCode.Cancelled, message: 'Cancelled' }) })
      }
      return wait(undefined)
    },
    closeExecution: (e) => { execs.delete(e); return wait(undefined) },
    listHistory: () => wait(history),
    work: unsupportedWork,
    getSettings: () => wait(settings),
    updateSettings: (patch) => { settings = { ...settings, ...patch }; persistAll(); return wait(settings) },
    getWorkspaceState: () => wait(workspace),
    saveWorkspaceState: (s) => { workspace = s; persistAll(); return wait(undefined) },
    uiReady: () => wait(undefined),
    onEvent: (h) => { handlers.add(h); return () => { handlers.delete(h) } },
  }
}
