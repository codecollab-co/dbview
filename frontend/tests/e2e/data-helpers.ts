// Shared by the data-*.spec.ts files: the test databases, seeding through the CLIs of the containers, files, and the adapter process.
import { execFileSync, spawn } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, type APIRequestContext, type Page } from '@playwright/test'

export const PW = 'p@ss w/rd:1' // the test containers' password (Makefile PG_PASS)
export const DB = 'w4_data'

export type EngineId = 'postgres' | 'mysql' | 'mariadb' | 'sqlite'
export type Engine = {
  readonly id: EngineId
  readonly label: string
  /** Runs SQL against the test database, outside DBView. */
  readonly sql: (text: string) => string
  readonly conn: (name: string, mode?: 'read-only' | 'ask' | 'full') => object
  readonly quote: (ident: string) => string
}

const docker = (container: string, args: readonly string[]): string => execFileSync('docker', ['exec', '-i', container, ...args], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] })
const base = { environment: 'dev', color: 'teal' }

export const SQLITE_FILE = join(mkdtempSync(join(tmpdir(), 'dbv-ui-data-')), 'data.sqlite')

export const ENGINES: Readonly<Record<EngineId, Engine>> = {
  postgres: {
    id: 'postgres', label: 'PostgreSQL', quote: (i) => `"${i}"`,
    sql: (t) => docker('dbview-test-pg', ['psql', '-U', 'postgres', '-d', DB, '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', t]).trim(),
    conn: (name, mode = 'full') => ({ name, typeId: 'postgres', host: '127.0.0.1', port: 55433, database: DB, user: 'postgres', mode, ...base }),
  },
  mysql: {
    id: 'mysql', label: 'MySQL', quote: (i) => `\`${i}\``,
    sql: (t) => docker('dbview-test-mysql', ['mysql', '-uroot', `-p${PW}`, '-N', '-B', DB, '-e', t]).trim(),
    conn: (name, mode = 'full') => ({ name, typeId: 'mysql', host: '127.0.0.1', port: 55434, database: DB, user: 'root', mode, ...base }),
  },
  mariadb: {
    id: 'mariadb', label: 'MariaDB', quote: (i) => `\`${i}\``,
    sql: (t) => docker('dbview-test-mariadb', ['mariadb', '-uroot', `-p${PW}`, '-N', '-B', DB, '-e', t]).trim(),
    conn: (name, mode = 'full') => ({ name, typeId: 'mariadb', host: '127.0.0.1', port: 55435, database: DB, user: 'root', mode, ...base }),
  },
  sqlite: {
    id: 'sqlite', label: 'SQLite', quote: (i) => `"${i}"`,
    sql: (t) => execFileSync('sqlite3', [SQLITE_FILE, t], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }).trim(),
    conn: (name, mode = 'full') => ({ name, typeId: 'sqlite', database: SQLITE_FILE, mode, ...base }),
  },
}
export const ENGINE_LIST: readonly Engine[] = [ENGINES.postgres, ENGINES.mysql, ENGINES.mariadb, ENGINES.sqlite]

/** Saves a connection straight through the core (the form has its own specs) and returns its id. */
export async function seed(request: APIRequestContext, e: Engine, name: string, mode: 'read-only' | 'ask' | 'full' = 'full'): Promise<string> {
  if (e.id === 'sqlite') e.sql('CREATE TABLE IF NOT EXISTS _init (x integer)') // creates the file
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: e.conn(name, mode), ...(e.id === 'sqlite' ? {} : { secret: PW }) } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

/** How many columns of `table` are in its primary key, read outside DBView. */
export function pkColumns(e: Engine, table: string): number {
  const q: Record<EngineId, string> = {
    postgres: `SELECT count(*) FROM information_schema.key_column_usage k JOIN information_schema.table_constraints c USING (constraint_name, table_schema, table_name) WHERE c.constraint_type = 'PRIMARY KEY' AND k.table_name = '${table}' AND k.table_schema = 'public'`,
    mysql: `SELECT count(*) FROM information_schema.key_column_usage WHERE constraint_name = 'PRIMARY' AND table_name = '${table}' AND table_schema = database()`,
    mariadb: `SELECT count(*) FROM information_schema.key_column_usage WHERE constraint_name = 'PRIMARY' AND table_name = '${table}' AND table_schema = database()`,
    sqlite: `SELECT count(*) FROM pragma_table_info('${table}') WHERE pk > 0`,
  }
  return Number(e.sql(q[e.id]))
}

/** Drops what a spec created, on the test database only. */
export function dropTables(e: Engine, names: readonly string[]): void {
  for (const n of names) e.sql(`DROP TABLE IF EXISTS ${e.quote(n)}`)
}

/** A private folder for the files of one spec. */
export function workDir(name: string): string {
  const d = join(process.env['DBV_UI_DATA_FILES'] ?? tmpdir(), `dbv-ui-data-${name}`)
  rmSync(d, { recursive: true, force: true })
  mkdirSync(d, { recursive: true })
  return d
}

export async function openApp(page: Page): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
}

/** Runs a palette command by its title. */
export async function command(page: Page, title: string): Promise<void> {
  await page.keyboard.press('ControlOrMeta+k')
  const box = page.getByRole('combobox', { name: /command/i })
  await box.fill(title)
  await expect(page.getByRole('option', { name: new RegExp(title.replace(/[.…]/g, '.?')) }).first()).toBeVisible()
  await page.keyboard.press('Enter')
}

type TaskWire = { id: string; state: string; kind: string; title: string; progress: { rows: number }; resumable: boolean; error?: { message: string } }
export async function tasks(request: APIRequestContext): Promise<TaskWire[]> {
  const r = await request.post('/rpc/TaskService.List', { data: { limit: 50 } })
  return ((await r.json()) as { items: TaskWire[] }).items
}
export async function waitTask(request: APIRequestContext, pred: (t: TaskWire) => boolean, what: string, ms = 90_000): Promise<TaskWire> {
  let last: TaskWire[] = []
  await expect.poll(async () => { last = await tasks(request); return last.some(pred) }, { timeout: ms, message: `${what}; tasks: ${JSON.stringify(last.map((t) => [t.kind, t.state]))}` }).toBe(true)
  const t = last.find(pred)
  if (!t) throw new Error(`task vanished: ${what}`)
  return t
}

// ---- the adapter process, for the spec that kills it ----
const HERE = dirname(fileURLToPath(import.meta.url))
const ADAPTER = resolve(HERE, '../../../backend/bin/dbview-e2e-fixdata')
const WEB = resolve(HERE, '../../dist-e2e-fixdata')
const HOME = process.env['DBV_DATA_HOME'] ?? join(process.env['TMPDIR'] ?? '/tmp', 'dbview-fixdata-home')

/** Kills the adapter without letting it say goodbye (a crash), as the running app would be killed. */
export async function killAdapter(request: APIRequestContext): Promise<void> {
  const h = (await (await request.get('/health')).json()) as { pid: number }
  process.kill(h.pid, 'SIGKILL')
  await expect.poll(async () => (await request.get('/health').catch(() => null))?.ok() ?? false, { timeout: 10_000 }).toBe(false)
}

/** Starts the adapter again on the same data folder, detached, and waits until it answers. */
export async function startAdapter(request: APIRequestContext): Promise<void> {
  spawn(ADAPTER, ['-addr', '127.0.0.1:55463', '-home', HOME, '-web', WEB], { detached: true, stdio: 'ignore' }).unref()
  await expect.poll(async () => (await request.get('/health').catch(() => null))?.ok() ?? false, { timeout: 30_000 }).toBe(true)
}

/** Opens the connection in the explorer, waits for the table to show up and opens its context-menu entry. */
export async function tableMenu(page: Page, connection: string, table: string, item: string | RegExp, folder?: string): Promise<void> {
  const tree = page.getByRole('tree', { name: 'Explorer' })
  const node = tree.getByRole('treeitem', { name: new RegExp(`^${table}( |$)`) }).first()
  if (!(await node.isVisible())) { // first use in this page: open the connection and its database
    const conn = tree.getByRole('treeitem', { name: new RegExp(connection) }).first()
    if ((await conn.getAttribute('aria-expanded')) !== 'true') await conn.click() // a click on an open connection would fold it
    const dbNode = tree.getByRole('treeitem', { name: new RegExp(`^(${DB}|.*data\\.sqlite)$`) })
    if (await dbNode.waitFor({ timeout: 8_000 }).then(() => true, () => false)) {
      // The connection lists its database first. A click that lands while the list is still loading only selects it, so click until it is open.
      await expect.poll(async () => {
        if ((await dbNode.getAttribute('aria-expanded')) !== 'true') await dbNode.click()
        return dbNode.getAttribute('aria-expanded')
      }, { timeout: 15_000 }).toBe('true')
    }
  }
  if (folder) {
    const f = tree.getByRole('treeitem', { name: new RegExp(`^${folder}`) }).first()
    await f.waitFor()
    if (!(await node.isVisible())) await f.click()
  }
  await expect(node).toBeVisible({ timeout: 20_000 })
  await node.click({ button: 'right' })
  await page.getByRole('menuitem', { name: item }).click()
}

/** Saves the connection again under its old id (the adapter keeps passwords in memory, so a restart forgot it). */
export async function reseed(request: APIRequestContext, e: Engine, id: string, name: string): Promise<void> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: { ...e.conn(name), id }, ...(e.id === 'sqlite' ? {} : { secret: PW }) } })
  expect(r.ok(), await r.text()).toBeTruthy()
}

export const dialog = (page: Page, name: string | RegExp) => page.getByRole('dialog', { name })
