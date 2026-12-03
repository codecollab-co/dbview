import { expect, test as base, type APIRequestContext, type Page } from '@playwright/test'

/** Connection details of the UI suite's PostgreSQL (port 55446, test-only password). */
export const PG = { host: '127.0.0.1', port: 55446, database: 'appdb', user: 'postgres', secret: 'uie2e' } as const

type Fixtures = { real: boolean; api: APIRequestContext }

async function realCore(request: APIRequestContext): Promise<boolean> {
  const r = await request.get('/health').catch(() => null)
  const body: unknown = r && r.ok() ? await r.json().catch(() => null) : null
  return typeof body === 'object' && body !== null && 'ok' in body && body.ok === true
}

export const test = base.extend<Fixtures>({
  real: async ({ request }, use) => { await use(await realCore(request)) },
  api: async ({ request }, use) => { await use(request) },
})
export { expect }

/** Specs that need the real core and the test database. */
export function realOnly(t: typeof test) {
  t.beforeEach(async ({ real, request }) => {
    t.skip(!real, 'the e2e adapter is not running')
    await request.post('/e2e/reset', { data: {} })
  })
}

export type SeedConn = { name?: string; mode?: 'read-only' | 'ask' | 'full'; environment?: 'dev' | 'test' | 'prod'; color?: string }

/** Creates a connection to the test database straight through the core (fast path for specs that are not about the form). */
export async function seedConnection(request: APIRequestContext, o: SeedConn = {}): Promise<string> {
  const r = await request.post('/rpc/ConnectionService.SaveConnection', {
    data: { connection: { name: o.name ?? 'Shop', typeId: 'postgres', host: PG.host, port: PG.port, database: PG.database, user: PG.user, mode: o.mode ?? 'full', environment: o.environment ?? 'dev', color: o.color ?? 'blue' }, secret: PG.secret },
  })
  expect(r.ok()).toBeTruthy()
  return ((await r.json()) as { id: string }).id
}

export async function openApp(page: Page, query = ''): Promise<void> {
  await page.goto(`/${query}`)
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
}

/** Types SQL into the visible Monaco editor (or the textarea fallback), replacing what was there. */
export async function typeSql(page: Page, sql: string): Promise<void> {
  const editor = page.locator('[data-editor-state="ready"]:visible .view-lines, textarea.monaco-fallback:visible').first()
  await editor.click()
  await page.evaluate(() => (window as unknown as { __e2eClear?: () => void }).__e2eClear?.())
  await page.keyboard.type(sql)
  await page.keyboard.press('Escape') // close the suggestion list
}

export async function newConsole(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'New console' }).first().click()
  await page.locator('[data-editor-state="ready"]:visible').waitFor()
}

/** Runs the current statement of the visible console. */
export async function run(page: Page, sql: string): Promise<void> {
  await typeSql(page, sql)
  await page.keyboard.press('ControlOrMeta+Enter')
}

export async function pickConnection(page: Page, name: string): Promise<void> {
  await page.getByLabel('Connection', { exact: true }).locator('visible=true').selectOption({ label: name })
}

/** The footer count of the result that is on screen (hidden tabs keep their own). */
export const rowCount = (page: Page) => page.getByTestId('row-count').locator('visible=true').first()
