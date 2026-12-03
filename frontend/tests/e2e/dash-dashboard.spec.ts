import { readFileSync } from 'node:fs'
import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { BY_REGION, createDb, dropDb, openApp, openDashboards, pg, seed, total } from './dash-helpers'

// Dashboards against the real core: layout, filters, kept results and refresh rules, presentation, PNG, export and import.
test.describe.configure({ mode: 'serial' })
test.beforeAll(() => { createDb() })
test.afterAll(() => { dropDb() })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const DAILY = 'SELECT day, sum(amount) AS total FROM dash_sales WHERE day BETWEEN {{span.from}} AND {{span.to}} GROUP BY day ORDER BY day'

type Saved = { id: string; name: string }
async function chart(request: APIRequestContext, body: object): Promise<Saved> {
  const r = await request.post('/rpc/DashboardService.SaveChart', { data: { chart: { id: '', params: [], options: { legend: 'bottom' }, ...body } } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return (await r.json()) as Saved
}
async function charts(request: APIRequestContext, connectionId: string): Promise<Saved[]> {
  return [
    await chart(request, { name: 'Sales by region', connectionId, sql: BY_REGION, type: 'bar', mapping: { x: 'region', y: ['total'] } }),
    await chart(request, { name: 'Daily total', connectionId, sql: DAILY, type: 'line', mapping: { x: 'day', y: ['total'] }, params: [{ name: 'span', label: 'Period', type: 'daterange', default: { from: '2026-11-01', to: '2026-11-30' } }] }),
    await chart(request, { name: 'Rows', connectionId, sql: 'SELECT count(*) AS n FROM dash_sales', type: 'number', mapping: { y: ['n'] }, options: { aggregate: 'first' } }),
  ]
}
async function board(request: APIRequestContext, name: string, list: Saved[], refresh: object = { rule: 'manual' }): Promise<string> {
  const tiles = list.map((c, i) => ({ id: `t${i}`, kind: 'chart', chartId: c.id, x: (i % 2) * 6, y: Math.floor(i / 2) * 5, w: 6, h: 5 }))
  const r = await request.post('/rpc/DashboardService.SaveDashboard', { data: { dashboard: { id: '', name, tiles, refresh } } })
  expect(r.ok(), await r.text()).toBeTruthy()
  return ((await r.json()) as Saved).id
}
const open = async (page: Page, name: string) => {
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: new RegExp(`^${name}`) }).first().click()
  await expect(page.getByTestId('dashboard')).toBeVisible()
}
const tile = (page: Page, name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })
const rect = async (page: Page, name: string) => { const b = await tile(page, name).boundingBox(); if (!b) throw new Error(`no tile ${name}`); return b }
const D = (page: Page) => page.getByTestId('dashboard')
const asOf = (page: Page) => page.getByTestId('as-of')

test('makes a dashboard in the UI, lays it out by pointer and keyboard, and keeps the layout after a reload', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  await charts(request, conn)
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: 'New dashboard' }).first().click()
  await page.getByRole('dialog', { name: 'New dashboard' }).getByLabel('Name').fill('Sales board')
  await page.getByRole('dialog', { name: 'New dashboard' }).getByLabel('Refresh').selectOption('on_open')
  await page.screenshot({ path: test.info().outputPath('new-dashboard.png') })
  await page.getByRole('dialog', { name: 'New dashboard' }).getByRole('button', { name: 'Create' }).click()
  await expect(page.getByText('This dashboard is empty.')).toBeVisible()
  await expect(page.locator('#rule')).toHaveValue('on_open') // the dialog's refresh rule is on the new dashboard

  for (const name of ['Sales by region', 'Daily total', 'Rows']) {
    await D(page).getByRole('button', { name: 'Add chart', exact: true }).click()
    await page.getByRole('dialog', { name: 'Add a chart' }).getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Add' }).click()
  }
  await D(page).getByRole('button', { name: 'Add note', exact: true }).click()
  await page.getByLabel('Note text').fill('Numbers are for November.')
  await expect(page.getByRole('listitem')).toHaveCount(4)

  // keyboard: arrows move a tile one cell, shift with arrows resizes it
  const region = tile(page, 'Sales by region')
  await region.focus()
  const before = await rect(page, 'Sales by region')
  await region.press('Shift+ArrowRight')
  await region.press('Shift+ArrowRight')
  expect((await rect(page, 'Sales by region')).width).toBeGreaterThan(before.width + 100)

  // pointer: drag the title bar of one tile; whatever it lands on makes room, and nothing overlaps
  const head = tile(page, 'Rows').locator('.tile-head')
  const hb = await head.boundingBox()
  if (!hb) throw new Error('no head')
  await page.mouse.move(hb.x + 30, hb.y + 10)
  await page.mouse.down()
  await page.mouse.move(hb.x + 30, hb.y - 300, { steps: 8 })
  await page.mouse.up()
  const rects = await Promise.all(['Sales by region', 'Daily total', 'Rows'].map((n) => rect(page, n)))
  for (let i = 0; i < rects.length; i++) for (let j = i + 1; j < rects.length; j++) {
    const a = rects[i]; const b = rects[j]
    if (!a || !b) continue
    expect(a.x + a.width <= b.x + 1 || b.x + b.width <= a.x + 1 || a.y + a.height <= b.y + 1 || b.y + b.height <= a.y + 1, `tiles ${i} and ${j} overlap`).toBe(true)
  }

  await D(page).getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByText('Dashboard saved.')).toBeVisible()
  const saved = await Promise.all(['Sales by region', 'Daily total', 'Rows'].map((n) => rect(page, n)))

  await page.reload()
  await openDashboards(page)
  await page.getByRole('button', { name: /^Sales board/ }).click()
  await expect(page.getByRole('heading', { name: 'Sales by region' })).toBeVisible()
  const again = await Promise.all(['Sales by region', 'Daily total', 'Rows'].map((n) => rect(page, n)))
  again.forEach((r, i) => { expect(Math.abs(r.x - (saved[i]?.x ?? 0)), `x of tile ${i}`).toBeLessThan(2); expect(Math.abs(r.y - (saved[i]?.y ?? 0)), `y of tile ${i}`).toBeLessThan(2); expect(Math.abs(r.width - (saved[i]?.width ?? 0))).toBeLessThan(2) })
  await expect(page.getByText('Numbers are for November.')).toBeVisible()
  // each chart drew its data
  await expect(tile(page, 'Sales by region').getByRole('img', { name: /bar chart, 3 categories/ })).toBeVisible()
  await expect(tile(page, 'Rows').getByRole('img', { name: /^n: 180$/ })).toBeVisible()
})

test('a filter changes what the charts that use it show, and the as-of time says when the data was read', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  await board(request, 'Filtered', await charts(request, conn))
  await open(page, 'Filtered')
  const daily = tile(page, 'Daily total')
  await expect(daily.getByRole('img', { name: /line chart, 30 categories/ })).toBeVisible()
  await expect(asOf(page)).toContainText(/^As of /)
  await page.getByLabel('Period: from').fill('2026-11-03')
  await page.getByLabel('to', { exact: true }).fill('2026-11-07')
  await expect(daily.getByRole('img', { name: /line chart, 5 categories/ })).toBeVisible()
  // a preset sets the range in one step
  await page.getByLabel('Period preset').selectOption('7d')
  await expect(page.getByLabel('to', { exact: true })).not.toHaveValue('2026-11-07')
  // a range that ends before it starts runs nothing and says why
  await page.getByLabel('Period: from').fill('2026-12-31')
  await page.getByLabel('to', { exact: true }).fill('2026-01-01')
  await expect(page.getByText('Start is after the end.')).toBeVisible()
})

test('manual keeps the last result until Refresh; on open and every N seconds read the database again', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  const list = await charts(request, conn)
  const id = await board(request, 'Rules', list)
  const rows = (page: Page) => tile(page, 'Rows')
  await open(page, 'Rules')
  await expect(rows(page).getByRole('img', { name: /^n: 180$/ })).toBeVisible()

  pg("INSERT INTO dash_sales VALUES (date '2026-11-30', 'north', 'widget', 1)")
  await page.reload()
  await openDashboards(page)
  await page.getByRole('button', { name: /^Rules/ }).click()
  await expect(rows(page).getByRole('img', { name: /^n: 180$/ })).toBeVisible() // the kept result
  await expect(asOf(page)).toContainText('kept result')
  await D(page).getByRole('button', { name: 'Refresh', exact: true }).click()
  await expect(rows(page).getByRole('img', { name: /^n: 181$/ })).toBeVisible()
  await expect(asOf(page)).not.toContainText('kept result')

  // on open: a new row shows up without pressing anything
  const put = async (refresh: object) => {
    const g = await (await request.post('/rpc/DashboardService.GetDashboard', { data: { id } })).json() as object
    const r = await request.post('/rpc/DashboardService.SaveDashboard', { data: { dashboard: { ...g, refresh } } })
    expect(r.ok(), await r.text()).toBeTruthy()
  }
  await put({ rule: 'on_open' })
  pg("INSERT INTO dash_sales VALUES (date '2026-11-30', 'north', 'widget', 1)")
  await page.reload()
  await openDashboards(page)
  await page.getByRole('button', { name: /^Rules/ }).click()
  await expect(page.getByText('Refreshes on open')).toBeVisible()
  await expect(rows(page).getByRole('img', { name: /^n: 182$/ })).toBeVisible()

  // every 10 seconds
  await put({ rule: 'interval', everySeconds: 10 })
  await page.reload()
  await openDashboards(page)
  await page.getByRole('button', { name: /^Rules/ }).click()
  await expect(page.getByText('Every 10 s')).toBeVisible()
  pg("INSERT INTO dash_sales VALUES (date '2026-11-30', 'north', 'widget', 1)")
  await expect(rows(page).getByRole('img', { name: /^n: 183$/ })).toBeVisible({ timeout: 30_000 })
})

test('presentation mode: keys refresh, spotlight one chart, and leave', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  await board(request, 'On the wall', await charts(request, conn))
  await open(page, 'On the wall')
  await D(page).getByRole('button', { name: 'Present', exact: true }).click()
  await expect(page.getByTestId('dashboard')).toHaveClass(/present/)
  await page.keyboard.press('ArrowRight')
  await expect(page.getByRole('listitem')).toHaveCount(0) // the grid is replaced by one chart
  await expect(page.getByTestId('dashboard').getByRole('heading', { name: 'Sales by region' })).toBeVisible()
  await page.keyboard.press('ArrowRight')
  await expect(page.getByTestId('dashboard').getByRole('heading', { name: 'Daily total' })).toBeVisible()
  await page.keyboard.press('a')
  await expect(page.getByRole('listitem')).toHaveCount(3)
  const before = await asOf(page).innerText()
  await page.waitForTimeout(1100)
  await page.keyboard.press('r')
  await expect.poll(() => asOf(page).innerText()).not.toBe(before)
  await page.keyboard.press('Escape')
  await expect(page.getByTestId('dashboard')).not.toHaveClass(/present/)
})

function pngSize(file: string): { w: number; h: number } {
  const b = readFileSync(file)
  expect(b.subarray(0, 8).toString('hex')).toBe('89504e470d0a1a0a')
  return { w: b.readUInt32BE(16), h: b.readUInt32BE(20) }
}

test('saves a chart and a whole dashboard as PNG images', async ({ page, request }, info) => {
  const conn = await seed(request, 'Dash PG')
  await board(request, 'Pictures', await charts(request, conn))
  await open(page, 'Pictures')
  await expect(tile(page, 'Sales by region').getByRole('img', { name: /bar chart/ })).toBeVisible()
  await expect(tile(page, 'Rows').getByRole('img', { name: /^n: / })).toBeVisible()

  const one = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Save Sales by region as an image' }).click()
  const d1 = await one
  expect(d1.suggestedFilename()).toBe('Sales by region.png')
  const p1 = info.outputPath('chart.png')
  await d1.saveAs(p1)
  expect(pngSize(p1)).toEqual({ w: 1952, h: 1152 })

  const all = page.waitForEvent('download')
  await D(page).getByRole('button', { name: 'PNG', exact: true }).click()
  const d2 = await all
  expect(d2.suggestedFilename()).toBe('Pictures.png')
  const p2 = info.outputPath('dashboard.png')
  await d2.saveAs(p2)
  const s2 = pngSize(p2)
  expect(s2.w).toBe(2880)
  expect(s2.h).toBeGreaterThan(900)
})

test('exports a dashboard as a file without credentials and imports it again', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  await board(request, 'Travelling', await charts(request, conn))
  await open(page, 'Travelling')
  await D(page).getByRole('button', { name: 'Export', exact: true }).click()
  const dlg = page.getByRole('dialog', { name: /Export "Travelling"/ })
  await expect(dlg.getByLabel('Dashboard file')).toHaveValue(/dbview-dashboard/) // the box says "Preparing…" until the export arrives
  const text = await dlg.getByLabel('Dashboard file').inputValue()
  expect(text).toContain('"format": "dbview-dashboard"')
  expect(text).toContain('Dash PG')
  expect(text).not.toContain('p@ss')
  expect(text).not.toContain(conn)
  await dlg.getByRole('button', { name: 'Close' }).click()

  await D(page).getByRole('button', { name: 'Dashboards', exact: true }).click()
  await page.getByRole('button', { name: 'Import' }).click()
  const imp = page.getByRole('dialog', { name: 'Import a dashboard' })
  await imp.getByLabel('or paste it here').fill('{"format":"dbview-dashboard","version":1,"surprise":true}')
  await imp.getByRole('button', { name: 'Check the file' }).click()
  await expect(imp.getByRole('alert')).toBeVisible()
  await imp.getByLabel('or paste it here').fill(text)
  await imp.getByRole('button', { name: 'Check the file' }).click()
  await expect(imp).toContainText('Travelling (2): 3 charts, 3 tiles.')
  await imp.getByRole('button', { name: 'Import' }).click()
  await expect(page.getByTestId('dashboard')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Travelling (2)' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Sales by region (2)' })).toBeVisible()
})

test('an imported file that names a connection you do not have asks you to choose one', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  const id = await board(request, 'Elsewhere', await charts(request, conn))
  const file = JSON.stringify((await (await request.post('/rpc/DashboardService.ExportDashboard', { data: { id } })).json()))
  await request.post('/e2e/reset', { data: {} }) // forget everything, then bring only a differently named connection back
  await seed(request, 'Other PG')
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: 'Import' }).click()
  const imp = page.getByRole('dialog', { name: 'Import a dashboard' })
  await imp.getByLabel('or paste it here').fill(file)
  await imp.getByRole('button', { name: 'Check the file' }).click()
  await expect(imp.getByLabel('Dash PG')).toBeVisible()
  await expect(imp.getByRole('button', { name: 'Import' })).toBeDisabled()
  await imp.getByLabel('Dash PG').selectOption({ label: 'Other PG' })
  await imp.getByRole('button', { name: 'Import' }).click()
  await expect(page.getByRole('heading', { name: 'Elsewhere' })).toBeVisible()
})

test('deleting a chart takes it off the dashboards; deleting a dashboard keeps its charts', async ({ page, request }) => {
  const conn = await seed(request, 'Dash PG')
  await board(request, 'Doomed', await charts(request, conn))
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: 'Delete chart Rows' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: /^Doomed/ }).click()
  await expect(page.getByRole('heading', { name: 'Rows', exact: true })).toHaveCount(0)
  await expect(page.getByRole('listitem')).toHaveCount(2)
  await D(page).getByRole('button', { name: 'Dashboards', exact: true }).click()
  await page.getByRole('button', { name: 'Delete dashboard Doomed' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByRole('button', { name: /^Doomed/ })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Charts' })).toContainText('Sales by region')
  expect(total()).toBeGreaterThan(0)
})
