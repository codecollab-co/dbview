// Shared by the work-*.spec.ts files: the test database `w4_work` on the PostgreSQL (55433), MySQL (55434) and MariaDB (55435)
// containers, seeding through their own CLIs, and small page helpers. Tables of the specs carry the prefix `work_`.
import { execFileSync } from 'node:child_process'
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test'

export const PW = 'p@ss w/rd:1' // the test containers' password (Makefile PG_PASS)
export const DB = 'w4_work'

export type EngineId = 'postgres' | 'mysql' | 'mariadb'
export type Engine = {
  readonly id: EngineId
  readonly label: string
  /** Runs SQL on the test database outside DBView and returns the output without headers. */
  readonly sql: (text: string) => string
  readonly conn: (name: string, mode?: 'read-only' | 'ask' | 'full') => object
  readonly pk: string
  readonly quote: (ident: string) => string
}

const docker = (container: string, args: readonly string[]): string => execFileSync('docker', ['exec', '-i', container, ...args], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] })
const base = { environment: 'dev', color: 'teal' }
const my = (container: string, bin: string) => (db: string | null, t: string): string => docker(container, [bin, '-uroot', `-p${PW}`, '-N', '-B', ...(db ? [db] : []), '-e', t]).trim()
const mysql = my('dbview-test-mysql', 'mysql')
const mariadb = my('dbview-test-mariadb', 'mariadb')
const pg = (db: string, t: string): string => docker('dbview-test-pg', ['psql', '-U', 'postgres', '-d', db, '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', t]).trim()

export const ENGINES: Readonly<Record<EngineId, Engine>> = {
  postgres: { id: 'postgres', label: 'PostgreSQL', quote: (i) => `"${i}"`, pk: 'id serial primary key', sql: (t) => pg(DB, t), conn: (name, mode = 'full') => ({ name, typeId: 'postgres', host: '127.0.0.1', port: 55433, database: DB, user: 'postgres', mode, ...base }) },
  mysql: { id: 'mysql', label: 'MySQL', quote: (i) => `\`${i}\``, pk: 'id int auto_increment primary key', sql: (t) => mysql(DB, t), conn: (name, mode = 'full') => ({ name, typeId: 'mysql', host: '127.0.0.1', port: 55434, database: DB, user: 'root', mode, ...base }) },
  mariadb: { id: 'mariadb', label: 'MariaDB', quote: (i) => `\`${i}\``, pk: 'id int auto_increment primary key', sql: (t) => mariadb(DB, t), conn: (name, mode = 'full') => ({ name, typeId: 'mariadb', host: '127.0.0.1', port: 55435, database: DB, user: 'root', mode, ...base }) },
}
export const ENGINE_LIST: readonly Engine[] = [ENGINES.postgres, ENGINES.mysql, ENGINES.mariadb]

/** Creates the test database when it is missing (never touches another one). */
export function ensureDb(e: Engine): void {
  if (e.id === 'postgres') {
    if (pg('postgres', `select 1 from pg_database where datname = '${DB}'`) === '') pg('postgres', `create database ${DB}`)
  } else (e.id === 'mysql' ? mysql : mariadb)(null, `create database if not exists ${DB}`)
}

export function dropDb(e: Engine): void {
  if (e.id === 'postgres') pg('postgres', `drop database if exists ${DB} with (force)`)
  else (e.id === 'mysql' ? mysql : mariadb)(null, `drop database if exists ${DB}`)
}

/** 300 rows of work_items (id, name, qty, note), a table without a key, and a table of one row with long text. Safe to call again. */
export function seedTables(e: Engine): void {
  const q = e.sql
  q('drop table if exists work_orders'); q('drop table if exists work_items'); q('drop table if exists work_nokey'); q('drop table if exists work_digits'); q('drop table if exists work_long')
  q('create table work_digits (d int)')
  q('insert into work_digits values (0),(1),(2),(3),(4),(5),(6),(7),(8),(9)')
  q(`create table work_items (${e.pk}, name varchar(40) not null, qty int, note varchar(100))`)
  q(`insert into work_items (name, qty, note) select concat('item-', n), n % 7, case when n % 5 = 0 then null else concat('note ', n) end from (select a.d + 10 * b.d + 100 * c.d + 1 as n from work_digits a, work_digits b, work_digits c where c.d < 3) t order by n`)
  q(`create table work_orders (id ${e.id === 'postgres' ? 'serial' : 'int auto_increment'} primary key, item_id int not null, foreign key (item_id) references work_items (id))`)
  q('create table work_nokey (a int, b varchar(20))')
  q(`insert into work_nokey values (1, 'one'), (2, 'two'), (3, 'three')`)
  q(`create table work_long (id int primary key, body ${e.id === 'postgres' ? 'text' : 'longtext'})`)
  q(`insert into work_long values (1, repeat('long text ', 40000))`)
}

/** 25,000 rows in work_big: more than the count a table does on opening (10,000), so its total starts as an estimate or a lower bound. */
export function seedBig(e: Engine): void {
  const q = e.sql
  q('drop table if exists work_big')
  q('create table work_big (id int primary key, v int)')
  q(`insert into work_big select n, n % 10 from (select a.d + 10 * b.d + 100 * c.d + 1000 * d.d + 10000 * f.d + 1 as n from work_digits a, work_digits b, work_digits c, work_digits d, work_digits f where f.d < 3) t where n <= 25000`)
  q(e.id === 'postgres' ? 'analyze work_big' : 'analyze table work_big')
}

/** Where to click on a header icon of the canvas grid: the widths come from the grid's data-col-widths attribute. */
export async function headerIcon(page: Page, table: string, col: number, icon: 'filter' | 'sort', gridName?: string): Promise<void> {
  const g = gridName ? page.getByRole('grid', { name: gridName }) : grid(page, table)
  const box = await g.boundingBox()
  const widths = ((await g.getAttribute('data-col-widths')) ?? '').split(',').map(Number)
  if (!box) throw new Error('the grid is not on screen')
  const right = 56 + widths.slice(0, col + 1).reduce((a, b) => a + b, 0)
  await page.mouse.click(box.x + right - (icon === 'filter' ? 36 : 15), box.y + 14)
}

export function dropTables(e: Engine): void {
  for (const t of ['work_orders', 'work_items', 'work_nokey', 'work_digits', 'work_long', 'work_big']) e.sql(`drop table if exists ${t}`)
}

/** Saves a connection straight through the core (the form has its own specs) and returns its id. */
export async function seed(request: APIRequestContext, e: Engine, name: string, mode: 'read-only' | 'ask' | 'full' = 'full'): Promise<string> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: e.conn(name, mode), secret: PW } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

export async function openApp(page: Page): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
}

/** Opens the table in a data tab: the connection in the tree, the name in the filter box, then a double click. */
export async function openTable(page: Page, connection: string, table: string): Promise<void> {
  const tree = page.getByRole('tree', { name: 'Explorer' })
  await tree.getByRole('treeitem', { name: new RegExp(connection) }).first().click()
  const filter = page.getByLabel('Filter explorer')
  await filter.fill(table)
  // The tree lists every database of the server and opens only what was expanded; the server matches below the filter open a table at once.
  const hit = page.getByRole('region', { name: 'Matches on the server' }).getByRole('button', { name: new RegExp(`^${table}\\s`) }).first()
  await expect(hit).toBeVisible({ timeout: 20_000 })
  await hit.click()
  await filter.fill('')
  await expect(page.getByRole('grid', { name: `${table} data` })).toBeVisible({ timeout: 30_000 })
}

export const grid = (page: Page, table: string) => page.getByRole('grid', { name: `${table} data` })

/** Moves the grid focus to a cell by keys: the grid starts at row 0, column 0 once it has the focus. */
export async function gotoCell(page: Page, table: string, row: number, col: number): Promise<void> {
  const g = grid(page, table)
  await g.focus()
  await page.keyboard.press('ControlOrMeta+Home')
  for (let i = 0; i < row; i++) await page.keyboard.press('ArrowDown')
  for (let i = 0; i < col; i++) await page.keyboard.press('ArrowRight')
}

/** The rows of the result as text, through the table view that screen readers use (the grid is a canvas). */
export async function visibleText(page: Page): Promise<string> {
  await resultMenu(page, 'View as table')
  const text = await page.getByRole('table', { name: 'Result rows' }).innerText()
  await resultMenu(page, 'View as grid')
  return text
}

/** Picks an item of the "More" menu of the visible result toolbar. */
export async function resultMenu(page: Page, item: string | RegExp): Promise<void> {
  await toolbar(page).locator('visible=true').getByRole('button', { name: 'More' }).click()
  await page.getByRole('menuitem', { name: item }).or(page.getByRole('menuitemradio', { name: item })).first().click()
}

export const toolbar = (page: Page) => page.getByRole('toolbar', { name: 'Result tools' })
export const footer = (page: Page) => page.locator('.rfoot').locator('visible=true')


/** A console on the connection with the SQL typed in (the editor is Monaco: select-all does not reach it in headless Chromium, so a fresh console is used). */
export async function consoleWith(page: Page, connection: string, sql: string): Promise<void> {
  await page.getByRole('button', { name: 'New console' }).first().click()
  await page.locator('[data-editor-state="ready"]:visible').waitFor()
  await page.getByLabel('Connection', { exact: true }).locator('visible=true').selectOption({ label: connection })
  await page.locator('[data-editor-state="ready"]:visible .view-lines').click()
  await page.keyboard.type(sql)
  await page.keyboard.press('Escape') // closes the suggestion list
}
export const editorText = (page: Page) => page.locator('[data-editor-state="ready"]:visible .view-lines')

/** Picks an item of a menu button of the visible console toolbar ("Console settings", "AI actions"). */
export async function consoleMenu(page: Page, menu: 'Console settings' | 'AI actions', item: string | RegExp): Promise<void> {
  await page.getByRole('toolbar', { name: 'Console' }).locator('visible=true').getByRole('button', { name: menu }).click()
  await page.getByRole('menuitem', { name: item }).or(page.getByRole('menuitemradio', { name: item })).first().click()
}

/** The three menu buttons of the AI chat strip: `Connection: Work`, `Model: gpt-x`, `Mode: Chat`. */
export const aiChip = (scope: Page | Locator, chip: 'Connection' | 'Model' | 'Mode'): Locator => scope.getByRole('button', { name: new RegExp(`^${chip}:`) })

/** Opens one of those menus and picks an item. */
export async function aiPick(scope: Page | Locator, chip: 'Connection' | 'Model' | 'Mode', item: string | RegExp): Promise<void> {
  await aiChip(scope, chip).click()
  // the checked item reads "Work ✓" (the tick is drawn by CSS, which Chromium puts into the name)
  const name = { name: typeof item === 'string' ? new RegExp(`^${item.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}( ✓)?$`) : item }
  await scope.getByRole('menuitemradio', name).or(scope.getByRole('menuitem', name)).click()
}
