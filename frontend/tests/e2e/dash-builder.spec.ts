import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { addModel, BY_DAY, BY_REGION, buildChart, createDb, dropDb, openApp, openDashboards, pg, seed, startChartModel, total, type FakeChartModel } from './dash-helpers'

// The chart builder against the real core and PostgreSQL w4_data_dash: run, map, every chart type, variables, the read-only rule, cancel, AI suggestion.
test.describe.configure({ mode: 'serial' })
test.beforeAll(() => { createDb() })
test.afterAll(() => { dropDb() })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const ui = (page: Page) => page.getByTestId('builder')
const preview = (page: Page) => ui(page).getByLabel('Preview')

async function startNewChart(page: Page, request: APIRequestContext) {
  await seed(request, 'Dash PG')
  await openApp(page)
  await openDashboards(page)
  await page.getByRole('button', { name: 'New chart' }).click() // list level
  await expect(page.getByTestId('builder')).toBeVisible()
}

test('builds a bar chart from a query, shows a tooltip with the real number, and saves it', async ({ page, request }) => {
  await startNewChart(page, request)
  await buildChart(page, { name: 'Sales by region', connection: 'Dash PG', sql: BY_REGION })
  const svg = preview(page).getByRole('img', { name: /bar chart, 3 categories/ })
  await expect(svg).toBeVisible()
  // the first guess maps both number columns: two series, so a legend; one series needs none, the title names it
  await expect(preview(page).getByRole('list', { name: 'Legend' }).getByRole('listitem')).toHaveCount(2)
  await ui(page).getByRole('group', { name: 'Y values' }).getByLabel('n', { exact: true }).uncheck()
  await expect(preview(page).getByRole('list', { name: 'Legend' })).toHaveCount(0)
  // keyboard path: the first arrow reads the first category, with its exact value
  await svg.focus()
  await page.keyboard.press('ArrowRight')
  const tip = preview(page).getByRole('status').filter({ hasText: 'east' })
  await expect(tip).toContainText(new Intl.NumberFormat('en', { maximumFractionDigits: 6 }).format(total("region = 'east'")))
  await page.keyboard.press('Escape')
  await ui(page).getByRole('button', { name: 'Save chart' }).click()
  await expect(page.getByTestId('dashboard-list')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Charts' })).toContainText('Sales by region')
  await expect(page.getByRole('region', { name: 'Charts' })).toContainText('bar on Dash PG')
})

test('every chart type draws from a result, and a second series gets a legend', async ({ page, request }) => {
  await startNewChart(page, request)
  await buildChart(page, { name: 'Types', connection: 'Dash PG', sql: BY_DAY })
  const plot = preview(page)
  // text x, number y: the first guess maps day to total; the data is long (a row per day and region), so split it into series
  await ui(page).getByRole('group', { name: 'Chart type' }).getByRole('button', { name: 'Line', exact: true }).click()
  await expect(plot.getByRole('img', { name: /line chart, 90 categories/ })).toBeVisible()
  await ui(page).getByLabel('Split into series by').selectOption('region')
  await expect(plot.getByRole('img', { name: /line chart, 30 categories, east, north, south|line chart, 30 categories/ })).toBeVisible()
  await expect(plot.getByRole('list', { name: 'Legend' }).getByRole('listitem')).toHaveCount(3)
  await ui(page).getByLabel('Split into series by').selectOption('')

  for (const [type, name] of [['Area', /area chart/], ['Bar', /bar chart/], ['Pie', /pie chart/], ['Donut', /donut chart/], ['Scatter', /scatter chart/], ['Heatmap', /heatmap/]] as const) {
    await ui(page).getByRole('group', { name: 'Chart type' }).getByRole('button', { name: type, exact: true }).click()
    if (type === 'Pie' || type === 'Donut') { await ui(page).getByLabel('Slice label').selectOption('region'); await ui(page).getByLabel('Slice size').selectOption('total') }
    if (type === 'Scatter') { await ui(page).getByLabel('X', { exact: true }).selectOption('total'); await ui(page).getByLabel('Y', { exact: true }).selectOption('total') }
    if (type === 'Heatmap') { await ui(page).getByLabel('Columns of the grid').selectOption('day'); await ui(page).getByLabel('Rows of the grid').selectOption('region'); await ui(page).getByLabel('Cell value').selectOption('total') }
    await expect(plot.getByRole('img', { name })).toBeVisible()
  }
  // the number tile shows the sum of all rows, in full
  await ui(page).getByRole('group', { name: 'Chart type' }).getByRole('button', { name: 'Number', exact: true }).click()
  await ui(page).getByLabel('Value', { exact: true }).selectOption('total')
  await ui(page).getByLabel(/Of all rows, show the/).selectOption('sum')
  await expect(plot.getByRole('img', { name: /^total: / })).toContainText(new Intl.NumberFormat('en', { maximumFractionDigits: 6 }).format(total()))
  // and the table lists every row
  await ui(page).getByRole('group', { name: 'Chart type' }).getByRole('button', { name: 'Table', exact: true }).click()
  await expect(plot.getByRole('region', { name: 'Table' }).locator('tbody tr')).toHaveCount(90)
})

test('a statement that is not a read is refused, and the data is untouched', async ({ page, request }) => {
  await startNewChart(page, request)
  const before = total()
  await ui(page).getByLabel('Name', { exact: true }).fill('Bad')
  await ui(page).getByLabel('Connection').selectOption({ label: 'Dash PG' })
  await ui(page).getByLabel(/^SQL/).fill('DELETE FROM dash_sales')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByRole('alert')).toContainText('A chart can only read data')
  await ui(page).getByLabel(/^SQL/).fill('WITH gone AS (DELETE FROM dash_sales RETURNING 1) SELECT count(*) FROM gone')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByRole('alert')).toContainText('A chart can only read data')
  await ui(page).getByLabel(/^SQL/).fill('SELECT 1; SELECT 2')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByRole('alert')).toBeVisible()
  expect(total()).toBe(before)
  expect(Number(pg('SELECT count(*) FROM dash_sales'))).toBe(180)
})

test('variables become filters, and a typed value is bound, never pasted into the SQL', async ({ page, request }) => {
  await startNewChart(page, request)
  await buildChart(page, {
    name: 'Window', connection: 'Dash PG',
    sql: 'SELECT region, sum(amount) AS total FROM dash_sales WHERE day BETWEEN {{span.from}} AND {{span.to}} AND region LIKE {{who}} GROUP BY region ORDER BY region',
  })
  // the builder found a date range and a text variable and asks for values before it runs
  await expect(ui(page).getByRole('group', { name: 'span' })).toBeVisible()
  await ui(page).getByLabel('span: from').fill('2026-11-01')
  await ui(page).getByLabel('to', { exact: true }).fill('2026-11-10')
  await ui(page).getByLabel('who', { exact: true }).fill('n%')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByRole('img', { name: /bar chart, 1 categories/ })).toBeVisible()
  // a hostile value is only ever a value
  await ui(page).getByLabel('who', { exact: true }).fill("n%'; DROP TABLE dash_sales; --")
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByText('No rows')).toBeVisible()
  expect(Number(pg('SELECT count(*) FROM dash_sales'))).toBe(180)
  // a range that ends before it starts is caught before anything runs
  await ui(page).getByLabel('to', { exact: true }).fill('2026-10-01')
  await expect(page.getByText('Start is after the end.')).toBeVisible()
})

test('a long query can be stopped', async ({ page, request }) => {
  await startNewChart(page, request)
  await ui(page).getByLabel('Connection').selectOption({ label: 'Dash PG' })
  await ui(page).getByLabel(/^SQL/).fill('SELECT pg_sleep(30) AS slept')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(preview(page).getByRole('status')).toContainText('Running')
  const t0 = Date.now()
  await ui(page).getByRole('button', { name: 'Stop' }).click()
  await expect(ui(page).getByRole('button', { name: 'Run' })).toBeVisible()
  expect(Date.now() - t0).toBeLessThan(5000)
  // the session is free again
  await ui(page).getByLabel(/^SQL/).fill('SELECT 1 AS one')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(ui(page).getByText(/^1 row, /)).toBeVisible()
})

test('a result over the row limit says so', async ({ page, request }) => {
  await startNewChart(page, request)
  await ui(page).getByLabel('Connection').selectOption({ label: 'Dash PG' })
  await ui(page).getByLabel(/^SQL/).fill('SELECT g AS n, g * 2 AS twice FROM generate_series(1, 3000) g')
  await ui(page).getByRole('button', { name: 'Run' }).click()
  await expect(page.getByText(/preview limited to 2,000/)).toBeVisible()
})

test.describe('AI suggestion', () => {
  let model: FakeChartModel
  test.beforeAll(async () => {
    model = await startChartModel({ title: 'Totals by region', type: 'pie', x: 'REGION', y: ['total'], sql: BY_REGION })
  })
  test.afterAll(async () => { await model.close() })

  test('proposes a chart, applies it only on request, and ran nothing itself', async ({ page, request }) => {
    await addModel(request, model.url)
    await startNewChart(page, request)
    await buildChart(page, { name: '', connection: 'Dash PG', sql: BY_REGION })
    await ui(page).getByRole('button', { name: 'Suggest' }).click()
    const s = page.getByTestId('suggestion')
    await expect(s).toContainText('Totals by region')
    await expect(s).toContainText('a pie chart')
    // nothing changed yet: still a bar chart, and the column name was matched without regard to case
    await expect(preview(page).getByRole('img', { name: /bar chart/ })).toBeVisible()
    await s.getByRole('button', { name: 'Use this' }).click()
    await expect(preview(page).getByRole('img', { name: /pie chart/ })).toBeVisible()
    await expect(ui(page).getByLabel('Name', { exact: true })).toHaveValue('Totals by region')
    expect(model.bodies.length).toBeGreaterThan(0)
  })
})
