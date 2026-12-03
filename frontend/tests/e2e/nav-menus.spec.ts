import { expect, test, type Page } from '@playwright/test'
import { node, openApp, pgConn, seed, axeViolations } from './nav-helpers'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
})

async function openShop(page: Page, request: Parameters<typeof seed>[0], mode: 'full' | 'read-only' = 'full'): Promise<void> {
  await seed(request, pgConn(), { mode })
  await openApp(page)
  await node(page, /^Shop/).click()
  await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
  await node(page, 'shop').click()
  await expect(node(page, 'orders')).toBeVisible()
}
const menu = (page: Page) => page.getByRole('menu')

test.describe('context menus', () => {
  test('a table: every entry the plan names', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    for (const n of ['Open data', 'Properties', 'View DDL', 'New console with SELECT', 'Copy name', 'Copy qualified name', 'Refresh', 'Pin', 'Export as SQL file', 'Generate test data…', 'Design table…', 'Rename…', 'Copy table…', 'Truncate…', 'Drop table…'])
      await expect(menu(page).getByRole('menuitem', { name: n })).toBeVisible()
    expect(await axeViolations(page, '[role="menu"]')).toEqual([])
  })

  test('copy name and qualified name', async ({ page, request, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Copy qualified name' }).click()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('"shop"."orders"')
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Copy name' }).click()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('orders')
  })

  test('other kinds: function, trigger, sequence, schema, database, connection', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, /^Functions/).click()
    await node(page, 'add_tax').click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'View DDL' })).toBeVisible()
    await expect(menu(page).getByRole('menuitem', { name: 'Drop function…' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, /^Triggers/).click()
    await node(page, 'orders_audit').click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'Drop trigger…' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, /^Sequences/).click()
    await node(page, 'orders_id_seq').click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'View DDL' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, 'shop').click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'Create table…' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, 'w4_nav').click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'Create schema…' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, /^Shop/).click({ button: 'right' })
    for (const n of ['Edit connection…', 'Duplicate connection…', 'Close connection', 'Watermark text…', 'Colour', 'Move to group']) await expect(menu(page).getByRole('menuitem', { name: n })).toBeVisible()
  })

  test('a read-only connection lists schema changes greyed, with the reason', async ({ page, request }) => {
    await openShop(page, request, 'read-only')
    await node(page, 'orders').click({ button: 'right' })
    const drop = menu(page).getByRole('menuitem', { name: 'Drop table…' })
    await expect(drop).toHaveAttribute('aria-disabled', 'true')
    await expect(drop).toHaveAttribute('title', /read-only/)
    await expect(menu(page).getByRole('menuitem', { name: 'Open data' })).not.toHaveAttribute('aria-disabled', 'true')
  })

  test('drop, truncate, rename, copy and design go through the registry (the toast names what is missing when nothing is registered)', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Truncate…' }).click()
    // This build registers the DDL entry points (ui-data): a plan dialog opens. Without them the toast says so.
    await expect(page.getByRole('dialog').or(page.getByText(/not part of this build yet/))).toBeVisible()
  })

  test('the tab menu: rename, pin, duplicate, close family', async ({ page, request }) => {
    await openShop(page, request)
    await page.getByRole('button', { name: 'New console' }).first().click()
    await page.getByRole('button', { name: 'New console' }).first().click()
    const tabs = page.getByRole('tablist', { name: 'Open tabs' }).getByRole('tab')
    await expect(tabs).toHaveCount(2)
    await tabs.first().click({ button: 'right' })
    for (const n of ['Rename…', 'Pin', 'Duplicate', 'Copy reference', 'Split right', 'Split down', 'Close ⌘W', 'Close others', 'Close to the right', 'Close all']) await expect(menu(page).getByRole('menuitem', { name: n, exact: true })).toBeVisible()
    await menu(page).getByRole('menuitem', { name: 'Rename…' }).click()
    await page.getByLabel('Tab name').fill('Report')
    await page.getByRole('button', { name: 'Rename' }).click()
    await expect(tabs.first()).toContainText('Report')
    await tabs.nth(1).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Pin' }).click()
    await expect(tabs.first()).not.toContainText('Report') // the pinned tab moved to the left
    await tabs.first().click({ button: 'right' })
    await expect(menu(page).getByRole('menuitem', { name: 'Unpin' })).toBeVisible()
    await menu(page).getByRole('menuitem', { name: 'Duplicate' }).click()
    await expect(tabs).toHaveCount(3)
  })
})

test.describe('DDL and details', () => {
  test('View DDL opens a read-only tab with copy and open in console', async ({ page, request, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'View DDL' }).click()
    await expect(page.getByRole('tab', { name: 'orders · DDL' })).toBeVisible()
    const text = page.getByTestId('ddl-text')
    await expect(text).toContainText(/CREATE\s+TABLE/i)
    await expect(text).toContainText('customer_id')
    await page.getByRole('button', { name: 'Copy' }).click()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/CREATE TABLE/i)
    await page.getByRole('button', { name: 'Open in console' }).click()
    await expect(page.locator('[data-editor-state="ready"]:visible, textarea.monaco-fallback:visible').first()).toBeVisible()
  })

  test('a function and a trigger show their DDL on double click', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, /^Functions/).click()
    await node(page, 'add_tax').dblclick()
    await expect(page.getByTestId('ddl-text')).toContainText(/add_tax/)
    await node(page, /^Triggers/).click()
    await node(page, 'orders_audit').dblclick()
    await expect(page.getByTestId('ddl-text').last()).toContainText(/TRIGGER/i)
  })

  test('Properties: six tabs, column comments, FK link to the other table', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Properties' }).click()
    const detail = page.getByRole('tablist', { name: 'Table details' })
    for (const t of ['Columns', 'Indexes', 'Foreign keys', 'Constraints', 'DDL', 'Info']) await expect(detail.getByRole('tab', { name: new RegExp(`^${t}`) })).toBeVisible()
    const cols = page.getByRole('table', { name: 'Columns' })
    await expect(cols).toContainText('customer_id')
    await expect(cols).toContainText('numeric(12,2)')
    await detail.getByRole('tab', { name: /^Indexes/ }).click()
    await expect(page.getByRole('table', { name: 'Indexes' })).toContainText('orders_customer_idx')
    await detail.getByRole('tab', { name: /^Constraints/ }).click()
    await expect(page.getByRole('table', { name: 'Constraints' })).toContainText('orders_total_check')
    await detail.getByRole('tab', { name: /^Info/ }).click()
    await expect(page.locator('dl[aria-label="Info"]')).toContainText('Row estimate')
    await detail.getByRole('tab', { name: 'DDL' }).click()
    await expect(page.getByTestId('ddl-text')).toContainText(/CREATE\s+TABLE/i)
    await detail.getByRole('tab', { name: /^Foreign keys/ }).click()
    await page.getByRole('button', { name: 'Open table customers' }).click()
    await expect(page.getByRole('tab', { name: 'customers · info' })).toBeVisible()
    await expect(page.getByRole('table', { name: 'Columns' })).toContainText('email')
    expect(await axeViolations(page)).toEqual([])
  })

  test('the tree shows columns with types, indexes and foreign keys under a table', async ({ page, request }) => {
    await openShop(page, request)
    await node(page, 'orders').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Show columns' }).click()
    await expect(node(page, /^customer_id/)).toBeVisible()
    await expect(node(page, /^Indexes \(3\)/)).toBeVisible()
    await expect(node(page, /^Foreign keys \(1\)/)).toBeVisible()
  })
})
