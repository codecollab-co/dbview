// Shared by the er-*.spec.ts files: the test database `w4_data_er` on the PostgreSQL test container (port 55433), seeded through psql.
import { execFileSync } from 'node:child_process'
import { expect, type APIRequestContext, type Page } from '@playwright/test'
import { clickRail } from './rail'

export const PW = 'p@ss w/rd:1' // the test container's password (Makefile PG_PASS)
export const DB = 'w4_data_er'

function psql(db: string, sql: string): void {
  execFileSync('docker', ['exec', '-i', 'dbview-test-pg', 'psql', '-U', 'postgres', '-d', db, '-X', '-q', '-v', 'ON_ERROR_STOP=1'], { input: sql, stdio: ['pipe', 'pipe', 'pipe'] })
}

/** Creates the database fresh. Dropped again by `dropDb`. */
export function createDb(): void {
  execFileSync('docker', ['exec', 'dbview-test-pg', 'psql', '-U', 'postgres', '-X', '-q', '-c', `DROP DATABASE IF EXISTS ${DB} WITH (FORCE)`, '-c', `CREATE DATABASE ${DB}`], { stdio: 'pipe' })
}
export function dropDb(): void {
  execFileSync('docker', ['exec', 'dbview-test-pg', 'psql', '-U', 'postgres', '-X', '-q', '-c', `DROP DATABASE IF EXISTS ${DB} WITH (FORCE)`], { stdio: 'pipe' })
}

/** A small shop: one-to-many, one-to-one (profiles), a self reference (employees), an optional parent (orders.coupon_id) and a loose table. */
export function seedShop(): void {
  psql(DB, `
DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;
CREATE TABLE customers (id serial PRIMARY KEY, email text NOT NULL UNIQUE, name text NOT NULL);
CREATE TABLE coupons (id serial PRIMARY KEY, code text NOT NULL);
CREATE TABLE products (id serial PRIMARY KEY, title text NOT NULL, price numeric(10,2) NOT NULL);
CREATE TABLE orders (id serial PRIMARY KEY, customer_id int NOT NULL REFERENCES customers(id), coupon_id int REFERENCES coupons(id), placed_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE order_items (id serial PRIMARY KEY, order_id int NOT NULL REFERENCES orders(id), product_id int NOT NULL REFERENCES products(id), qty int NOT NULL);
CREATE TABLE profiles (customer_id int PRIMARY KEY REFERENCES customers(id), bio text);
CREATE TABLE employees (id serial PRIMARY KEY, name text NOT NULL, manager_id int REFERENCES employees(id));
CREATE TABLE audit_log (id serial PRIMARY KEY, what text);
COMMENT ON TABLE customers IS 'People who buy'; COMMENT ON COLUMN customers.email IS 'Login address';
CREATE SCHEMA tenant; CREATE TABLE tenant.accounts (id serial PRIMARY KEY, name text);
`)
}
export const SHOP_TABLES = ['audit_log', 'coupons', 'customers', 'employees', 'order_items', 'orders', 'products', 'profiles'] as const
/** customers<-orders, coupons<-orders, orders<-order_items, products<-order_items, customers<-profiles, employees<-employees */
export const SHOP_RELATIONS = 6

/** `n` tables in schema `big`, each pointing at an earlier one (a tree) with 8 columns. */
export function seedBig(n: number): void {
  const lines = ['DROP SCHEMA IF EXISTS big CASCADE; CREATE SCHEMA big;']
  for (let i = 0; i < n; i++) {
    const fk = i === 0 ? '' : `, parent_id int REFERENCES big.t${String(Math.floor((i - 1) / 3)).padStart(3, '0')}(id)`
    lines.push(`CREATE TABLE big.t${String(i).padStart(3, '0')} (id serial PRIMARY KEY, a text, b int, c numeric, d timestamptz, e boolean, f text${fk});`)
  }
  psql(DB, lines.join('\n'))
}

export async function seedConnection(request: APIRequestContext, name: string, mode: 'read-only' | 'full' = 'full'): Promise<string> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', {
    data: { connection: { name, typeId: 'postgres', host: '127.0.0.1', port: 55433, database: DB, user: 'postgres', mode, environment: 'dev', color: 'teal' }, secret: PW },
  })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

export async function openApp(page: Page): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
}

export const setTheme = (page: Page, theme: 'light' | 'dark') => page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)

/** Opens the ER diagram from the rail button (the connection is the only one there is). */
export async function openEr(page: Page): Promise<void> {
  await clickRail(page, 'ER diagram')
  await expect(page.getByTestId('er-view')).toBeVisible()
}

export const table = (page: Page, name: string) => page.getByTestId(`er-table-${name}`)
export const canvas = (page: Page) => page.getByTestId('er-canvas')

/** The translate(x y) of a table, as numbers. */
export async function posOf(page: Page, name: string): Promise<{ x: number; y: number }> {
  const t = await table(page, name).getAttribute('transform')
  const m = /translate\((-?[\d.]+) (-?[\d.]+)\)/.exec(t ?? '')
  if (!m) throw new Error(`no position for ${name}: ${t}`)
  return { x: Number(m[1]), y: Number(m[2]) }
}
