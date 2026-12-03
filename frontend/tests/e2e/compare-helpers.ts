// Shared by the compare-*.spec.ts files: two PostgreSQL databases on the test container (port 55433) and the connections to them.
import { execFileSync } from 'node:child_process'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import AxeBuilder from '@axe-core/playwright'
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test'
import { PW } from './data-helpers'
import { clickRail } from './rail'

export const A = 'w4_data_cmp_a'
export const B = 'w4_data_cmp_b'

const psql = (db: string, sql: string): string =>
  execFileSync('docker', ['exec', '-i', 'dbview-test-pg', 'psql', '-U', 'postgres', '-d', db, '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', sql], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] }).trim()
export const sqlA = (sql: string): string => psql(A, sql)
export const sqlB = (sql: string): string => psql(B, sql)

// A is the source: it has everything the compare can show. B is the target.
const SEED_A = `
CREATE TABLE users (id serial PRIMARY KEY, email text NOT NULL, nick text);
CREATE UNIQUE INDEX ix_users_email ON users (email);
-- (no serial here: the plan for a new table copies DEFAULT nextval('posts_id_seq') but does not create that sequence)
CREATE TABLE posts (id int PRIMARY KEY, user_id int NOT NULL REFERENCES users (id), title text NOT NULL);
CREATE VIEW v_posts AS SELECT p.id, p.title, u.email FROM posts p JOIN users u ON u.id = p.user_id;
CREATE FUNCTION post_count(uid int) RETURNS bigint LANGUAGE sql AS $$ SELECT count(*) FROM posts WHERE user_id = uid $$;
CREATE VIEW v_emails AS SELECT id, email FROM users;`
const SEED_B = `
CREATE TABLE users (id serial PRIMARY KEY, email text NOT NULL);
CREATE UNIQUE INDEX ix_users_email ON users (email);
CREATE TABLE old_stuff (id int PRIMARY KEY, note text);
INSERT INTO old_stuff VALUES (1, 'keep me');
CREATE VIEW v_emails AS SELECT id, email FROM users WHERE email <> '';`

/** Drops and creates both databases and fills them. Only the two w4_data_cmp_* databases are touched. */
export function resetDbs(o: { readonly sequence?: boolean } = {}): void {
  for (const d of [A, B]) {
    psql('postgres', `DROP DATABASE IF EXISTS ${d} WITH (FORCE)`)
    psql('postgres', `CREATE DATABASE ${d}`)
  }
  sqlA(SEED_A)
  // A sequence is compared but has no plan, so it is never the same after an apply: only the specs that look at it keep it.
  if (o.sequence ?? true) sqlA('CREATE SEQUENCE ticket_seq')
  sqlB(SEED_B)
}

export function dropDbs(): void {
  for (const d of [A, B]) psql('postgres', `DROP DATABASE IF EXISTS ${d} WITH (FORCE)`)
}

export type Conns = { readonly a: string; readonly b: string; readonly bReadOnly: string; readonly bProd: string; readonly lite: string }

const pg = (name: string, database: string, mode: 'read-only' | 'ask' | 'full', environment: 'dev' | 'test' | 'prod') =>
  ({ name, typeId: 'postgres', host: '127.0.0.1', port: 55433, database, user: 'postgres', mode, environment, color: environment === 'prod' ? 'red' : 'teal' })

async function save(request: APIRequestContext, connection: object, secret?: string): Promise<string> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection, ...(secret ? { secret } : {}) } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

/** Resets the adapter and saves the connections the specs use. */
export async function seedConnections(request: APIRequestContext): Promise<Conns> {
  await request.post('/e2e/reset', { data: {} })
  const file = join(mkdtempSync(join(tmpdir(), 'dbv-cmp-')), 'lite.sqlite')
  execFileSync('sqlite3', [file, 'CREATE TABLE t (id integer primary key)'])
  return {
    a: await save(request, pg('cmp-a', A, 'full', 'dev'), PW),
    b: await save(request, pg('cmp-b', B, 'full', 'dev'), PW),
    bReadOnly: await save(request, pg('cmp-b-readonly', B, 'read-only', 'dev'), PW),
    bProd: await save(request, pg('cmp-b-prod', B, 'full', 'prod'), PW),
    lite: await save(request, { name: 'cmp-lite', typeId: 'sqlite', database: file, mode: 'full', environment: 'dev', color: 'blue' }),
  }
}

export async function rpc<T>(request: APIRequestContext, method: string, body: object): Promise<T> {
  const r = await request.post(`/rpc/${method}`, { data: body })
  expect(r.ok(), await r.text()).toBeTruthy()
  return (await r.json()) as T
}

/** Opens the compare tab from the palette and picks the two connections. */
export async function openCompare(page: Page, source: string, target: string): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
  await clickRail(page, 'Compare schemas')
  await pick(page, 'Source', source)
  await pick(page, 'Target', target)
}

export async function pick(page: Page, side: 'Source' | 'Target', connection: string): Promise<void> {
  await page.getByLabel(`${side} connection`).selectOption({ label: connection })
  await expect(page.getByLabel(`${side} database`)).not.toHaveValue('')
}

export async function runCompare(page: Page): Promise<void> {
  const run = page.getByRole('button', { name: 'Run compare' })
  await expect(run).toBeEnabled()
  await run.click()
  await expect(page.getByRole('status', { name: 'Summary' })).toBeVisible()
}

const escape = (t: string): string => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
/** A row of the list of differences by its name (a routine with its arguments). */
export const row = (page: Page, name: string) => page.getByRole('tree', { name: 'Differences' }).getByRole('treeitem', { name: new RegExp(`^${escape(name)},`) })
/** The group header row ("Tables"). */
export const group = (page: Page, label: string) => page.getByRole('tree', { name: 'Differences' }).getByRole('treeitem', { name: new RegExp(`^${label},`) })
/** Ticks or unticks a row with the mouse. */
export const tick = (r: Locator) => r.locator('.cmp-hit').click()

export async function scan(page: Page, label: string): Promise<void> {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()
  expect(r.violations.map((v) => `${label}: ${v.id} ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(' | ')}`)).toEqual([])
}

export const setTheme = (page: Page, theme: 'light' | 'dark') => page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
