// Shared by the nav-*.spec.ts files: the test database `w4_nav` on PostgreSQL (55446) and `w4_nav_a` / `w4_nav_b` on
// MySQL (55434) and MariaDB (55435). The adapter runs on 55461 (playwright.nav.config.ts).
import { execFileSync } from 'node:child_process'
import { expect, type APIRequestContext, type Page } from '@playwright/test'

export const PW = 'p@ss w/rd:1' // the MySQL and MariaDB test containers' password
export const PG_NAV = { host: '127.0.0.1', port: 55446, database: 'w4_nav', user: 'postgres', secret: 'uie2e' } as const

export type Conn = { name: string; typeId: 'postgres' | 'mysql' | 'mariadb'; host: string; port: number; database: string; user: string; secret: string }
export const pgConn = (name = 'Shop'): Conn => ({ name, typeId: 'postgres', host: PG_NAV.host, port: PG_NAV.port, database: PG_NAV.database, user: PG_NAV.user, secret: PG_NAV.secret })
export const mysqlConn = (name = 'MySQL nav'): Conn => ({ name, typeId: 'mysql', host: '127.0.0.1', port: 55434, database: 'w4_nav_a', user: 'root', secret: PW })
export const mariaConn = (name = 'MariaDB nav'): Conn => ({ name, typeId: 'mariadb', host: '127.0.0.1', port: 55435, database: 'w4_nav_a', user: 'root', secret: PW })

/** Creates a connection through the core (the fast path for specs that are not about the form). Returns its id. */
export async function seed(request: APIRequestContext, c: Conn, extra: Record<string, unknown> = {}): Promise<string> {
  const { secret, ...rest } = c
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: { ...rest, mode: 'full', environment: 'dev', color: 'blue', ...extra }, secret } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

export async function rpc<T>(request: APIRequestContext, method: string, body: object = {}): Promise<T> {
  const r = await request.post(`/rpc/${method}`, { data: body })
  expect(r.ok(), `${method}: ${await r.text()}`).toBeTruthy()
  return (await r.json()) as T
}

export async function openApp(page: Page): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
  await expect(page.getByRole('complementary', { name: 'Explorer' })).toBeVisible()
}

export const tree = (page: Page) => page.getByRole('tree', { name: 'Explorer' })
/** A string names the row exactly (the connection row also carries its badges); a pattern matches as given. */
export const node = (page: Page, name: string | RegExp) => tree(page).getByRole('treeitem', typeof name === 'string' ? { name, exact: true } : { name })

/** A group row: its name, then the number of connections it holds. */
export const group = (page: Page, name: string) => node(page, new RegExp(`^${name}( \\d+)?$`))

/** Runs SQL on a test database outside DBView. */
export const psql = (db: string, sql: string): string => execFileSync('docker', ['exec', '-i', 'dbview-ui-pg', 'psql', '-U', 'postgres', '-d', db, '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', sql], { encoding: 'utf8' }).trim()
export const mysqlSql = (container: 'dbview-test-mysql' | 'dbview-test-mariadb', sql: string): string =>
  execFileSync('docker', ['exec', '-i', container, container === 'dbview-test-mysql' ? 'mysql' : 'mariadb', '-uroot', `-p${PW}`, '-N', '-B', '-e', sql], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()

/** Reads what axe finds on the page (violations of WCAG A and AA). Needs @axe-core/playwright. */
export async function axeViolations(page: Page, scope?: string, exclude?: string): Promise<string[]> {
  const { default: AxeBuilder } = await import('@axe-core/playwright')
  let b = new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa'])
  if (scope) b = b.include(scope)
  if (exclude) b = b.exclude(exclude)
  const r = await b.analyze()
  return r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')} (${v.nodes[0]?.any[0]?.message ?? ''})`)
}
