#!/usr/bin/env node
// Creates a saved connection for every demo database.
//   connections.mjs --cli backend/bin/dbview [--reset]   through the CLI into DBVIEW_HOME (passwords go to the OS keychain)
//   connections.mjs --rpc http://127.0.0.1:55460         through the web test adapter (passwords stay in its memory)
// SQL Server and Oracle entries are created only when their containers run. All passwords are throwaway demo passwords.
import { spawnSync } from 'node:child_process'
import { existsSync, rmSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const demoDir = process.env.DEMO_DIR ?? join(root, '.dbview-demo')

/** @typedef {{name: string, type: string, host?: string, port?: number, database: string, user?: string, password?: string, mode: 'read-only'|'ask'|'full', env: string, color: string, needs?: string}} Demo */
const local = { host: '127.0.0.1' }
/** @type {Demo[]} */
const all = [
  { ...local, name: 'demo-pg', type: 'postgres', port: 55433, database: 'demo', user: 'demo', password: 'demo', mode: 'full', env: 'dev', color: 'green' },
  { ...local, name: 'demo-pg-readonly-mode', type: 'postgres', port: 55433, database: 'demo', user: 'demo', password: 'demo', mode: 'read-only', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-pg-ro-account', type: 'postgres', port: 55433, database: 'demo', user: 'demo_ro', password: 'demo_ro', mode: 'full', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-pg-PROD', type: 'postgres', port: 55433, database: 'demo', user: 'demo', password: 'demo', mode: 'ask', env: 'prod', color: 'red' },
  { ...local, name: 'demo-pg-bad', type: 'postgres', port: 55433, database: 'demo_bad', user: 'demo', password: 'demo', mode: 'full', env: 'test', color: 'orange' },
  { ...local, name: 'demo-pg-wrong-password', type: 'postgres', port: 55433, database: 'demo', user: 'demo', password: 'not-the-password', mode: 'full', env: 'dev', color: 'gray' },
  { ...local, name: 'demo-unreachable', type: 'postgres', port: 55499, database: 'demo', user: 'demo', password: 'demo', mode: 'full', env: 'dev', color: 'gray' },
  { ...local, name: 'demo-mysql', type: 'mysql', port: 55434, database: 'demo', user: 'demo', password: 'demo', mode: 'full', env: 'dev', color: 'green' },
  { ...local, name: 'demo-mysql-readonly-mode', type: 'mysql', port: 55434, database: 'demo', user: 'demo', password: 'demo', mode: 'read-only', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-mysql-ro-account', type: 'mysql', port: 55434, database: 'demo', user: 'demo_ro', password: 'demo_ro', mode: 'full', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-mysql-PROD', type: 'mysql', port: 55434, database: 'demo', user: 'demo', password: 'demo', mode: 'ask', env: 'prod', color: 'red' },
  { ...local, name: 'demo-mysql-bad', type: 'mysql', port: 55434, database: 'demo_bad', user: 'demo', password: 'demo', mode: 'full', env: 'test', color: 'orange' },
  { ...local, name: 'demo-mariadb', type: 'mariadb', port: 55435, database: 'demo', user: 'demo', password: 'demo', mode: 'full', env: 'dev', color: 'green' },
  { ...local, name: 'demo-mariadb-ro-account', type: 'mariadb', port: 55435, database: 'demo', user: 'demo_ro', password: 'demo_ro', mode: 'full', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-mariadb-bad', type: 'mariadb', port: 55435, database: 'demo_bad', user: 'demo', password: 'demo', mode: 'full', env: 'test', color: 'orange' },
  { name: 'demo-sqlite', type: 'sqlite', database: join(demoDir, 'shop.db'), mode: 'full', env: 'dev', color: 'green' },
  { name: 'demo-sqlite-bad', type: 'sqlite', database: join(demoDir, 'bad.db'), mode: 'full', env: 'test', color: 'orange' },
  { name: 'demo-sqlite-readonly-file', type: 'sqlite', database: join(demoDir, 'reference-readonly.db'), mode: 'read-only', env: 'dev', color: 'blue' },
  { ...local, name: 'demo-mssql', type: 'mssql', port: 55436, database: 'demo', user: 'demo', password: 'Demo_Pass1!', mode: 'full', env: 'dev', color: 'green', needs: 'dbview-test-mssql' },
  { ...local, name: 'demo-mssql-ro-account', type: 'mssql', port: 55436, database: 'demo', user: 'demo_ro', password: 'Demo_Ro_Pass1!', mode: 'full', env: 'dev', color: 'blue', needs: 'dbview-test-mssql' },
  { ...local, name: 'demo-mssql-bad', type: 'mssql', port: 55436, database: 'demo_bad', user: 'demo', password: 'Demo_Pass1!', mode: 'full', env: 'test', color: 'orange', needs: 'dbview-test-mssql' },
  { ...local, name: 'demo-oracle', type: 'oracle', port: 55437, database: 'FREEPDB1', user: 'demo', password: 'demo', mode: 'full', env: 'dev', color: 'green', needs: 'dbview-test-oracle' },
  { ...local, name: 'demo-oracle-ro-account', type: 'oracle', port: 55437, database: 'FREEPDB1', user: 'demo_ro', password: 'demo_ro', mode: 'full', env: 'dev', color: 'blue', needs: 'dbview-test-oracle' },
  { ...local, name: 'demo-oracle-bad', type: 'oracle', port: 55437, database: 'FREEPDB1', user: 'demo_bad', password: 'demo', mode: 'full', env: 'test', color: 'orange', needs: 'dbview-test-oracle' },
]

const argv = process.argv.slice(2)
const flag = (n) => { const i = argv.indexOf(n); return i < 0 ? undefined : argv[i + 1] }
const cli = flag('--cli')
const rpc = flag('--rpc')
if ((cli === undefined) === (rpc === undefined)) {
  console.error('usage: connections.mjs --cli <dbview binary> [--reset] | --rpc <adapter url>')
  process.exit(2)
}

const running = new Set(spawnSync('docker', ['ps', '--format', '{{.Names}}'], { encoding: 'utf8' }).stdout.split('\n'))
const wanted = all.filter((c) => c.needs === undefined || running.has(c.needs))
const skipped = all.filter((c) => !wanted.includes(c)).map((c) => c.name)

/** Runs the CLI against the demo home; never the real one. */
function dbview(args, input) {
  if (!process.env.DBVIEW_HOME) throw new Error('DBVIEW_HOME must be set to the throwaway demo home')
  return spawnSync(cli, ['--headless', ...args], { input, encoding: 'utf8', env: process.env })
}

function viaCli() {
  const home = process.env.DBVIEW_HOME
  if (flagPresent('--reset') && existsSync(home)) {
    // delete through the CLI first so the keychain entries go too, then drop the folder
    const list = dbview(['connections', 'list', '--json'])
    if (list.status === 0) for (const c of JSON.parse(list.stdout).data) dbview(['connections', 'delete', c.id, '--yes'])
    rmSync(home, { recursive: true, force: true })
  }
  if (flagPresent('--delete-only')) return
  for (const c of wanted) {
    const args = ['connections', 'create', '--name', c.name, '--type', c.type, '--database', c.database, '--mode', c.mode, '--env', c.env, '--color', c.color]
    if (c.host) args.push('--host', c.host, '--port', String(c.port), '--user', c.user, '--password-stdin', '--tls', 'disable')
    const r = dbview(args, c.password)
    if (r.status !== 0) throw new Error(`${c.name}: ${r.stderr || r.stdout}`)
  }
}
const flagPresent = (n) => argv.includes(n)

async function viaRpc() {
  const call = async (method, body) => {
    const res = await fetch(`${rpc}/rpc/${method}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    const text = await res.text()
    if (!res.ok) throw new Error(`${method}: ${res.status} ${text}`)
    return JSON.parse(text)
  }
  for (const c of wanted) {
    const connection = { name: c.name, typeId: c.type, database: c.database, mode: c.mode, environment: c.env, color: c.color, tls: 'disable' }
    if (c.host) Object.assign(connection, { host: c.host, port: c.port, user: c.user })
    await call('ConnectionService.SaveConnection', { connection, ...(c.password ? { secret: c.password } : {}) })
  }
}

if (cli !== undefined) viaCli()
else await viaRpc()
if (flagPresent('--delete-only')) { console.log('demo connections deleted'); process.exit(0) }
console.log(`${wanted.length} demo connections created${skipped.length ? ` (skipped, container not running: ${skipped.join(', ')})` : ''}`)
