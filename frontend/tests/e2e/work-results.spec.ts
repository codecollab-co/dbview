import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { dropDb, ENGINE_LIST, ENGINES, ensureDb, footer, grid, gotoCell, headerIcon, openApp, openTable, resultMenu, seed, seedBig, seedTables, toolbar, visibleText } from './work-helpers'

test.describe.configure({ mode: 'serial' })
test.afterAll(() => { for (const e of ENGINE_LIST) dropDb(e) })

const pageBox = (page: Page) => toolbar(page).locator('visible=true').getByLabel('Page number')
const total = (page: Page) => page.getByTestId('count-total').locator('visible=true')
const pickSize = async (page: Page, rows: string) => {
  await toolbar(page).getByRole('button', { name: 'Rows per page' }).click()
  await page.getByRole('menuitemradio', { name: `${rows} rows` }).click()
}

for (const e of ENGINE_LIST) {
  test.describe(`results on ${e.label}`, () => {
    test.beforeAll(() => { ensureDb(e); seedTables(e) })
    test.beforeEach(async ({ page, request, context }) => {
      await context.grantPermissions(['clipboard-read', 'clipboard-write'])
      await request.post('/e2e/reset', { data: {} })
      await seed(request, e, 'Work')
      await openApp(page)
      await openTable(page, 'Work', 'work_items')
    })

    test('the table tab has one toolbar row with the total, and the status line', async ({ page }) => {
      await expect(total(page)).toHaveText('Total: 300') // counted on opening, no button
      await expect(toolbar(page).getByRole('button', { name: 'Refresh' })).toHaveCount(1)
      await expect(page.getByRole('toolbar', { name: 'Result tools' })).toHaveCount(1)
      await expect(footer(page)).toContainText('Time consumed')
      await expect(footer(page)).toContainText('success')
      await expect(page.getByTestId('row-count').locator('visible=true')).toHaveText('200 rows')
    })

    test('paging, page size, last page and a default page size', async ({ page }) => {
      await expect(pageBox(page)).toHaveValue('1')
      await pickSize(page, '50')
      await expect(page.getByTestId('page-size').locator('visible=true')).toHaveText('50')
      await expect(pageBox(page)).toHaveValue('1')
      await toolbar(page).getByRole('button', { name: 'Next page' }).click()
      await expect(pageBox(page)).toHaveValue('2')
      await toolbar(page).getByRole('button', { name: 'Last page' }).click()
      await expect(pageBox(page)).toHaveValue('6')
      await expect(toolbar(page).getByRole('button', { name: 'Next page' })).toBeDisabled()
      await pageBox(page).fill('3')
      await page.keyboard.press('Enter')
      await expect(pageBox(page)).toHaveValue('3')
      await toolbar(page).getByRole('button', { name: 'First page' }).click()
      await expect(pageBox(page)).toHaveValue('1')
      expect(await visibleText(page)).toContain('item-1')
      // "Set as default" saves the size for tables opened later
      await toolbar(page).getByRole('button', { name: 'Rows per page' }).click()
      await page.getByRole('menuitem', { name: /Set 50 as the default/ }).click()
      await expect(page.getByText(/New tables open with 50 rows a page/)).toBeVisible()
      await toolbar(page).getByRole('button', { name: 'Rows per page' }).click()
      await expect(page.getByRole('menuitem', { name: /Set 50 as the default/ })).toHaveAttribute('aria-disabled', 'true')
      await page.keyboard.press('Escape')
    })

    test('WHERE and ORDER BY run again on the server', async ({ page }) => {
      await page.getByLabel('WHERE').fill('qty = 3')
      await page.getByLabel('ORDER BY').fill('id desc')
      await page.getByRole('button', { name: 'Apply' }).click()
      await expect(page.getByTestId('row-count').locator('visible=true')).toContainText(/\b4\d rows/) // 300 rows, qty = n % 7: 43 rows
      await expect(total(page)).toHaveText('Total: 43')
      const text = await visibleText(page)
      expect(text).toContain('item-297') // the largest n with n % 7 = 3
      await page.getByRole('button', { name: 'Clear' }).first().click()
      await expect(page.getByTestId('row-count').locator('visible=true')).toContainText('200 rows')
    })

    test('the sort icon of a header re-queries the server: asc, desc, none', async ({ page }) => {
      await headerIcon(page, 'work_items', 0, 'sort')
      await expect(page.getByLabel('ORDER BY')).toHaveValue(`${e.quote('id')} asc`)
      await headerIcon(page, 'work_items', 0, 'sort')
      await expect(page.getByLabel('ORDER BY')).toHaveValue(`${e.quote('id')} desc`)
      await expect.poll(async () => (await visibleText(page)).includes('item-300')).toBe(true) // the largest id comes first
      await headerIcon(page, 'work_items', 0, 'sort')
      await expect(page.getByLabel('ORDER BY')).toHaveValue('')
      await expect.poll(async () => (await visibleText(page)).includes('item-1\t') || (await visibleText(page)).includes('item-1 ')).toBe(true)
    })

    test('the filter icon lists the values with their counts and filters on the server', async ({ page }) => {
      await headerIcon(page, 'work_items', 2, 'filter') // qty = n % 7
      const pop = page.getByRole('dialog', { name: 'Filter qty' })
      await expect(pop.getByRole('group', { name: 'Values' })).toContainText('43', { timeout: 20_000 })
      await pop.getByLabel(/^3\s/).check()
      await pop.getByLabel(/^4\s/).check()
      await pop.getByRole('button', { name: /^Apply/ }).click()
      await expect(page.getByTestId('filter-chip').first()).toContainText('qty: 3, 4')
      await expect(total(page)).toHaveText('Total: 86')
      await expect(page.getByTestId('row-count').locator('visible=true')).toHaveText('86 rows')
      // the value list of the same column still offers the other values
      await headerIcon(page, 'work_items', 2, 'filter')
      await expect(page.getByRole('dialog', { name: 'Filter qty' }).getByLabel(/^5\s/)).toBeVisible({ timeout: 20_000 })
      await page.keyboard.press('Escape')
      await page.getByRole('button', { name: 'Remove the filter on qty' }).click()
      await expect(total(page)).toHaveText('Total: 300')
    })

    test('a value list searches, offers NULL and filters on NULL', async ({ page }) => {
      await headerIcon(page, 'work_items', 3, 'filter') // note: NULL on every fifth row
      const pop = page.getByRole('dialog', { name: 'Filter note' })
      await expect(pop.getByLabel(/^NULL\s/)).toBeVisible({ timeout: 20_000 })
      await pop.getByLabel('Search the values of note').fill('note 29')
      await expect(pop.getByLabel(/^note 29\s/)).toBeVisible({ timeout: 20_000 })
      await expect(pop.getByLabel(/^NULL\s/)).toHaveCount(0) // the search ignores NULLs
      await pop.getByLabel('Search the values of note').fill('')
      await pop.getByLabel(/^NULL\s/).check({ timeout: 20_000 })
      await pop.getByRole('button', { name: /^Apply/ }).click()
      await expect(total(page)).toHaveText('Total: 60')
    })

    test('copy as CSV from a page, a cell with its whole value, selection statistics', async ({ page }) => {
      await gotoCell(page, 'work_items', 0, 0)
      await page.keyboard.press('Shift+ArrowRight')
      await page.keyboard.press('Shift+ArrowDown')
      await page.keyboard.press('Shift+ArrowDown')
      await page.keyboard.press('ContextMenu')
      // a paged result cannot be written as INSERT by the core: the item says so instead of failing
      await expect(page.getByRole('menuitem', { name: 'Copy as INSERT statements' })).toHaveAttribute('aria-disabled', 'true')
      await page.getByRole('menuitem', { name: 'Copy as CSV' }).click()
      await expect(page.getByText('Copied 3 rows as CSV')).toBeVisible()
      expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('item-3')

      await gotoCell(page, 'work_items', 0, 2) // qty of the first rows
      for (let i = 0; i < 6; i++) await page.keyboard.press('Shift+ArrowDown')
      await expect(page.getByTestId('status-selection')).toContainText(/Count 7 · Sum \d+ · Average/) // the status bar shows what the selected cells add up to
      await gotoCell(page, 'work_items', 0, 1)
      await page.keyboard.press('Space')
      // the whole value opens beside the grid, which stays in view; Esc closes it
      const panel = page.getByTestId('cell-panel')
      await expect(panel).toContainText('item-1')
      await expect(page.getByRole('dialog')).toHaveCount(0)
      await expect(grid(page, 'work_items')).toBeVisible()
      if (e.id === 'postgres') await page.screenshot({ path: 'test-results-work/work-cellpanel.png' })
      await page.keyboard.press('Escape')
      await expect(panel).toHaveCount(0)
    })

    test('copy as INSERT from a streamed result in a console', async ({ page }) => {
      await page.getByRole('button', { name: 'New console' }).first().click()
      await page.locator('[data-editor-state="ready"]:visible').waitFor()
      await page.getByLabel('Connection', { exact: true }).locator('visible=true').selectOption({ label: 'Work' })
      await page.locator('[data-editor-state="ready"]:visible .view-lines').click()
      await page.keyboard.type('select id, name from work_items order by id limit 5')
      await page.keyboard.press('Escape')
      await page.keyboard.press('ControlOrMeta+Enter')
      await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('5 rows')
      await expect(page.getByLabel('WHERE').locator('visible=true')).toHaveCount(0) // a console result has no WHERE / ORDER BY boxes
      await page.getByRole('grid', { name: /Result of statement/ }).focus()
      await page.keyboard.press('ControlOrMeta+a')
      await page.keyboard.press('ContextMenu')
      await page.getByRole('menuitem', { name: 'Copy as INSERT statements' }).click()
      await expect(page.getByText('Copied 5 rows as INSERT statements')).toBeVisible()
      const text = await page.evaluate(() => navigator.clipboard.readText())
      expect(text.toLowerCase()).toContain('insert into')
      expect(text).toContain('item-5')
    })

    test('hide a column, search, and filter the loaded rows (from the menu)', async ({ page }) => {
      await resultMenu(page, 'Column note')
      expect(await visibleText(page)).not.toContain('note 1')
      await page.getByLabel('Search result data').locator('visible=true').fill('item-7')
      await page.keyboard.press('Enter')
      await expect(page.getByTestId('find-count').locator('visible=true')).toContainText('of')
      await resultMenu(page, 'Filter the loaded rows…')
      await page.getByRole('dialog').getByLabel('Keep rows with a cell containing').fill('item-12')
      await page.getByRole('dialog').getByRole('button', { name: 'Filter' }).click()
      await expect(page.getByTestId('row-count').locator('visible=true')).toContainText('loaded row')
      await expect(page.getByTestId('local-filter')).toBeVisible()
    })

    test('row detail and refresh', async ({ page }) => {
      await gotoCell(page, 'work_items', 2, 1)
      await resultMenu(page, 'Show the row detail')
      await expect(page.getByTestId('row-detail')).toContainText('item-3')
      await toolbar(page).getByRole('button', { name: 'Refresh' }).click()
      await expect(grid(page, 'work_items')).toBeVisible()
    })

    test('Export is one menu: scope and format, the wizard says "table work_items"', async ({ page }) => {
      await toolbar(page).getByRole('button', { name: 'Export' }).click()
      await page.getByRole('menuitem', { name: 'All rows as CSV' }).click()
      const dlg = page.getByRole('dialog', { name: 'Export data' })
      await expect(dlg.getByTestId('export-source')).toContainText('Table')
      await expect(dlg.getByTestId('export-source')).toContainText('work_items')
      await expect(dlg.getByLabel('Format')).toHaveValue('csv')
      await dlg.getByRole('button', { name: 'Cancel' }).click()
      await toolbar(page).getByRole('button', { name: 'Export' }).click()
      await page.getByRole('menuitem', { name: 'This page as JSON' }).click()
      await expect(page.getByRole('dialog', { name: 'Export data' }).getByTestId('export-source')).toContainText('table work_items (page 1)')
      await expect(page.getByRole('dialog', { name: 'Export data' }).getByLabel('Format')).toHaveValue('json')
      await page.getByRole('dialog', { name: 'Export data' }).getByRole('button', { name: 'Cancel' }).click()
      // without a selection the item says why it is off
      await toolbar(page).getByRole('button', { name: 'Export' }).click()
      await expect(page.getByRole('menuitem', { name: 'Selected rows as CSV' })).toHaveAttribute('aria-disabled', 'true')
    })
  })
}

test.describe('a big table starts with an estimate and counts on a click (PostgreSQL)', () => {
  const e = ENGINES.postgres
  test('Total: N+ or ~N, the exact count on a click, then the last page', async ({ page, request }) => {
    ensureDb(e); seedTables(e); seedBig(e)
    await request.post('/e2e/reset', { data: {} })
    await seed(request, e, 'Work')
    await openApp(page)
    await openTable(page, 'Work', 'work_big')
    await expect(total(page)).toHaveText(/^Total: (~?[\d,]+|[\d,]+\+)$/)
    await expect(total(page)).not.toHaveText('Total: 25,000') // not the exact count yet
    await total(page).click()
    await expect(total(page)).toHaveText('Total: 25,000')
    await toolbar(page).getByRole('button', { name: 'Last page' }).click()
    await expect(pageBox(page)).toHaveValue('125') // 25,000 rows at 200 a page
    expect(await visibleText(page)).toContain('20070') // the first row of the last page (rows come in the order they were inserted)
  })
})

test('the result screens have no accessibility violations in both themes', async ({ page, request }) => {
  const e = ENGINE_LIST[0]
  if (!e) return
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page)
  await openTable(page, 'Work', 'work_items')
  for (const theme of ['light', 'dark'] as const) {
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
    await gotoCell(page, 'work_items', 1, 1)
    await resultMenu(page, 'Show the row detail')
    await headerIcon(page, 'work_items', 2, 'filter')
    await expect(page.getByRole('dialog', { name: 'Filter qty' }).getByRole('group', { name: 'Values' })).toContainText('43', { timeout: 20_000 })
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
    expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `${theme} result view`).toEqual([])
    await page.screenshot({ path: `test-results-work/work-results-${theme}.png` })
    await page.keyboard.press('Escape')
    await resultMenu(page, 'Hide the row detail')
  }
})
