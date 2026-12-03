// Screenshots of the navigation screens in both themes (headless). They go to test-results/nav-shots/ and are read by eye;
// nothing is compared. Run alone: pnpm exec playwright test -c playwright.nav.config.ts nav-shots
import { expect, test, type Page } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { node, openApp, pgConn, rpc, seed, axeViolations } from './nav-helpers'
import { clickRail } from './rail'

const OUT = 'test-results-nav/shots'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
  mkdirSync(OUT, { recursive: true })
})

for (const theme of ['light', 'dark'] as const) {
  test(`screens in the ${theme} theme`, async ({ page, request }) => {
    await page.emulateMedia({ colorScheme: theme })
    await rpc(request, 'SettingsService.Update', { patch: { theme } })
    const alpha = await seed(request, pgConn('Shop DB'), { environment: 'prod', color: 'red' })
    await seed(request, pgConn('Reporting'), { color: 'teal' })
    await rpc(request, 'ConnectionService.SaveGroup', { name: 'Client work', color: 'green' })
    await rpc(request, 'QueryService.SaveQuery', { name: 'Top customers', folder: 'Reports', sql: 'select * from shop.customers order by id desc limit 10', connectionId: alpha })
    await rpc(request, 'QueryService.SaveQuery', { name: 'Row counts', sql: 'select count(*) from shop.orders' })
    await openApp(page)
    const shot = async (name: string) => { await page.screenshot({ path: `${OUT}/${theme}-${name}.png` }); expect(await axeViolations(page)).toEqual([]) }

    await node(page, /^Shop DB/).click()
    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    await node(page, 'shop').click()
    await node(page, 'orders').click()
    await node(page, /^Functions/).click()
    await expect(node(page, 'add_tax')).toBeVisible()
    await shot('tree')

    await node(page, 'orders').click({ button: 'right' })
    await expect(page.getByRole('menu')).toBeVisible()
    await shot('tree-menu')
    await page.keyboard.press('Escape')

    await node(page, 'orders').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Properties' }).click()
    await expect(page.getByRole('table', { name: 'Columns' })).toBeVisible()
    await shot('detail-columns')
    await page.getByRole('tab', { name: /^Foreign keys/ }).click()
    await shot('detail-fk')
    await page.getByRole('tab', { name: 'DDL' }).click()
    await expect(page.getByTestId('ddl-text')).toContainText(/CREATE/i)
    await shot('detail-ddl')

    await clickRail(page, 'Saved queries')
    await expect(page.getByRole('list', { name: 'Saved queries' })).toContainText('Top customers')
    await shot('saved')
    await clickRail(page, 'History')
    await shot('history-empty')
    await page.getByRole('button', { name: 'Explorer' }).first().click()

    await page.keyboard.press('ControlOrMeta+k')
    await page.getByRole('dialog').locator('.palette-input').fill('customer')
    await expect(page.getByRole('listbox', { name: 'Results' }).getByRole('option').first()).toBeVisible()
    await shot('palette')
    await page.keyboard.press('Escape')

    for (const tab of ['Appearance', 'Editor', 'Shortcuts', 'Data', 'About']) {
      await page.getByRole('button', { name: 'Settings' }).click()
      await page.getByRole('dialog', { name: 'Settings' }).getByRole('tab', { name: tab }).click()
      await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible()
      await page.waitForTimeout(250)
      await shot(`settings-${tab.toLowerCase()}`)
      await page.keyboard.press('Escape')
    }

    await page.getByRole('button', { name: 'New group' }).click()
    await page.getByLabel('Group name').fill('Work')
    await page.getByRole('button', { name: 'Create' }).click()
    await node(page, /^Reporting/).dragTo(node(page, /^Work/))
    await page.getByRole('button', { name: 'New connection' }).first().click()
    await page.getByRole('button', { name: /^PostgreSQL/ }).click()
    await shot('connection-dialog')
    await page.getByRole('dialog').getByText('SSH tunnel and cloud tunnels', { exact: true }).click()
    await shot('connection-tunnel')
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'New console' }).first().click()
    await page.getByRole('contentinfo', { name: 'Status' }).waitFor()
    await shot('console-status')
    await assertNoStripes(page)
  })
}

/** No coloured side stripe on a row or card (design rule): a border-left or border-right wider than 1px in an accent colour. */
async function assertNoStripes(page: Page): Promise<void> {
  const bad = await page.evaluate(() => [...document.querySelectorAll('.tree-row, .saved-row, .hist-row, .menu button')].filter((el) => {
    const s = getComputedStyle(el)
    return parseFloat(s.borderLeftWidth) > 1 || parseFloat(s.borderRightWidth) > 1
  }).length)
  expect(bad).toBe(0)
}
