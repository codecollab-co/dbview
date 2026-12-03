import { expect, test } from '@playwright/test'
import { newConsole, pickConnection, run } from './fixtures'
import { openApp, seed } from './dash-helpers'

// "Chart" in the results toolbar turns the statement into a chart on the demo database (read-only: charts only ever read).
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

test('creates a chart from a result, saves it, and it runs on the read-only demo database', async ({ page, request }) => {
  await seed(request, 'Demo', 'demo', 'read-only')
  await openApp(page)
  await newConsole(page)
  await pickConnection(page, 'Demo')
  await run(page, 'SELECT status::text AS status, count(*) AS orders, sum(total) AS revenue FROM shop.orders GROUP BY status ORDER BY status')
  await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('6')
  await page.getByRole('toolbar', { name: 'Result tools' }).getByRole('button', { name: 'Chart' }).click()

  const b = page.getByTestId('builder')
  await expect(b).toBeVisible()
  await expect(b.getByLabel('Connection')).toHaveValue(/.+/)
  await expect(b.getByLabel(/^SQL/)).toHaveValue(/FROM shop\.orders GROUP BY status/)
  await b.getByLabel('Name', { exact: true }).fill('Orders by status')
  await b.getByRole('button', { name: 'Run' }).click()
  await expect(b.getByLabel('Preview').getByRole('img', { name: /bar chart, 6 categories/ })).toBeVisible()
  await b.getByRole('group', { name: 'Chart type' }).getByRole('button', { name: 'Donut', exact: true }).click()
  await b.getByLabel('Slice label').selectOption('status')
  await b.getByLabel('Slice size').selectOption('orders')
  await expect(b.getByLabel('Preview').getByRole('img', { name: /donut chart/ })).toBeVisible()
  await b.getByRole('button', { name: 'Save chart' }).click()
  await expect(page.getByRole('region', { name: 'Charts' })).toContainText('Orders by status')

  // a write is refused here even though this is the demo database: a chart only reads
  await page.getByRole('button', { name: 'Orders by status', exact: true }).click()
  await b.getByLabel(/^SQL/).fill("UPDATE shop.orders SET notes = 'x'")
  await b.getByRole('button', { name: 'Run' }).click()
  await expect(b.getByLabel('Preview').getByRole('alert')).toBeVisible()
})
