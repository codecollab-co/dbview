import { describe, expect, it } from 'vitest'
import { formatConnectionUrl, parseConnectionUrl } from '../src/features/connections/connectionUrl'

const ok = (text: string, fileBased = false) => {
  const r = parseConnectionUrl(text, fileBased)
  if (!r.ok) throw new Error(`expected a result for ${text}: ${r.reason}`)
  return r.value
}
const bad = (text: string, fileBased = false) => {
  const r = parseConnectionUrl(text, fileBased)
  if (r.ok) throw new Error(`expected a refusal for ${text}`)
  return r.reason
}

describe('formatConnectionUrl', () => {
  it('writes the JDBC form per type, without a password', () => {
    expect(formatConnectionUrl('postgres', { host: 'localhost', port: '5432', database: '' })).toBe('jdbc:postgresql://localhost:5432')
    expect(formatConnectionUrl('postgres', { host: 'h', port: '5432', database: 'shop' })).toBe('jdbc:postgresql://h:5432/shop')
    expect(formatConnectionUrl('mysql', { host: 'h', port: '', database: 'd' })).toBe('jdbc:mysql://h/d')
    expect(formatConnectionUrl('mariadb', { host: 'h', port: '3306', database: 'd' })).toBe('jdbc:mariadb://h:3306/d')
    expect(formatConnectionUrl('mssql', { host: 'h', port: '1433', database: 'd' })).toBe('jdbc:sqlserver://h:1433;databaseName={d}')
    expect(formatConnectionUrl('oracle', { host: 'h', port: '1521', database: 'ORCL' })).toBe('jdbc:oracle:thin:@//h:1521/ORCL')
    expect(formatConnectionUrl('sqlite', { host: '', port: '', database: '/tmp/a.db' })).toBe('jdbc:sqlite:/tmp/a.db')
  })
  it('brackets an IPv6 host and has no form for an unknown type', () => {
    expect(formatConnectionUrl('postgres', { host: '::1', port: '5432', database: 'x' })).toBe('jdbc:postgresql://[::1]:5432/x')
    expect(formatConnectionUrl('nope', { host: 'h', port: '1', database: '' })).toBe('')
  })
})

describe('parseConnectionUrl', () => {
  it('reads postgres and jdbc forms', () => {
    expect(ok('postgres://bob:s3cret@db.example.com:5433/shop')).toMatchObject({ typeId: 'postgres', host: 'db.example.com', port: '5433', database: 'shop', user: 'bob', secret: 's3cret' })
    expect(ok('jdbc:postgresql://localhost:5432/')).toMatchObject({ typeId: 'postgres', host: 'localhost', port: '5432', database: '' })
    expect(ok('JDBC:MySQL://h/d')).toMatchObject({ typeId: 'mysql', host: 'h', port: '', database: 'd' })
    expect(ok('mariadb://h:3307/d')).toMatchObject({ typeId: 'mariadb', port: '3307' })
  })
  it('decodes the user and password and keeps a raw @ inside the password', () => {
    expect(ok('postgres://a%40b:p%3Aw%2Fd@h/db')).toMatchObject({ user: 'a@b', secret: 'p:w/d' })
    expect(ok('postgres://u:p@ss@h/db')).toMatchObject({ user: 'u', secret: 'p@ss', host: 'h' })
  })
  it('maps ssl parameters to a TLS mode, takes user and password parameters, and lists the rest by name only', () => {
    const v = ok('postgres://h/db?sslmode=verify-ca&user=x&password=y&application_name=zzz&sslpassword=topsecret')
    expect(v).toMatchObject({ tls: 'verify-full', user: 'x', secret: 'y' })
    expect(v.ignored).toEqual(['application_name', 'sslpassword'])
    expect(JSON.stringify(v.ignored)).not.toContain('topsecret')
    expect(ok('mysql://h/d?sslMode=REQUIRED').tls).toBe('require')
    expect(ok('mysql://h/d?useSSL=false').tls).toBe('disable')
  })
  it('reads SQL Server and Oracle', () => {
    expect(ok('jdbc:sqlserver://h:1433;databaseName=shop;user=sa;password={p;w}}x};encrypt=true')).toMatchObject({ typeId: 'mssql', host: 'h', port: '1433', database: 'shop', user: 'sa', secret: 'p;w}x', tls: 'require' })
    expect(ok('jdbc:sqlserver://h\\SQLEXPRESS')).toMatchObject({ host: 'h', ignored: ['instanceName'] })
    expect(ok('jdbc:oracle:thin:@//h:1521/ORCL')).toMatchObject({ typeId: 'oracle', host: 'h', port: '1521', database: 'ORCL' })
    expect(ok('jdbc:oracle:thin:@h:1521:XE')).toMatchObject({ host: 'h', port: '1521', database: 'XE' })
    expect(bad('jdbc:oracle:thin:@(DESCRIPTION=(ADDRESS=(HOST=h)))')).toMatch(/TNS/)
  })
  it('reads SQLite forms and a bare path only for a file type', () => {
    expect(ok('sqlite:/tmp/a.db')).toMatchObject({ typeId: 'sqlite', database: '/tmp/a.db', host: '' })
    expect(ok('jdbc:sqlite:/tmp/a.db')).toMatchObject({ database: '/tmp/a.db' })
    expect(ok('sqlite:///tmp/a%20b.db?mode=ro')).toMatchObject({ database: '/tmp/a b.db', ignored: ['mode'] })
    expect(ok('sqlite:/tmp/50%.db').database).toBe('/tmp/50%.db')
    expect(ok('file:rel.db').database).toBe('rel.db')
    expect(ok('/var/data/x.sqlite', true)).toMatchObject({ typeId: null, database: '/var/data/x.sqlite' })
    expect(ok('"/var/data/x y.db"', true).database).toBe('/var/data/x y.db')
    expect(ok(':memory:', true).database).toBe(':memory:')
    expect(bad('/var/data/x.sqlite')).toMatch(/connection string/)
  })
  it('refuses what is not a connection string, with a reason', () => {
    expect(bad('')).toMatch(/Paste/)
    expect(bad('   ')).toMatch(/Paste/)
    expect(bad('javascript:alert(1)')).toMatch(/Unknown/)
    expect(bad('http://example.com')).toMatch(/Unknown/)
    expect(bad('postgres:/h/db')).toMatch(/Expected/)
    expect(bad('postgres:///db')).toMatch(/no host/)
    expect(bad('postgres://h:0/db')).toMatch(/port/)
    expect(bad('postgres://h:70000/db')).toMatch(/port/)
    expect(bad('postgres://h:abc/db')).toMatch(/host and port/)
    expect(bad('postgres://h1:1,h2:2/db')).toMatch(/Several/)
    expect(bad('postgres://h x/db')).toMatch(/spaces/)
    expect(bad('postgres://%zz@h/db')).toMatch(/% sequence/)
    expect(bad('postgres://h/%zz')).toMatch(/% sequence/)
    expect(bad('postgres://h/db\u0000')).toMatch(/control/)
    expect(bad('postgres://h/' + 'a'.repeat(5000))).toMatch(/too long/)
    expect(bad('sqlite:')).toMatch(/no file path/)
  })
  it('keeps an unreadable parameter from stopping the rest', () => {
    expect(ok('postgres://h/db?%zz=1&sslmode=require')).toMatchObject({ tls: 'require', ignored: ['(unreadable parameter)'] })
  })
})

describe('round trip and hostile input', () => {
  // A small deterministic generator, so a failure is reproducible.
  let seed = 7
  const rnd = (n: number) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n }
  const HOSTILE = "ab09 -_.@:/?#%;{}[]\\'\"&=+,é日"
  const text = (len: number, alphabet: string) => Array.from({ length: len }, () => alphabet[rnd(alphabet.length)] ?? '').join('')

  it('parses what it formats, for any database name', () => {
    for (let i = 0; i < 400; i++) {
      const database = text(1 + rnd(12), HOSTILE).trim()
      if (database === '') continue
      const host = text(1 + rnd(10), 'abcdefghij0123456789.-')
      const port = String(1 + rnd(65535))
      for (const typeId of ['postgres', 'mysql', 'mariadb', 'mssql', 'oracle'] as const) {
        const url = formatConnectionUrl(typeId, { host, port, database })
        const r = parseConnectionUrl(url)
        expect(r, `${typeId} ${url}`).toMatchObject({ ok: true, value: { typeId, host, port } })
        // SQL Server and Oracle put the name through braces and percent signs: they must come back the same.
        if (r.ok) expect(r.value.database, url).toBe(database)
      }
    }
  })
  it('parses a SQLite path it formatted, whatever the characters', () => {
    for (let i = 0; i < 300; i++) {
      const database = '/' + text(1 + rnd(14), HOSTILE).trim()
      if (database === '/') continue
      const url = formatConnectionUrl('sqlite', { host: '', port: '', database })
      const r = parseConnectionUrl(url)
      expect(r, url).toMatchObject({ ok: true, value: { database } })
    }
  })
  it('never throws on arbitrary text and never leaks a password into the formatted URL', () => {
    for (let i = 0; i < 3000; i++) {
      const prefix = ['', 'postgres://', 'jdbc:mysql://', 'jdbc:sqlserver://', 'jdbc:oracle:thin:@', 'sqlite:'][rnd(6)] ?? ''
      const t = prefix + text(rnd(40), HOSTILE + '\u0000\n')
      const r = parseConnectionUrl(t, rnd(2) === 0)
      if (r.ok && r.value.typeId) {
        const shown = formatConnectionUrl(r.value.typeId, { host: r.value.host, port: r.value.port, database: r.value.database })
        if (r.value.secret && r.value.secret.length > 3) expect(shown).not.toContain(`:${r.value.secret}@`)
      }
    }
  })
})
