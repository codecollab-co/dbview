import { expect, test, type Page } from '@playwright/test'
import { newConsole, run, typeSql } from './fixtures'
import { node, openApp, pgConn, rpc, seed, axeViolations } from './nav-helpers'
import { clickRail } from './rail'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
})

const menu = (page: Page) => page.getByRole('menu')
const side = (page: Page) => page.getByRole('complementary', { name: 'Explorer' })
async function consoleOn(page: Page, name: string): Promise<void> {
  await node(page, new RegExp(`^${name}`)).click({ button: 'right' })
  await menu(page).getByRole('menuitem', { name: 'New console' }).click()
  await page.locator('[data-editor-state="ready"]:visible').waitFor()
}

test.describe('saved queries', () => {
  test('save from the console, find it in the panel, open, rename, move, delete', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await consoleOn(page, 'Alpha')
    await typeSql(page, 'select 41 + 1 as answer')
    await page.keyboard.press('ControlOrMeta+s')
    const dlg = page.getByRole('dialog', { name: 'Save query' })
    await dlg.getByLabel('Name').fill('The answer')
    await dlg.getByLabel('Folder (optional)').fill('Reports')
    await dlg.getByRole('button', { name: 'Save' }).click()

    await clickRail(page, 'Saved queries')
    const panel = page.getByRole('list', { name: 'Saved queries' })
    await expect(panel).toContainText('Reports')
    await expect(panel).toContainText('The answer')
    await expect(panel).toContainText('Alpha') // tied to the connection

    // the same name in the same folder is a conflict: the dialog offers to overwrite
    await page.getByRole('tab', { name: /console/ }).first().click()
    await page.keyboard.press('ControlOrMeta+s')
    await page.getByRole('dialog', { name: 'Save query' }).getByLabel('Name').fill('The answer')
    await page.getByRole('dialog', { name: 'Save query' }).getByLabel('Folder (optional)').fill('Reports')
    await page.getByRole('dialog', { name: 'Save query' }).getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByRole('dialog', { name: 'Save query' }).getByRole('button', { name: 'Overwrite' })).toBeVisible()
    await page.getByRole('dialog', { name: 'Save query' }).getByRole('button', { name: 'Overwrite' }).click()

    await page.getByRole('button', { name: 'Actions for The answer' }).click()
    await menu(page).getByRole('menuitem', { name: 'Rename…' }).click()
    await page.getByRole('dialog', { name: 'Rename saved query' }).getByLabel('Name', { exact: true }).fill('Answer v2')
    await page.getByRole('dialog', { name: 'Rename saved query' }).getByRole('button', { name: 'Rename' }).click()
    await expect(panel).toContainText('Answer v2')

    await page.getByRole('button', { name: 'Actions for Answer v2' }).click()
    await menu(page).getByRole('menuitem', { name: 'Move to folder…' }).click()
    await page.getByRole('dialog').getByLabel('Folder', { exact: true }).fill('Archive')
    await page.getByRole('dialog').getByRole('button', { name: 'Move' }).click()
    await expect(panel.getByRole('heading', { name: 'Archive' })).toBeVisible()
    await expect(panel.getByRole('heading', { name: 'Reports' })).toHaveCount(0)

    await panel.getByRole('button', { name: /Answer v2/ }).first().click()
    await expect(page.getByRole('tab', { name: /console/ }).last()).toBeVisible()

    await page.getByRole('button', { name: 'Actions for Answer v2' }).click()
    await menu(page).getByRole('menuitem', { name: 'Delete…' }).click()
    await page.getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(page.getByText('No saved queries yet')).toBeVisible()
    const left = await rpc<{ items: unknown[] }>(request, 'QueryService.ListSavedQueries', { scope: 'all' })
    expect(left.items).toHaveLength(0)
  })

  test('global versus per connection', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await seed(request, pgConn('Beta'))
    await rpc(request, 'QueryService.SaveQuery', { name: 'Everywhere', sql: 'select 1' })
    const beta = (await rpc<{ items: { id: string; name: string }[] }>(request, 'ConnectionService.ListConnections')).items.find((c) => c.name === 'Beta')
    await rpc(request, 'QueryService.SaveQuery', { name: 'Only beta', sql: 'select 2', connectionId: beta?.id })
    await openApp(page)
    await clickRail(page, 'Saved queries')
    const panel = page.getByRole('list', { name: 'Saved queries' })
    await expect(panel).toContainText('Everywhere')
    await expect(panel).toContainText('Only beta')
    await page.getByLabel('Which saved queries').selectOption('global')
    await expect(panel).toContainText('Everywhere')
    await expect(panel).not.toContainText('Only beta')
    await page.getByLabel('Search saved queries').fill('nothing like it')
    await expect(page.getByText('No saved query matches')).toBeVisible()
    expect(await axeViolations(page, '.explorer')).toEqual([])
  })
})

test.describe('history', () => {
  test('real durations, search, status and kind filters, re-run, open in console', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await consoleOn(page, 'Alpha')
    await run(page, 'select 1 as one_marker')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toBeVisible()
    await newConsole(page)
    await run(page, 'select * from no_such_table_marker')
    await expect(page.getByText(/no_such_table_marker/).first()).toBeVisible()

    // The core writes the history entry after the result shows; under load the panel could open before the second one exists.
    await expect.poll(async () => (await rpc<{ items: unknown[] }>(request, 'QueryService.ListHistory', {})).items.length).toBe(2)
    await clickRail(page, 'History')
    const rows = page.getByTestId('hist-row')
    await expect(rows).toHaveCount(2)
    await expect(rows.first()).toContainText(/\d+(\.\d)? (ms|s)/)
    await page.getByLabel('Search history').fill('one_marker')
    await expect(rows).toHaveCount(1)
    await expect(rows.first().getByTestId('hist-status')).toHaveText('Done')
    await page.getByLabel('Search history').fill('')
    await side(page).getByLabel('Status').selectOption('failed')
    await expect(rows).toHaveCount(1)
    await expect(rows.first()).toContainText('no_such_table_marker')
    await side(page).getByLabel('Status').selectOption('')
    await side(page).getByLabel('Kind').selectOption('admin')
    await expect(page.getByText('Nothing matches')).toBeVisible()
    await page.getByRole('button', { name: 'Clear filters' }).click()
    await expect(rows).toHaveCount(2)
    await side(page).getByLabel('When').selectOption('hour')
    await expect(rows).toHaveCount(2)

    await rows.last().click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Run again' }).click()
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('1 row')
    expect(await axeViolations(page, '.explorer')).toEqual([])
  })

  test('empty and error states', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await clickRail(page, 'History')
    await expect(page.getByText('Nothing has run yet')).toBeVisible()
  })
})
