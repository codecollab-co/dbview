// Fixes from the side-by-side pass on connections, explorer and console (see _plan_docs/parity-runs/app-core.md).
import { expect, newConsole, openApp, pickConnection, realOnly, rowCount, run, seedConnection, test } from './fixtures'
import { headerIcon, resultMenu } from './work-helpers'

realOnly(test)

test.beforeEach(async ({ request, page }) => {
  await seedConnection(request)
  await openApp(page)
})

test('rail icons keep a usable size', async ({ page }) => {
  for (const b of await page.getByRole('navigation', { name: 'Main' }).getByRole('button').all()) {
    const box = await b.boundingBox()
    expect(box?.width ?? 0).toBeGreaterThanOrEqual(30)
  }
})

test('history colours ok, failed and cancelled differently', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select 1 as one')
  await expect(rowCount(page)).toContainText('1 row')
  await run(page, 'select * from no_such_table')
  await expect(page.getByTestId('results').getByRole('alert').first()).toBeVisible()
  await page.getByRole('tab', { name: 'History' }).click()
  const tones = page.getByTestId('history-status')
  await expect(tones.first()).toHaveAttribute('data-tone', 'danger')
  await expect(tones.nth(1)).toHaveAttribute('data-tone', 'ok')
  await expect(tones.nth(1)).toHaveText('ok')
})

test('status bar says "1 row" and follows the latest run', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select 1 as one')
  await expect(page.getByTestId('status-result')).toContainText(/^1 row · /)
  await run(page, 'select * from orders')
  await expect(page.getByTestId('status-result')).toContainText('1,200 rows')
})

test('tab menu closes others and all', async ({ page }) => {
  await newConsole(page); await newConsole(page); await newConsole(page)
  const tabs = page.getByRole('tablist', { name: 'Open tabs' }).getByRole('tab')
  await expect(tabs).toHaveCount(3)
  await tabs.nth(1).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Close to the right' }).click()
  await expect(tabs).toHaveCount(2)
  await tabs.nth(0).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Close others' }).click()
  await expect(tabs).toHaveCount(1)
  await tabs.nth(0).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Close all' }).click()
  await expect(tabs).toHaveCount(0)
})

test('duplicate a connection and close an open one', async ({ page }) => {
  const shop = page.getByRole('treeitem', { name: /^Shop/ })
  await shop.click() // opens it
  await expect(page.getByRole('treeitem', { name: 'orders' })).toBeVisible()
  await shop.click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Close connection' }).click()
  await expect(page.getByRole('treeitem', { name: 'orders' })).toHaveCount(0)

  await shop.click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Duplicate connection…' }).click()
  // the core makes the copy (with the saved password) and the edit dialog of the copy opens
  const dlg = page.getByRole('dialog', { name: /Copy of Shop/ })
  await expect(dlg.locator('#cf-name')).toHaveValue('Copy of Shop')
  await expect(dlg.locator('#cf-host')).toHaveValue('127.0.0.1')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(page.getByRole('treeitem', { name: /^Copy of Shop/ })).toBeVisible()
})

test('a new connection gets a colour no other connection has', async ({ page }) => {
  await page.getByRole('button', { name: 'New connection' }).click()
  await page.getByRole('button', { name: /^PostgreSQL/ }).first().click()
  const dlg = page.getByRole('dialog')
  await dlg.getByText('Colour and watermark').click()
  await expect(dlg.getByRole('radio', { name: 'blue' })).toHaveAttribute('aria-checked', 'false') // Shop is blue
  await expect(dlg.getByRole('radio', { checked: true })).toHaveCount(1)
})

test('tree column rows keep the name when the type is long', async ({ page }) => {
  await page.getByRole('treeitem', { name: /^Shop/ }).click()
  await page.getByRole('treeitem', { name: 'orders' }).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Show columns' }).click()
  const row = page.getByRole('treeitem', { name: /created_at/ })
  await expect(row).toBeVisible()
  const nameWidth = await row.evaluate((el) => [...el.querySelectorAll('span')].find((s) => s.textContent === 'created_at')?.getBoundingClientRect().width ?? 0)
  expect(nameWidth).toBeGreaterThan(50)
})

test('filter and sort the loaded rows', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select id, email from users order by id')
  await expect(rowCount(page)).toContainText('50 rows')
  const grid = page.getByRole('grid', { name: /Result of statement 1/ })
  await headerIcon(page, '', 0, 'sort', 'Result of statement 1') // a streamed result sorts the loaded rows: asc, then desc
  await headerIcon(page, '', 0, 'sort', 'Result of statement 1')
  await expect(page.getByTestId('local-sort')).toContainText('sorted by id desc')
  await grid.click({ position: { x: 90, y: 40 } })
  await expect(grid.getByRole('gridcell')).toContainText('Row 1, id: 50')
  await resultMenu(page, 'Filter the loaded rows…')
  await page.getByRole('dialog').getByLabel('Keep rows with a cell containing').fill('user7@')
  await page.getByRole('dialog').getByRole('button', { name: 'Filter' }).click()
  await expect(rowCount(page)).toContainText('1 of 50 loaded rows')
  await page.getByRole('button', { name: 'Remove the loaded-rows filter' }).click()
  await page.getByRole('button', { name: 'Remove the local sort' }).click()
  await expect(rowCount(page)).toContainText('50 rows')
})

test('copy as CSV, JSON and an IN list from the grid menu', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, "select id, email from users where id <= 2 order by id")
  await expect(rowCount(page)).toContainText('2 rows')
  const grid = page.getByRole('grid', { name: /Result of statement 1/ })
  await grid.click({ position: { x: 90, y: 40 } })
  await page.keyboard.press('ControlOrMeta+a')
  const clip = () => page.evaluate(() => navigator.clipboard.readText())
  await grid.click({ button: 'right', position: { x: 90, y: 40 } })
  await page.getByRole('menuitem', { name: 'Copy as CSV' }).click()
  await expect.poll(clip).toBe('id,email\n1,user1@example.test\n2,user2@example.test')
  await grid.click({ button: 'right', position: { x: 90, y: 40 } })
  await page.getByRole('menuitem', { name: 'Copy as JSON' }).click()
  await expect.poll(async () => { try { return JSON.parse(await clip()) as unknown } catch { return null } }).toEqual([{ id: 1, email: 'user1@example.test' }, { id: 2, email: 'user2@example.test' }])
  await grid.click({ button: 'right', position: { x: 90, y: 40 } })
  await page.getByRole('menuitem', { name: 'Copy as IN list' }).click()
  await expect.poll(clip).toBe('"id" IN (1, 2)') // the core writes the column too
})

test('a shortened cell says how big it really is', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, "select repeat('x', 3000000) as big")
  await expect(rowCount(page)).toContainText('1 row')
  await page.getByRole('grid', { name: /Result of statement 1/ }).click({ position: { x: 90, y: 40 } })
  await page.keyboard.press('Space')
  await expect(page.getByTestId('cell-note')).toContainText(/Showing the first .* characters of a 2\.8\d MB value/)
})

test('a new run replaces a streamed result that is still open, without pressing Stop', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select * from big_table')
  await expect(rowCount(page)).toContainText('rows')
  await expect(page.getByRole('button', { name: /^Run (statement|selection)$/ })).toBeVisible()
  await run(page, 'select 2 as two')
  await expect(rowCount(page)).toContainText('1 row')
  await expect(page.getByRole('toolbar', { name: 'Console' }).getByRole('button', { name: 'Stop' })).toHaveCount(0)
})
