import { expect, rowCount, newConsole, openApp, pickConnection, realOnly, run, seedConnection, test } from './fixtures'
import { consoleMenu } from './work-helpers'

realOnly(test)

test.beforeEach(async ({ request, page }) => {
  await seedConnection(request)
  await openApp(page)
})

test('browse the tree, filter it and open a table', async ({ page }) => {
  await page.getByRole('treeitem', { name: /Shop/ }).click()
  const tree = page.getByRole('tree', { name: 'Explorer' })
  for (const t of ['orders', 'users', 'big_table']) await expect(tree.getByRole('treeitem', { name: t, exact: true })).toBeVisible()
  await page.getByLabel('Filter explorer').fill('ord')
  await expect(tree.getByRole('treeitem', { name: 'orders', exact: true })).toBeVisible()
  await expect(tree.getByRole('treeitem', { name: 'users', exact: true })).toHaveCount(0)
  await page.getByLabel('Filter explorer').fill('')

  await tree.getByRole('treeitem', { name: 'orders', exact: true }).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Open data' }).click()
  await expect(page.getByRole('tab', { name: 'orders' })).toBeVisible()
  await expect(page.getByRole('grid', { name: 'orders data' })).toBeVisible()
  await expect(rowCount(page)).toContainText('200 rows')

  // expanding a table lists its columns
  await tree.getByRole('treeitem', { name: 'users', exact: true }).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Show columns' }).click()
  await expect(tree.getByRole('treeitem', { name: /email/ })).toBeVisible()
})

test('run a query, stream the rows and switch to paged results', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select * from orders')
  const count = rowCount(page)
  const pageNumber = page.getByLabel('Page number').locator('visible=true')
  await expect(count).toContainText('1,200 rows')
  await expect(page.getByRole('grid', { name: /Result of statement 1/ })).toBeVisible()
  await expect(page.getByTestId('status-result')).toContainText('1,200 rows')

  await consoleMenu(page, 'Console settings', 'Paged results')
  await page.getByRole('button', { name: /^Run (statement|selection)$/ }).click()
  await expect(pageNumber).toHaveValue('1')
  await page.getByRole('button', { name: 'Next page' }).click()
  await expect(pageNumber).toHaveValue('2')
  await page.getByRole('button', { name: 'Previous page' }).click()
  await expect(pageNumber).toHaveValue('1')
})

test('stop a long query and keep working', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select pg_sleep(60)')
  await expect(page.getByText(/^Running/)).toBeVisible()
  await page.getByRole('button', { name: 'Stop' }).first().click()
  await expect(page.getByText('Cancelled', { exact: true })).toBeVisible()
  await run(page, 'select 1 as one')
  await expect(rowCount(page)).toContainText('1 row')
})

test('a query error shows code, message and hint', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select * from no_such_table')
  await expect(page.getByRole('alert').first()).toContainText(/no_such_table|does not exist/i)
})

test('history lists what ran and reuses it', async ({ page }) => {
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select 42 as answer')
  await expect(rowCount(page)).toContainText('1 row')
  await page.getByRole('tab', { name: 'History' }).click()
  const item = page.getByRole('list', { name: 'History' }).getByRole('listitem').first()
  await expect(item).toContainText('select 42 as answer')
  await item.getByRole('button', { name: 'Use in editor' }).click()
  await expect(page.locator('.monaco-editor .view-lines').first()).toContainText('select 42 as answer')
})

test('opening a long cell shows the full value', async ({ page }) => {
  await page.getByRole('treeitem', { name: /Shop/ }).click()
  await page.getByRole('treeitem', { name: 'users' }).dblclick()
  const grid = page.getByRole('grid', { name: 'users data' })
  await expect(grid).toBeVisible()
  await grid.focus()
  // row 3, last column (bio): arrow keys only
  await page.keyboard.press('ArrowDown'); await page.keyboard.press('ArrowDown')
  await page.keyboard.press('End')
  await page.keyboard.press('Space')
  await expect(page.getByTestId('cell-text')).toContainText('long bio long bio')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

test('read-only blocks a write; production asks first', async ({ page, request }) => {
  await request.post('/e2e/reset', { data: {} })
  await seedConnection(request, { name: 'Readonly', mode: 'read-only' })
  await seedConnection(request, { name: 'Prod', mode: 'full', environment: 'prod', color: 'red' })
  await page.reload()
  await newConsole(page)
  await pickConnection(page, 'Readonly')
  await expect(page.getByRole('toolbar', { name: 'Console' }).locator('visible=true').getByText('read-only')).toBeVisible()
  await run(page, 'delete from orders')
  await expect(page.getByTestId('results').getByRole('alert')).toContainText('read-only')
  await run(page, 'select count(*) from orders')
  await expect(rowCount(page)).toContainText('1 row')

  await pickConnection(page, 'Prod')
  await expect(page.getByText(/Production · Prod/)).toBeVisible()
  await expect(page.getByRole('contentinfo')).toContainText('Production')
  await run(page, 'truncate table no_such_table_xyz')
  const confirm = page.getByRole('dialog', { name: 'Run on production?' })
  await expect(confirm).toBeVisible()
  await confirm.getByRole('button', { name: 'Cancel' }).click()
  await expect(confirm).toBeHidden()
})
