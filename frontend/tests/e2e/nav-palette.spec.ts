import { expect, test, type Page } from '@playwright/test'
import { node, openApp, pgConn, rpc, seed, axeViolations } from './nav-helpers'
import { clickRail } from './rail'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
})

const palette = (page: Page) => page.getByRole('dialog').locator('.palette-input')

test.describe('command palette and status bar', () => {
  test('opens with the shortcut, lists commands with their keys, runs one', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await page.keyboard.press('ControlOrMeta+k')
    await expect(palette(page)).toBeFocused()
    const list = page.getByRole('listbox', { name: 'Results' })
    await expect(list.getByRole('option', { name: /New console/ }).first()).toContainText(/T/)
    await palette(page).fill('settings')
    await expect(list.getByRole('option', { name: /Open settings/ })).toBeVisible()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible()
  })

  test('searches objects on the server: tables and columns, and opens one', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await node(page, /^Alpha/).click() // opening the connection makes it searchable
    await expect(node(page, 'w4_nav')).toBeVisible()
    await page.keyboard.press('ControlOrMeta+k')
    await palette(page).fill('customer')
    const list = page.getByRole('listbox', { name: 'Results' })
    await expect(list.getByRole('option', { name: /customers/ }).first()).toBeVisible()
    await expect(list.getByRole('option', { name: /^orders\.customer_id/ })).toBeVisible() // a column match
    expect(await axeViolations(page, 'dialog')).toEqual([])
    await palette(page).fill('@customers')
    await expect(list.getByRole('option', { name: /^customers / }).first()).toBeVisible()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('tab', { name: /customers/ }).first()).toBeVisible()
    // opened items come back as recent items
    await page.keyboard.press('ControlOrMeta+k')
    await expect(page.getByRole('listbox', { name: 'Results' }).getByRole('option', { name: /customers/ }).first()).toBeVisible()
  })

  test('a saved query can be found and opened by name', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await rpc(request, 'QueryService.SaveQuery', { name: 'Monthly revenue', sql: 'select 7 as seven' })
    await openApp(page)
    await page.keyboard.press('ControlOrMeta+k')
    await palette(page).fill('/revenue')
    await page.keyboard.press('Enter')
    await expect(page.getByRole('tab', { name: /console/ })).toBeVisible()
  })

  test('a nothing-found state', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await page.keyboard.press('ControlOrMeta+k')
    await palette(page).fill('>zzzzzz')
    await expect(page.getByText(/Nothing matches/)).toBeVisible()
  })

  test('the status bar shows connection, environment, mode, tunnel dot and the tasks slot', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'), { environment: 'prod', mode: 'read-only' })
    await openApp(page)
    await node(page, /^Alpha/).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'New console' }).click()
    const bar = page.getByRole('contentinfo', { name: 'Status' })
    await expect(bar).toContainText('Alpha')
    await expect(bar).toContainText('Production')
    await expect(bar).toContainText('read-only')
    await expect(bar.getByTestId('task-strip')).toBeVisible()
  })

  test('the rail: explorer, saved queries and history switch the left panel', async ({ page }) => {
    await openApp(page)
    await clickRail(page, 'Saved queries')
    await expect(page.getByRole('heading', { name: 'Saved queries' })).toBeVisible()
    await clickRail(page, 'History')
    await expect(page.getByRole('heading', { name: 'History' })).toBeVisible()
    await page.getByRole('button', { name: 'Explorer' }).first().click()
    await expect(page.getByRole('heading', { name: 'Explorer' })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+b')
    await expect(page.getByRole('heading', { name: 'Explorer' })).toHaveCount(0)
  })
})
