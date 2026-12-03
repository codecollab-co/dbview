// Shared by the dash-*.spec.ts files: the PostgreSQL test database w4_data_dash (made here, dropped at the end of each file),
// connections saved straight through the core, and a small OpenAI-compatible model that answers with a chart suggestion.
import { execFileSync } from 'node:child_process'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { expect, type APIRequestContext, type Page } from '@playwright/test'

export const PW = 'p@ss w/rd:1' // the test containers' password (Makefile PG_PASS)
export const DB = 'w4_data_dash'

const docker = (args: readonly string[]): string => execFileSync('docker', ['exec', '-i', 'dbview-test-pg', ...args], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] })
/** Runs SQL outside DBView, on a database of the test container. */
export const pg = (sql: string, db: string = DB): string => docker(['psql', '-U', 'postgres', '-d', db, '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', sql]).trim()

/** Creates w4_data_dash with a month of sales: 3 regions x 2 products x 30 days, amounts that vary by day. */
export function createDb(): void {
  dropDb()
  pg(`CREATE DATABASE ${DB}`, 'postgres')
  pg(`CREATE TABLE dash_sales AS
    SELECT d::date AS day, r AS region, p AS product, ((extract(day FROM d)::int * 7 + length(r) * 13 + length(p) * 3) % 50 + 10)::numeric(10,2) AS amount
    FROM generate_series(date '2026-11-01', date '2026-11-30', interval '1 day') d, unnest(ARRAY['north','south','east']) r, unnest(ARRAY['widget','gadget']) p`)
}
/** Drops it, also while the adapter still holds connections to it. */
export function dropDb(): void { pg(`DROP DATABASE IF EXISTS ${DB} WITH (FORCE)`, 'postgres') }

export const total = (where = 'true'): number => Number(pg(`SELECT coalesce(sum(amount), 0) FROM dash_sales WHERE ${where}`))

export type Mode = 'read-only' | 'ask' | 'full'
/** Saves a PostgreSQL connection through the core and returns its id. `database` is w4_data_dash, or `demo` (read-only data, never written). */
export async function seed(request: APIRequestContext, name: string, database: string = DB, mode: Mode = 'full'): Promise<string> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: { name, typeId: 'postgres', host: '127.0.0.1', port: 55433, database, user: 'postgres', mode, environment: 'dev', color: 'teal' }, secret: PW } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

export async function openApp(page: Page): Promise<void> {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
}

export async function openDashboards(page: Page): Promise<void> {
  await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Dashboards' }).click()
  await expect(page.getByTestId('dashboard-list')).toBeVisible()
}

export const BY_REGION = 'SELECT region, sum(amount) AS total, count(*) AS n FROM dash_sales GROUP BY region ORDER BY region'
export const BY_DAY = 'SELECT day, region, sum(amount) AS total FROM dash_sales GROUP BY day, region ORDER BY day, region'

/** Fills the chart builder (new chart), runs the query and waits for the preview. */
export async function buildChart(page: Page, o: { name: string; connection: string; sql: string; type?: string }): Promise<void> {
  const ui = page.getByTestId('builder')
  await ui.getByLabel('Name', { exact: true }).fill(o.name)
  await ui.getByLabel('Connection').selectOption({ label: o.connection })
  await ui.getByLabel(/^SQL/).fill(o.sql)
  await ui.getByRole('button', { name: 'Run' }).click()
  await expect(ui.getByLabel('Preview')).not.toContainText('Running')
  if (o.type) await ui.getByRole('group', { name: 'Chart type' }).getByRole('button', { name: o.type, exact: true }).click()
}

export type FakeChartModel = { readonly url: string; readonly bodies: string[]; readonly close: () => Promise<void> }
/** An OpenAI-compatible server on loopback whose one answer is a fenced JSON chart spec. */
export async function startChartModel(answer: object): Promise<FakeChartModel> {
  const bodies: string[] = []
  const server: Server = createServer((req, res) => {
    let body = ''
    req.on('data', (c: Buffer) => { body += c.toString() })
    req.on('end', () => {
      bodies.push(body)
      res.setHeader('content-type', 'text/event-stream')
      const text = `\`\`\`json\n${JSON.stringify(answer)}\n\`\`\``
      res.write(`data: ${JSON.stringify({ choices: [{ index: 0, delta: { content: text } }] })}\n\n`)
      res.write(`data: ${JSON.stringify({ choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] })}\n\n`)
      res.end('data: [DONE]\n\n')
    })
  })
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r))
  const port = (server.address() as AddressInfo).port
  return { url: `http://127.0.0.1:${port}/v1`, bodies, close: () => new Promise((r) => { server.closeAllConnections(); server.close(() => r()) }) }
}

export async function addModel(request: APIRequestContext, url: string): Promise<void> {
  const r = await request.post('/rpc/AIService.SaveProvider', { data: { provider: { id: '', kind: 'openai-compatible', name: 'Chart model', baseUrl: url, defaultModel: 'gpt-x', options: {} }, apiKey: 'test-key' } })
  expect(r.ok(), await r.text()).toBeTruthy()
}
