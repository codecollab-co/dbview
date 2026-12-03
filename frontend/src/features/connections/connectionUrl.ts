// Connection strings: what the form's URL field shows (built from the fields) and what it accepts when one is pasted.
// Pure, no network. A password is read from a pasted URL but never written back into the one shown (it would end up on the clipboard).
import type { TlsMode } from '../../api/types'

export type UrlFields = { readonly host: string; readonly port: string; readonly database: string }

export type ParsedUrl = {
  /** The database type the scheme names, or null for a bare file path. */
  readonly typeId: string | null
  readonly host: string
  /** '' when the URL gives none: the type's default port stays. */
  readonly port: string
  /** The database name, or the file path for SQLite. */
  readonly database: string
  readonly user?: string
  readonly secret?: string
  readonly tls?: TlsMode
  /** Names (never values) of the parameters the form has no field for. */
  readonly ignored: readonly string[]
}
export type UrlResult = { readonly ok: true; readonly value: ParsedUrl } | { readonly ok: false; readonly reason: string }

const MAX_LENGTH = 4096
const SCHEMES: Readonly<Record<string, string>> = {
  postgresql: 'postgres', postgres: 'postgres', pgsql: 'postgres',
  mysql: 'mysql', mariadb: 'mariadb',
  sqlserver: 'mssql', mssql: 'mssql',
  oracle: 'oracle',
  sqlite: 'sqlite', file: 'sqlite',
}
const JDBC_SCHEME: Readonly<Record<string, string>> = { postgres: 'postgresql', mysql: 'mysql', mariadb: 'mariadb' }
const fail = (reason: string): UrlResult => ({ ok: false, reason })

const decode = (s: string): string | null => { try { return decodeURIComponent(s) } catch { return null } }
const hostText = (h: string): string => (h.includes(':') && !h.startsWith('[') ? `[${h}]` : h)

/** What the URL field shows for the fields. An unknown type has no URL form ('' is returned). Passwords are never part of it. */
export function formatConnectionUrl(typeId: string, f: UrlFields): string {
  const hostPort = `${hostText(f.host)}${f.port ? `:${f.port}` : ''}`
  switch (typeId) {
    case 'postgres': case 'mysql': case 'mariadb':
      return `jdbc:${JDBC_SCHEME[typeId]}://${hostPort}${f.database ? `/${encodeURIComponent(f.database)}` : ''}`
    case 'mssql': return `jdbc:sqlserver://${hostPort}${f.database ? `;databaseName={${f.database.replaceAll('}', '}}')}}` : ''}`
    case 'oracle': return `jdbc:oracle:thin:@//${hostPort}${f.database ? `/${encodeURIComponent(f.database)}` : ''}`
    case 'sqlite': return f.database ? `jdbc:sqlite:${f.database.replace(/[%?#]/g, (c) => encodeURIComponent(c))}` : ''
    default: return ''
  }
}

function tlsOf(v: string): TlsMode | undefined {
  switch (v.toLowerCase().replaceAll('_', '-')) {
    case 'disable': case 'disabled': case 'false': case 'no': return 'disable'
    case 'allow': case 'prefer': case 'preferred': return 'prefer'
    case 'require': case 'required': case 'true': case 'yes': return 'require'
    // Stricter than asked is safe; weaker is not.
    case 'verify-ca': case 'verify-full': case 'verify-identity': return 'verify-full'
    default: return undefined
  }
}

type Props = { user?: string; secret?: string; tls?: TlsMode; database?: string; ignored: string[] }
/** Applies one `key=value` parameter; a key the form has no field for goes to `ignored`. */
function applyParam(p: Props, key: string, raw: string): void {
  const k = key.toLowerCase()
  const v = raw
  if (k === 'user' || k === 'username' || k === 'uid') p.user = v
  else if (k === 'password' || k === 'pwd') p.secret = v
  else if (k === 'database' || k === 'databasename') p.database = v
  else if (k === 'sslmode' || k === 'ssl' || k === 'usessl' || k === 'encrypt') { const t = tlsOf(v); if (t) p.tls = t; else p.ignored.push(key) }
  else p.ignored.push(key)
}

function splitHostPort(text: string): { host: string; port: string } | string {
  const m = /^(\[[^\]]*\]|[^:[\]]*)(?::(\d*))?$/.exec(text)
  if (!m) return 'The host and port are not valid.'
  const host = m[1] ?? ''
  const port = m[2] ?? ''
  if (host === '') return 'The URL has no host.'
  if (/\s/.test(host)) return 'The host must not contain spaces.'
  if (port !== '' && !(Number(port) >= 1 && Number(port) <= 65535)) return 'The port must be between 1 and 65535.'
  return { host: host.startsWith('[') ? host.slice(1, -1) : host, port }
}

function sqlitePath(rest: string): UrlResult {
  let p = rest.startsWith('//') ? rest.slice(2) : rest
  const q = p.indexOf('?')
  const query = q >= 0 ? p.slice(q + 1) : ''
  if (q >= 0) p = p.slice(0, q)
  p = decode(p) ?? p // a path with a lone % is taken as typed
  if (p.trim() === '') return fail('The SQLite URL has no file path.')
  const ignored = query ? query.split('&').map((x) => x.split('=')[0] ?? '').filter((x) => x !== '') : []
  return { ok: true, value: { typeId: 'sqlite', host: '', port: '', database: p, ignored } }
}

function oracle(rest: string): UrlResult {
  // jdbc:oracle:thin:@//host:1521/service, @host:1521/service, @host:1521:SID, oracle://host:1521/service
  let r = rest.replace(/^thin:/i, '').replace(/^@/, '')
  if (r.startsWith('(')) return fail('Oracle descriptors (TNS) are not supported here. Use host, port and service name.')
  if (r.startsWith('//')) r = r.slice(2)
  const q = r.indexOf('?')
  const query = q >= 0 ? r.slice(q + 1) : ''
  if (q >= 0) r = r.slice(0, q)
  const at = r.lastIndexOf('@')
  const userInfo = at >= 0 ? r.slice(0, at) : ''
  if (at >= 0) r = r.slice(at + 1)
  const m = /^(\[[^\]]*\]|[^:/[\]]*)(?::(\d*))?(?:[:/](.*))?$/.exec(r)
  if (!m) return fail('The Oracle URL is not valid.')
  const hp = splitHostPort(`${m[1] ?? ''}${m[2] !== undefined ? `:${m[2]}` : ''}`)
  if (typeof hp === 'string') return fail(hp)
  const db = decode(m[3] ?? '')
  if (db === null) return fail('The service name has a bad % sequence.')
  const p: Props = { ignored: [] }
  if (userInfo) { const [u, ...pw] = userInfo.split(':'); const du = decode(u ?? ''); if (du) p.user = du; if (pw.length > 0) p.secret = decode(pw.join(':')) ?? pw.join(':') }
  if (query) for (const kv of query.split('&')) { const [k, ...v] = kv.split('='); if (k) applyParam(p, k, decode(v.join('=')) ?? v.join('=')) }
  return { ok: true, value: { typeId: 'oracle', host: hp.host, port: hp.port, database: db || (p.database ?? ''), ...(p.user !== undefined ? { user: p.user } : {}), ...(p.secret !== undefined ? { secret: p.secret } : {}), ...(p.tls ? { tls: p.tls } : {}), ignored: p.ignored } }
}

function sqlserver(rest: string): UrlResult {
  // jdbc:sqlserver://host[\instance][:port][;name=value;...], values may be {braced}
  let r = rest.replace(/^\/\//, '')
  const semi = r.indexOf(';')
  const props = semi >= 0 ? r.slice(semi + 1) : ''
  if (semi >= 0) r = r.slice(0, semi)
  const instance = /^([^\\]*)\\([^:]*)(.*)$/.exec(r)
  const hp = splitHostPort(instance ? `${instance[1]}${instance[3]}` : r)
  if (typeof hp === 'string') return fail(hp)
  const p: Props = { ignored: instance ? ['instanceName'] : [] }
  const rx = /\s*([^=;]+?)\s*=\s*(\{(?:[^}]|\}\})*\}|[^;]*)/g
  for (let m = rx.exec(props); m; m = rx.exec(props)) {
    const raw = m[2] ?? ''
    applyParam(p, m[1] ?? '', raw.startsWith('{') ? raw.slice(1, -1).replaceAll('}}', '}') : raw.trim())
  }
  return { ok: true, value: { typeId: 'mssql', host: hp.host, port: hp.port, database: p.database ?? '', ...(p.user !== undefined ? { user: p.user } : {}), ...(p.secret !== undefined ? { secret: p.secret } : {}), ...(p.tls ? { tls: p.tls } : {}), ignored: p.ignored } }
}

/**
 * Reads a pasted connection string: `postgres://user:pw@host:5432/db?sslmode=require`, `jdbc:mysql://host/db`,
 * `jdbc:sqlserver://host;databaseName=db`, `jdbc:oracle:thin:@//host:1521/svc`, `sqlite:/path/file.db`.
 * `fileBased` says that a text with no scheme is a file path. Never throws: a text that cannot be read gives a reason.
 */
export function parseConnectionUrl(input: string, fileBased = false): UrlResult {
  const text = input.trim()
  if (text === '') return fail('Paste or type a connection string.')
  if (text.length > MAX_LENGTH) return fail('That connection string is too long.')
  // eslint-disable-next-line no-control-regex -- a control character in a connection string is never legitimate
  if (/[\u0000-\u001f\u007f]/.test(text)) return fail('The connection string has control characters.')
  const m = /^(?:jdbc:)?([a-z][a-z0-9+.-]*):(.*)$/is.exec(text)
  const typeId = m ? SCHEMES[(m[1] ?? '').toLowerCase()] : undefined
  if (!m || !typeId) {
    // A Windows path such as C:\data\x.db also looks like "c:" plus text.
    if (fileBased) return { ok: true, value: { typeId: null, host: '', port: '', database: text.replace(/^(['"])(.*)\1$/, '$2'), ignored: [] } }
    return fail(m ? `Unknown connection string type "${m[1]}". Use postgresql://, mysql://, mariadb://, sqlserver://, oracle:// or sqlite:.` : 'That does not look like a connection string. It should start with postgresql://, mysql:// or jdbc:.')
  }
  const rest = m[2] ?? ''
  if (typeId === 'sqlite') return sqlitePath(rest)
  if (typeId === 'oracle') return oracle(rest)
  if (typeId === 'mssql') return sqlserver(rest)
  if (!rest.startsWith('//')) return fail('Expected ://host after the type.')
  // scheme://[userinfo@]host[:port][/database][?params]
  const after = rest.slice(2)
  const end = after.search(/[/?#]/)
  const authority = end < 0 ? after : after.slice(0, end)
  const tail = end < 0 ? '' : after.slice(end)
  if (authority.includes(',')) return fail('Several hosts in one URL are not supported. Use one host.')
  const at = authority.lastIndexOf('@') // a password may hold a raw @
  const userInfo = at >= 0 ? authority.slice(0, at) : ''
  const hp = splitHostPort(at >= 0 ? authority.slice(at + 1) : authority)
  if (typeof hp === 'string') return fail(hp)
  const p: Props = { ignored: [] }
  if (userInfo) {
    const colon = userInfo.indexOf(':')
    const u = decode(colon < 0 ? userInfo : userInfo.slice(0, colon))
    const pw = colon < 0 ? undefined : decode(userInfo.slice(colon + 1))
    if (u === null || pw === null) return fail('The user or password has a bad % sequence.')
    if (u) p.user = u
    if (pw !== undefined) p.secret = pw
  }
  const q = tail.indexOf('?')
  const pathPart = (q < 0 ? tail : tail.slice(0, q)).replace(/#.*$/, '').replace(/^\//, '')
  const database = decode(pathPart)
  if (database === null) return fail('The database name has a bad % sequence.')
  if (q >= 0) {
    for (const kv of tail.slice(q + 1).replace(/#.*$/, '').split('&')) {
      if (kv === '') continue
      const eq = kv.indexOf('=')
      const k = decode(eq < 0 ? kv : kv.slice(0, eq))
      const v = eq < 0 ? '' : decode(kv.slice(eq + 1))
      if (k === null || v === null) { p.ignored.push('(unreadable parameter)'); continue }
      applyParam(p, k, v)
    }
  }
  return { ok: true, value: { typeId, host: hp.host, port: hp.port, database: database || (p.database ?? ''), ...(p.user !== undefined ? { user: p.user } : {}), ...(p.secret !== undefined ? { secret: p.secret } : {}), ...(p.tls ? { tls: p.tls } : {}), ignored: p.ignored } }
}
