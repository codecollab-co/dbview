import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { BY_DAY, createDb, dropDb, openApp, openDashboards, seed } from './dash-helpers'

// Every chart type on one dashboard, in both themes: screenshots for a human to look at, and axe with no violations.
test.describe.configure({ mode: 'serial' })
test.beforeAll(() => { createDb() })
test.afterAll(() => { dropDb() })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const SHOTS = process.env['DASH_SHOTS'] ?? join('test-results-dash', 'shots')
mkdirSync(SHOTS, { recursive: true })

type Spec = { name: string; sql: string; type: string; mapping: object; options?: object; w: number; h: number }
const SPECS: Spec[] = [
  { name: 'Revenue by region and product', sql: 'SELECT region, product, sum(amount) AS total FROM dash_sales GROUP BY region, product ORDER BY region, product', type: 'bar', mapping: { x: 'region', y: ['total'], series: 'product' }, options: { stacked: true, legend: 'bottom' }, w: 4, h: 5 },
  { name: 'Daily total by region', sql: BY_DAY, type: 'line', mapping: { x: 'day', y: ['total'], series: 'region' }, options: { legend: 'bottom', smooth: true }, w: 8, h: 5 },
  { name: 'Share by region', sql: 'SELECT region, sum(amount) AS total FROM dash_sales GROUP BY region ORDER BY region', type: 'donut', mapping: { x: 'region', y: ['total'] }, options: { legend: 'right' }, w: 4, h: 5 },
  { name: 'Running days by product', sql: 'SELECT day, product, sum(amount) AS total FROM dash_sales GROUP BY day, product ORDER BY day, product', type: 'area', mapping: { x: 'day', y: ['total'], series: 'product' }, options: { stacked: true, legend: 'bottom' }, w: 4, h: 5 },
  { name: 'Amount against day of month', sql: "SELECT extract(day FROM day)::int AS dom, amount::float8 AS amount, region FROM dash_sales WHERE product = 'widget'", type: 'scatter', mapping: { x: 'dom', y: ['amount'], series: 'region' }, options: { legend: 'bottom' }, w: 4, h: 5 },
  { name: 'Weekday by region', sql: "SELECT to_char(day, 'Dy') AS wd, region, sum(amount) AS total FROM dash_sales GROUP BY 1, 2 ORDER BY 1, 2", type: 'heatmap', mapping: { x: 'wd', series: 'region', y: ['total'] }, options: { labels: true }, w: 4, h: 5 },
  { name: 'Total and rows per day (two scales)', sql: 'SELECT day, sum(amount) AS total, count(*) AS n FROM dash_sales GROUP BY day ORDER BY day', type: 'line', mapping: { x: 'day', y: ['total', 'n'], y2: ['n'] }, options: { legend: 'bottom' }, w: 6, h: 5 },
  { name: 'Rows', sql: 'SELECT count(*) AS n FROM dash_sales', type: 'number', mapping: { y: ['n'] }, options: { aggregate: 'first', suffix: ' rows' }, w: 3, h: 3 },
  { name: 'Best days', sql: 'SELECT day, sum(amount) AS total FROM dash_sales GROUP BY day ORDER BY total DESC LIMIT 12', type: 'table', mapping: {}, w: 6, h: 5 },
]

async function build(request: APIRequestContext): Promise<void> {
  const conn = await seed(request, 'Dash PG')
  let x = 0
  let y = 0
  let rowH = 0
  const tiles: object[] = []
  for (const [i, s] of SPECS.entries()) {
    const r = await request.post('/rpc/DashboardService.SaveChart', { data: { chart: { id: '', name: s.name, connectionId: conn, sql: s.sql, type: s.type, mapping: s.mapping, options: s.options ?? {}, params: [] } } })
    expect(r.ok(), await r.text()).toBeTruthy()
    const { id } = (await r.json()) as { id: string }
    if (x + s.w > 12) { x = 0; y += rowH; rowH = 0 }
    tiles.push({ id: `v${i}`, kind: 'chart', chartId: id, x, y, w: s.w, h: s.h })
    x += s.w
    rowH = Math.max(rowH, s.h)
  }
  tiles.push({ id: 'note', kind: 'text', text: 'Sales for November 2026. Two scales: read the left axis for total, the right axis for rows.', x: 6, y: y + rowH, w: 6, h: 2 })
  const d = await request.post('/rpc/DashboardService.SaveDashboard', { data: { dashboard: { id: '', name: 'Everything', tiles, refresh: { rule: 'manual' } } } })
  expect(d.ok(), await d.text()).toBeTruthy()
}

async function theme(page: Page, t: 'dark' | 'light'): Promise<void> {
  await page.evaluate((v) => document.documentElement.setAttribute('data-theme', v), t)
}
async function axe(page: Page, scope: string): Promise<void> {
  const r = await new AxeBuilder({ page }).include(scope).withTags(['wcag2a', 'wcag2aa']).analyze()
  expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)).toEqual([])
}

for (const t of ['dark', 'light'] as const) {
  test(`the dashboard, the builder and the list look right and pass axe (${t})`, async ({ page, request }) => {
    await build(request)
    await openApp(page)
    await theme(page, t)
    await openDashboards(page)
    await expect(page.getByTestId('dashboard-list')).toBeVisible()
    await page.screenshot({ path: join(SHOTS, `list-${t}.png`) })
    await axe(page, '[data-testid="dashboard-list"]')

    await page.getByRole('button', { name: /^Everything/ }).click()
    const dash = page.getByTestId('dashboard')
    await expect(dash.getByRole('img', { name: /donut chart/ })).toBeVisible()
    await expect(dash.getByRole('img', { name: /heatmap/ })).toBeVisible()
    await expect(dash.getByRole('img', { name: /^n: / })).toBeVisible()
    await expect(dash.getByRole('region', { name: 'Table' })).toBeVisible()
    await page.setViewportSize({ width: 1440, height: 1500 }) // the whole board in one picture
    await page.screenshot({ path: join(SHOTS, `dashboard-${t}.png`) })
    await page.setViewportSize({ width: 1440, height: 900 })
    await axe(page, '[data-testid="dashboard"]')

    // a tooltip, by keyboard (the same path a screen reader user has)
    const line = dash.getByRole('img', { name: /Daily total by region/ })
    await line.focus()
    await page.keyboard.press('ArrowRight')
    await page.keyboard.press('ArrowRight')
    await expect(dash.getByRole('status').filter({ hasText: 'north' }).first()).toBeVisible()
    await page.screenshot({ path: join(SHOTS, `tooltip-${t}.png`) })
    await page.keyboard.press('Escape')

    // edit mode
    await dash.getByRole('button', { name: 'Edit', exact: true }).click()
    await page.screenshot({ path: join(SHOTS, `edit-${t}.png`), fullPage: true })
    await axe(page, '[data-testid="dashboard"]')
    await dash.getByRole('button', { name: 'Cancel' }).click()

    // the builder on one of the charts
    await dash.getByRole('button', { name: 'Edit chart Revenue by region and product' }).click()
    const b = page.getByTestId('builder')
    await expect(b.getByRole('button', { name: 'Run' })).toBeVisible()
    await b.getByRole('button', { name: 'Run' }).click()
    await expect(b.getByLabel('Preview').getByRole('img', { name: /bar chart/ })).toBeVisible()
    await page.screenshot({ path: join(SHOTS, `builder-${t}.png`) })
    await axe(page, '[data-testid="builder"]')
  })
}

test('presentation mode in both themes', async ({ page, request }) => {
  await build(request)
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: /^Everything/ }).click()
  await page.getByTestId('dashboard').getByRole('button', { name: 'Present' }).click()
  for (const t of ['dark', 'light'] as const) {
    await theme(page, t)
    await page.screenshot({ path: join(SHOTS, `present-${t}.png`) })
  }
  await page.keyboard.press('ArrowRight')
  await page.screenshot({ path: join(SHOTS, 'present-spot-light.png') })
})

for (const t of ['dark', 'light'] as const) {
  test(`the PNG of a chart and of the whole dashboard follow the theme (${t})`, async ({ page, request }) => {
    await build(request)
    await openApp(page)
    await theme(page, t)
    await openDashboards(page)
    await page.getByRole('button', { name: /^Everything/ }).click()
    const dash = page.getByTestId('dashboard')
    await expect(dash.getByRole('img', { name: /heatmap/ })).toBeVisible()
    for (const [button, file] of [['Save Share by region as an image', `png-chart-${t}.png`], ['Save Weekday by region as an image', `png-heatmap-${t}.png`], ['PNG', `png-dashboard-${t}.png`]] as const) {
      const d = page.waitForEvent('download')
      await dash.getByRole('button', { name: button, exact: true }).click()
      await (await d).saveAs(join(SHOTS, file))
    }
  })
}
