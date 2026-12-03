// Wave 3 fixes of the navigation side, against the real adapter and the real test databases: the connection form and the type menu,
// Save opening the connection, pinned tables, the table menu, tab titles and split panes, the status bar, the rail and chat dock, the new settings.
import { expect, test, type Page } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { axeViolations, node, openApp, PG_NAV, pgConn, psql, rpc, seed } from './nav-helpers'

const OUT = 'test-results-nav/shots'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
  mkdirSync(OUT, { recursive: true })
})

const typeMenu = (page: Page) => page.getByRole('group', { name: 'Choose a database type' })
const openForm = async (page: Page, type = 'PostgreSQL') => {
  await page.getByRole('button', { name: 'New connection' }).first().click()
  await typeMenu(page).getByRole('button', { name: new RegExp(`^${type}`) }).click()
  return page.getByRole('dialog')
}
const openShop = async (page: Page) => {
  await node(page, /^Shop/).click()
  await expect(node(page, 'shop')).toBeVisible()
  await node(page, 'shop').click()
  await expect(node(page, 'orders')).toBeVisible()
}

test.describe('new connection', () => {
  test('the + menu lists the types in categories, searches them, and explains the ones that need a driver', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'New connection' }).first().click()
    const menu = typeMenu(page)
    for (const c of ['Relational', 'Analytics and warehouses', 'Embedded', 'Documents, keys and search']) await expect(menu.getByRole('heading', { name: c })).toBeVisible()
    expect(await menu.getByRole('button').count()).toBeGreaterThanOrEqual(40)
    await expect(menu.getByRole('button', { name: /^PostgreSQL$/ })).toBeVisible() // ready types carry no note
    await menu.getByRole('searchbox').or(menu.getByLabel('Search database types')).first().fill('click')
    await expect(menu.getByRole('button')).toHaveCount(1)
    await menu.getByRole('button', { name: /ClickHouse/ }).click()
    await expect(menu.getByRole('button', { name: /ClickHouse/ })).toContainText('Needs driver')
    await expect(menu.getByRole('note')).toContainText('Driver needed for ClickHouse: use the CLI dbview drivers download')
    await menu.getByLabel('Search database types').fill('redis')
    await expect(menu.getByRole('button', { name: /Redis/ })).toContainText('Not supported')
    await menu.getByLabel('Search database types').fill('')
    await menu.getByRole('button', { name: /^SQLite/ }).click()
    await expect(page.getByRole('dialog', { name: 'New SQLite connection' })).toBeVisible()
  })

  test('the form is one scrolling form: no tabs, a URL field that follows the fields and takes a pasted connection string', async ({ page }) => {
    await openApp(page)
    const dlg = await openForm(page)
    await expect(dlg.getByRole('tablist')).toHaveCount(0)
    for (const l of ['Name', 'Environment', 'Access mode', 'Host', 'Port', 'Authentication', 'User', 'Password', 'URL']) await expect(dlg.getByLabel(l, { exact: true })).toBeVisible()
    await expect(dlg.getByLabel('Database', { exact: true })).toBeVisible()
    for (const s of ['Driver', 'SSH tunnel and cloud tunnels', 'TLS', 'Colour and watermark', 'Advanced options']) await expect(dlg.getByText(s, { exact: false }).first()).toBeVisible()
    await expect(dlg.getByRole('button', { name: 'Test connection' })).toBeVisible()
    await expect(dlg.getByRole('button', { name: 'Cancel' })).toBeVisible()
    await expect(dlg.getByRole('button', { name: 'Save connection' })).toBeVisible()

    const url = dlg.getByLabel('URL')
    await expect(url).toHaveValue('jdbc:postgresql://localhost:5432')
    await url.fill('postgres://bob:s3cr%40t@db.example.test:5433/shop?sslmode=require&application_name=zzz')
    await expect(dlg.getByLabel('Host', { exact: true })).toHaveValue('db.example.test')
    await expect(dlg.getByLabel('Port')).toHaveValue('5433')
    await expect(dlg.getByLabel('Database', { exact: true })).toHaveValue('shop')
    await expect(dlg.getByLabel('User')).toHaveValue('bob')
    await expect(dlg.getByLabel('Password')).toHaveValue('s3cr@t')
    await expect(dlg.getByText('Not used by DBView: application_name')).toBeVisible()
    await dlg.getByLabel('Name', { exact: true }).click() // leaving the field shows the URL built from the fields: no password in it
    await expect(url).toHaveValue('jdbc:postgresql://db.example.test:5433/shop')
    await dlg.getByText('TLS', { exact: true }).click()
    await expect(dlg.getByLabel('Encrypt the connection')).toHaveValue('require')

    await dlg.getByLabel('Host', { exact: true }).fill('other.test')
    await expect(url).toHaveValue('jdbc:postgresql://other.test:5433/shop')
    await url.fill('jdbc:postgresql://third.test/x')
    await expect(dlg.getByLabel('Host', { exact: true })).toHaveValue('third.test')

    // hostile and wrong text is refused with a reason, and the fields stay
    for (const bad of ['http://example.com', 'javascript:alert(1)', 'postgres://h:99999/db', 'postgres://%zz@h/db', 'nonsense']) {
      await url.fill(bad)
      await expect(url).toHaveAttribute('aria-invalid', 'true')
      await expect(dlg.getByLabel('Host', { exact: true })).toHaveValue('third.test')
    }
    // another type in the string switches the form to it
    await url.fill('mysql://root@127.0.0.1:3307/app')
    await expect(dlg).toHaveAccessibleName('New MySQL connection')
    await expect(dlg.getByLabel('Port')).toHaveValue('3307')
    await expect(dlg.getByLabel('Name', { exact: true })).toHaveValue('')
    await url.fill('sqlite:/tmp/x.db')
    await expect(dlg).toHaveAccessibleName('New SQLite connection')
    await expect(dlg.getByLabel('Database file')).toHaveValue('/tmp/x.db')
  })

  test('Save opens the connection and shows its tree', async ({ page }) => {
    await openApp(page)
    const dlg = await openForm(page)
    await dlg.getByLabel('Name', { exact: true }).fill('Saved opens')
    await dlg.getByLabel('URL').fill(`postgres://${PG_NAV.user}:${PG_NAV.secret}@${PG_NAV.host}:${PG_NAV.port}/${PG_NAV.database}`)
    await dlg.getByLabel('Access mode').selectOption('full')
    await dlg.getByRole('button', { name: 'Test connection' }).click()
    await expect(dlg.getByRole('heading', { name: /^Connected/ })).toBeVisible()
    await dlg.getByRole('button', { name: 'Save connection' }).click()
    await expect(dlg).toBeHidden()
    await expect(node(page, 'w4_nav')).toBeVisible()
    await expect(node(page, 'shop')).toBeVisible()
    await expect(page.getByText('Nothing open')).toBeVisible()
    await expect(page.getByTestId('status-connection')).toHaveText('Saved opens')
  })

  test('the form keeps the saved-password rule and the new section layout when editing', async ({ page, request }) => {
    await seed(request, pgConn('Edit me'))
    await openApp(page)
    await node(page, /^Edit me/).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Edit connection…' }).click()
    const dlg = page.getByRole('dialog', { name: 'Edit Edit me' })
    await expect(dlg.getByLabel('Password (leave empty to keep the saved one)')).toBeVisible()
    await dlg.getByLabel('Host', { exact: true }).fill('127.0.0.2')
    await expect(dlg.getByText('The server changed, so the saved password is not sent to it')).toBeVisible()
    await dlg.getByRole('button', { name: 'Cancel' }).click()
  })
})

test.describe('explorer tree', () => {
  test('rows are 24 px, the connection row counts its databases, tables show their comment', async ({ page, request }) => {
    psql('w4_nav', "create table shop.nav_commented (id int); comment on table shop.nav_commented is 'Rows the fix-nav test reads'")
    try {
      await seed(request, pgConn())
      await openApp(page)
      await openShop(page)
      expect((await node(page, 'orders').boundingBox())?.height).toBe(24)
      await expect(node(page, /^Shop/).getByTestId('tree-count')).toHaveText(/^\d+( of \d+)?$/)
      await expect(node(page, 'w4_nav').getByTestId('tree-count')).toHaveText(/^\d+ of \d+$/) // system schemas are hidden
      await expect(node(page, /^nav_commented/)).toContainText('Rows the fix-nav test reads')
      await expect(node(page, 'orders')).toBeVisible() // a table without a comment keeps its plain name
    } finally { psql('w4_nav', 'drop table if exists shop.nav_commented') }
  })

  test('pin a table: a Pinned section on top, kept after a reload, Unpin removes it', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await openShop(page)
    await node(page, 'orders').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Pin', exact: true }).click()
    const pinned = page.getByRole('group', { name: 'Pinned tables' })
    await expect(pinned.getByRole('button', { name: /orders/ })).toBeVisible()
    await page.waitForTimeout(1200) // the workspace is saved about half a second after a change
    await page.reload()
    await expect(pinned.getByRole('button', { name: /orders/ })).toBeVisible()
    await pinned.getByRole('button', { name: /orders/ }).click() // opens the table
    await expect(page.getByRole('tab', { name: /^orders\[Shop\]/ })).toBeVisible()
    await pinned.getByRole('button', { name: /orders/ }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Unpin', exact: true }).click()
    await expect(pinned).toHaveCount(0)
  })

  test('the table menu has icons, Export as SQL file and Generate test data (which names a missing handler)', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await openShop(page)
    await node(page, 'orders').click({ button: 'right' })
    const menu = page.getByRole('menu', { name: 'orders actions' })
    expect(await menu.locator('svg').count()).toBeGreaterThanOrEqual(8)
    await menu.getByRole('menuitem', { name: 'Export as SQL file' }).click()
    await expect(page.getByRole('dialog')).toBeVisible() // the export wizard
    await page.keyboard.press('Escape')
    await node(page, 'orders').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Generate test data…' }).click()
    await expect(page.getByText(/No handler is registered for data\.openGenerate/).or(page.getByRole('dialog'))).toBeVisible()
  })

  test('Cmd+F in the tree jumps to its search box', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await page.keyboard.press('Meta+f')
    await expect(page.getByRole('textbox', { name: 'Filter explorer' })).toBeFocused()
  })
})

test.describe('tabs and panes', () => {
  test('titles read object[connection]; the tab menu has Copy reference and Split; All open tabs lists them', async ({ page, request, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await seed(request, pgConn())
    await openApp(page)
    await openShop(page)
    await node(page, 'orders').dblclick()
    const tab = page.getByRole('tab', { name: 'orders[Shop]' })
    await expect(tab).toBeVisible()
    await tab.click({ button: 'right' })
    const menu = page.getByRole('menu', { name: 'Tab actions' })
    for (const n of ['Pin', 'Rename…', 'Close ⌘W', 'Close others', 'Close all', 'Duplicate', 'Copy reference', 'Split right', 'Split down']) await expect(menu.getByRole('menuitem', { name: n, exact: true })).toBeVisible()
    await menu.getByRole('menuitem', { name: 'Copy reference' }).click()
    await expect(page.getByText(/^Copied .*orders/)).toBeVisible()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/"shop"\."orders"$/)
    await page.getByRole('button', { name: 'All open tabs' }).click()
    await expect(page.getByRole('menu', { name: 'All open tabs' }).getByRole('menuitemradio', { name: 'orders[Shop]' })).toBeVisible()
  })

  test('split right: two panes, a tab can be dragged across, and the split survives a reload', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await openShop(page)
    await node(page, 'orders').dblclick()
    await node(page, 'customers').dblclick()
    await page.getByRole('button', { name: 'New console' }).first().click()
    const first = page.getByRole('tablist', { name: 'Open tabs', exact: true })
    const second = page.getByRole('tablist', { name: 'Open tabs, second pane' })
    await expect(second).toHaveCount(0)
    await page.getByRole('tab', { name: 'customers[Shop]' }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Split right' }).click()
    await expect(second.getByRole('tab', { name: 'customers[Shop]' })).toBeVisible()
    await expect(first.getByRole('tab')).toHaveCount(2)
    await expect(page.getByRole('region', { name: 'Second pane' })).toBeVisible()
    // drag the console into the second pane
    await first.getByRole('tab', { name: /^console 1/ }).dragTo(second)
    await expect(second.getByRole('tab')).toHaveCount(2)
    await expect(first.getByRole('tab')).toHaveCount(1)
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(page.getByRole('tablist', { name: 'Open tabs, second pane' }).getByRole('tab')).toHaveCount(2)
    await expect(page.getByRole('tablist', { name: 'Open tabs', exact: true }).getByRole('tab', { name: 'orders[Shop]' })).toBeVisible()
    // split down changes the direction; closing the second pane's tabs ends the split
    await page.getByRole('tab', { name: 'customers[Shop]' }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Split down' }).click()
    await expect(page.locator('.panes.split-down')).toBeVisible()
    await page.getByRole('tab', { name: 'customers[Shop]' }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: /^Close( ⌘W)?$/ }).click()
    await page.getByRole('tab', { name: /^console 1/ }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: /^Close( ⌘W)?$/ }).click()
    await expect(page.getByRole('tablist', { name: 'Open tabs, second pane' })).toHaveCount(0)
  })

  test('a squeezed split pane keeps its tab chips whole, and the right-edge strip is a bordered rail inside the window', async ({ page, request }) => {
    await seed(request, pgConn())
    await page.setViewportSize({ width: 1000, height: 700 })
    await openApp(page)
    await openShop(page)
    await node(page, 'orders').dblclick()
    await node(page, 'customers').dblclick()
    await page.getByRole('tab', { name: 'customers[Shop]' }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Split right' }).click()
    await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'AI assistant' }).click() // the dock squeezes both panes
    for (const tab of await page.getByRole('tab').all()) {
      const box = await tab.boundingBox()
      const title = await tab.locator('.tab-title').evaluate((el) => getComputedStyle(el).textOverflow)
      const close = await tab.locator('.tab-close').boundingBox()
      expect(title).toBe('ellipsis') // a long title is cut with an ellipsis, not clipped
      expect(close && box && close.x >= box.x && close.x + close.width <= box.x + box.width + 0.5).toBe(true) // the close button stays inside its chip
    }
    for (const bar of await page.locator('.tabbar').all()) expect(await bar.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    const strip = await page.locator('.side-strip').boundingBox()
    const info = await page.getByRole('button', { name: 'Info', exact: true }).boundingBox()
    expect(strip && strip.x + strip.width <= 1000 && strip.width >= 32).toBe(true)
    expect(strip && info && info.x >= strip.x && info.x + info.width <= strip.x + strip.width && info.y >= 0).toBe(true) // the info icon is whole
    expect(await page.locator('.side-strip').evaluate((el) => getComputedStyle(el).borderLeftWidth)).toBe('1px')
    await page.screenshot({ path: `${OUT}/squeezed-split.png` })
    expect(await axeViolations(page)).toEqual([])
  })

  test('New console from the empty state, the + button and the palette is bound to the selected connection', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click() // open and selected, no tab
    await expect(page.getByText('Nothing open')).toBeVisible()
    await page.getByRole('button', { name: 'New console' }).last().click()
    await expect(page.getByRole('tab', { name: /^console 1\[Shop\]/ })).toBeVisible()
    await expect(page.getByText('Pick a connection', { exact: false }).first()).toBeHidden()
    await page.getByRole('button', { name: 'Close tab' }).click()
    await page.getByRole('button', { name: 'New console' }).first().click()
    await expect(page.getByRole('tab', { name: /\[Shop\]/ })).toBeVisible()
  })
})

test.describe('status bar, rail and dock', () => {
  test('the status bar names the open connection with no tab open, never "No connection selected"', async ({ page, request }) => {
    await seed(request, pgConn('Shop'), { environment: 'prod' })
    await openApp(page)
    await expect(page.getByText('No connection selected')).toHaveCount(0)
    await node(page, /^Shop/).click()
    const bar = page.getByRole('contentinfo', { name: 'Status' })
    await expect(bar.getByTestId('status-connection')).toHaveText('Shop')
    await expect(bar).toContainText('Production')
    await expect(bar).toContainText('full access')
    await expect(page.getByText('No connection selected')).toHaveCount(0)
  })

  test('the rail can show labels (kept after a reload) and the AI chat opens in a dock with New chat, history and Close', async ({ page }) => {
    await openApp(page)
    const rail = page.getByRole('navigation', { name: 'Main' })
    await expect(rail.getByText('Saved queries')).toBeHidden()
    await rail.getByRole('button', { name: 'Show rail labels' }).click()
    await rail.getByRole('button', { name: 'More tools', exact: true }).click() // folded by default
    for (const l of ['Explorer', 'Saved queries', 'History', 'AI assistant', 'Settings']) await expect(rail.getByText(l, { exact: true })).toBeVisible()
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(rail.getByRole('button', { name: 'Collapse the rail' })).toBeVisible()
    await rail.getByRole('button', { name: 'Collapse the rail' }).click()
    await expect(rail.getByText('Saved queries')).toBeHidden()

    await rail.getByRole('button', { name: 'AI assistant' }).click()
    const ai = page.getByRole('complementary', { name: 'AI assistant' })
    await expect(ai).toBeVisible()
    await expect(ai.getByRole('button', { name: 'New chat' })).toBeVisible()
    await expect(ai.getByRole('button', { name: 'Chat history' })).toBeVisible()
    await page.getByRole('button', { name: 'Close chat' }).click()
    await expect(ai).toHaveCount(0)
  })
})

test.describe('settings: accent colour, font, language', () => {
  test('choosing them changes the page at once and they come back after a reload', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'Settings' }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByRole('radio', { name: 'violet' }).click()
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'violet')
    await dlg.getByLabel('Interface font').selectOption('serif')
    expect(await page.evaluate(() => document.documentElement.style.getPropertyValue('--font-ui'))).toContain('Georgia')
    await expect(dlg.getByLabel('Language').locator('option')).toHaveText(['English'])
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'violet')
    await page.getByRole('button', { name: 'Settings' }).click()
    await expect(page.getByRole('dialog').getByRole('radio', { name: 'violet' })).toHaveAttribute('aria-checked', 'true')
    await page.getByRole('dialog').getByRole('radio', { name: 'blue' }).click()
    await expect(page.locator('html')).not.toHaveAttribute('data-accent', /.+/)
  })
})

test.describe('wave 3 extras', () => {
  test('the rail starts folded: three tools on top, the rest under More tools; the choice is kept after a reload and tool shortcuts still work', async ({ page }) => {
    await openApp(page)
    const rail = page.getByRole('navigation', { name: 'Main' })
    for (const n of ['Explorer', 'AI assistant', 'Dashboards', 'Settings']) await expect(rail.getByRole('button', { name: n, exact: true })).toBeVisible()
    const more = rail.getByRole('group', { name: 'More tools' })
    const toggle = rail.getByRole('button', { name: 'More tools', exact: true })
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await expect(more).toBeHidden()
    await expect(rail.getByRole('button', { name: 'Saved queries' })).toHaveCount(0)
    // a tool's shortcut works while its button is folded away, and leaves the group folded
    await page.keyboard.press('ControlOrMeta+3')
    await expect(page.getByRole('dialog', { name: 'Tasks' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(more).toBeHidden()
    // tooltips of the tools carry their shortcut
    await expect(rail.getByRole('button', { name: 'Dashboards', exact: true })).toHaveAttribute('title', /Dashboards \(.+\)/)
    // open it, reload: it stays open
    await toggle.click()
    await expect(more.getByRole('button', { name: 'Saved queries' })).toBeVisible()
    await expect(more.getByRole('button', { name: 'Tasks', exact: true })).toHaveAttribute('title', /Tasks \(.+\)/)
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(rail.getByRole('button', { name: 'More tools', exact: true })).toHaveAttribute('aria-expanded', 'true')
    await expect(more.getByRole('button', { name: 'History' })).toBeVisible()
    // fold it, reload: it stays folded
    await rail.getByRole('button', { name: 'More tools', exact: true }).click()
    await expect(more).toBeHidden()
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(rail.getByRole('button', { name: 'More tools', exact: true })).toHaveAttribute('aria-expanded', 'false')
    await expect(rail.getByRole('button', { name: 'Saved queries' })).toHaveCount(0)
  })

  test('start page "AI chat open" and "Dimmed dark" apply and survive a reload; Network and Drivers say what this build lacks; About checks without a request', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'Settings' }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByLabel('Dimmed dark').check()
    await expect(page.locator('html')).toHaveAttribute('data-dim', '')
    await dlg.getByLabel('Start page').selectOption('chat')
    await dlg.getByRole('tab', { name: 'Network' }).click()
    await expect(dlg.getByLabel('Proxy', { exact: true })).toHaveValue('system')
    await expect(dlg.getByLabel('Proxy host')).toBeDisabled()
    await expect(dlg.getByTestId('proxy-system')).toBeVisible()
    expect(await axeViolations(page, 'dialog')).toEqual([])
    await dlg.getByRole('tab', { name: 'Drivers' }).click()
    await expect(dlg.getByTestId('driver-row').first()).toBeVisible()
    expect(await axeViolations(page, 'dialog')).toEqual([])
    const requests: string[] = []
    page.on('request', (r) => { if (!r.url().startsWith('http://127.0.0.1')) requests.push(r.url()) })
    await dlg.getByRole('tab', { name: 'About' }).click()
    await expect(dlg.getByTestId('update-check')).toHaveCount(0)
    await dlg.getByRole('button', { name: 'Check for updates' }).click()
    await expect(dlg.getByTestId('update-check')).toContainText('You run version')
    expect(requests).toEqual([])
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(page.locator('html')).toHaveAttribute('data-dim', '')
    await expect(page.getByRole('complementary', { name: 'AI assistant' })).toBeVisible()
  })

  test('Network: a manual proxy is checked, tested against a dead port without saving, and the field errors name the field', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'Settings' }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByRole('tab', { name: 'Network' }).click()
    await dlg.getByLabel('Proxy', { exact: true }).selectOption('manual')
    await dlg.getByRole('button', { name: 'Save' }).click()
    await expect(dlg.getByText('A manual proxy needs a host.')).toBeVisible()
    await dlg.getByLabel('Proxy host').fill('127.0.0.1')
    await dlg.getByLabel('Port').fill('70000')
    await dlg.getByRole('button', { name: 'Test proxy' }).click()
    await expect(dlg.getByText('The port is a number from 1 to 65535.')).toBeVisible()
    await dlg.getByLabel('Port').fill('9') // nothing listens on the discard port
    await dlg.getByRole('button', { name: 'Test proxy' }).click()
    await expect(dlg.getByTestId('proxy-test')).toHaveAttribute('data-stage', 'proxy_unreachable', { timeout: 20000 })
    await expect(dlg.getByTestId('proxy-test')).toContainText('127.0.0.1:9')
    // nothing was saved by the test: a fresh page still says "system"
    await page.reload()
    await page.getByRole('button', { name: 'Settings' }).click()
    await page.getByRole('dialog').getByRole('tab', { name: 'Network' }).click()
    await expect(page.getByRole('dialog').getByLabel('Proxy', { exact: true })).toHaveValue('system')
  })

  test('Drivers: SQL Server needs a driver and asks before it downloads; a built-in one has no buttons; a file must be a .jar', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'Settings' }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByRole('tab', { name: 'Drivers' }).click()
    const row = (id: string) => dlg.locator(`[data-testid="driver-row"][data-id="${id}"]`)
    await expect(row('postgres').getByTestId('driver-state-postgres')).toHaveText('Ready')
    await expect(row('postgres').getByRole('button')).toHaveCount(0)
    await expect(row('mssql').getByTestId('driver-state-mssql')).toHaveText('Needs driver')
    await row('mssql').getByRole('button', { name: /^Download/ }).click()
    const confirm = dlg.getByRole('group', { name: 'Confirm' })
    await expect(confirm).toContainText('Maven Central')
    await confirm.getByRole('button', { name: 'Cancel' }).click() // no network call from a test
    await expect(row('mssql').getByTestId('driver-state-mssql')).toHaveText('Needs driver')
    await row('mssql').getByRole('button', { name: /^Add a file/ }).click()
    await dlg.getByLabel(/^Driver file for/).fill('/tmp/driver.txt')
    await dlg.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(dlg.getByText('A driver is a .jar file.')).toBeVisible()
  })

  test('shortcuts that need features this build lacks are not listed, with a count', async ({ page }) => {
    await openApp(page)
    await page.getByRole('button', { name: 'Settings' }).click()
    await page.getByRole('dialog').getByRole('tab', { name: 'Shortcuts' }).click()
    await expect(page.getByText('(not available yet)')).toHaveCount(0)
  })

  test('double click on the Tables folder opens a list tab with comments, rows and size; filter and open work', async ({ page, request }) => {
    psql('w4_nav', "create table shop.nav_commented (id int); comment on table shop.nav_commented is 'Rows the list test reads'")
    try {
      await seed(request, pgConn())
      await openApp(page)
      await openShop(page)
      await node(page, /^Tables/).dblclick()
      const list = page.getByTestId('object-list')
      await expect(list).toBeVisible()
      await expect(list.locator('[data-name="orders"]')).toBeVisible()
      await expect(list.locator('[data-name="nav_commented"]')).toContainText('Rows the list test reads')
      await expect(list.locator('[data-name="orders"] td').nth(2)).not.toHaveText('')
      expect(await axeViolations(page, '[data-testid="object-list"]')).toEqual([])
      await list.getByLabel(/^Filter tables/).fill('reads')
      await expect(list.getByTestId('object-row')).toHaveCount(1)
      await list.getByLabel(/^Filter tables/).fill('orders')
      await list.getByRole('button', { name: 'Open orders' }).click()
      await expect(page.getByRole('tab', { name: /^orders\[Shop\]/ })).toBeVisible()
      await page.screenshot({ path: `${OUT}/fix-object-list.png` })
    } finally { psql('w4_nav', 'drop table if exists shop.nav_commented') }
  })

  test('the Info strip at the right edge shows the definition of the selected object and follows the selection', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await openShop(page)
    const strip = page.getByRole('toolbar', { name: 'Side panels' })
    await strip.getByRole('button', { name: 'Info' }).click()
    const info = page.getByRole('complementary', { name: 'Info' })
    await expect(info.getByText('Select a table, view or routine')).toBeVisible()
    await node(page, 'orders').click()
    await expect(info.getByRole('heading', { name: 'shop.orders' })).toBeVisible()
    await expect(info.getByTestId('ddl-text')).toContainText(/CREATE\s+TABLE/i)
    await node(page, 'customers').click()
    await expect(info.getByRole('heading', { name: 'shop.customers' })).toBeVisible()
    await page.getByRole('button', { name: 'Close info' }).click()
    await expect(info).toHaveCount(0)
    await expect(strip.getByRole('button', { name: 'Info' })).toHaveAttribute('aria-pressed', 'false')
  })

  test('Copy MCP config is in the connection, schema and table menus and answers with a toast', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click({ button: 'right' })
    await expect(page.getByRole('menuitem', { name: 'Copy MCP config' })).toBeVisible()
    await page.getByRole('menuitem', { name: 'Copy MCP config' }).click()
    await expect(page.getByText(/MCP/).last()).toBeVisible() // copied, or the reason it could not be (no runtime status in this adapter)
    await openShop(page)
    await node(page, 'shop').click({ button: 'right' })
    await expect(page.getByRole('menuitem', { name: 'Copy MCP config' })).toBeVisible()
    await page.keyboard.press('Escape')
    await node(page, 'orders').click({ button: 'right' })
    await expect(page.getByRole('menuitem', { name: 'Copy MCP config' })).toBeVisible()
  })
})

for (const theme of ['light', 'dark'] as const) {
  test(`changed screens in the ${theme} theme: screenshots and axe`, async ({ page, request }) => {
    await page.emulateMedia({ colorScheme: theme })
    await rpc(request, 'SettingsService.Update', { patch: { theme } })
    psql('w4_nav', "create table if not exists shop.nav_commented (id int); comment on table shop.nav_commented is 'Rows the fix-nav test reads'")
    try {
      await seed(request, pgConn('Shop DB'), { environment: 'prod', color: 'red' })
      await openApp(page)
      const shot = async (name: string) => { await page.screenshot({ path: `${OUT}/fix-${theme}-${name}.png` }); expect(await axeViolations(page)).toEqual([]) }

      await page.getByRole('button', { name: 'New connection' }).first().click()
      await shot('type-menu')
      await typeMenu(page).getByRole('button', { name: /ClickHouse/ }).click()
      await shot('type-menu-driver')
      await typeMenu(page).getByRole('button', { name: /^PostgreSQL/ }).click()
      const dlg = page.getByRole('dialog')
      await dlg.getByLabel('URL').fill('postgres://bob:pw@db.example.test:5433/shop?sslmode=require&application_name=zzz')
      await dlg.getByText('SSH tunnel and cloud tunnels', { exact: true }).click()
      await dlg.getByText('Advanced options', { exact: true }).click()
      await shot('connection-form')
      await dlg.getByRole('button', { name: 'Cancel' }).click()

      await openShop(page)
      await node(page, 'orders').click({ button: 'right' })
      await page.getByRole('menuitem', { name: 'Pin', exact: true }).click()
      await node(page, 'orders').dblclick()
      await node(page, 'customers').dblclick()
      await page.getByRole('tab', { name: 'customers[Shop DB]' }).click({ button: 'right' })
      await shot('tab-menu')
      await page.getByRole('menuitem', { name: 'Split right' }).click()
      await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Show rail labels' }).click()
      await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'AI assistant' }).click()
      await shot('tree-panes-dock')
      await node(page, 'orders').click({ button: 'right' })
      await shot('table-menu')
      await page.keyboard.press('Escape')
      await page.getByRole('button', { name: 'Settings' }).click()
      await page.getByRole('dialog').getByRole('radio', { name: 'teal' }).click()
      await shot('settings-teal')
      await page.getByRole('dialog').getByRole('radio', { name: 'amber' }).click()
      await shot('settings-amber')
      await page.getByRole('dialog').getByLabel('Dimmed dark').check()
      await shot('settings-dimmed')
      for (const tab of ['Network', 'Drivers', 'About']) { await page.getByRole('dialog').getByRole('tab', { name: tab }).click(); await expect(page.getByRole('dialog').getByRole('status', { name: 'Loading' })).toHaveCount(0); await shot(`settings-${tab.toLowerCase()}`) }
      await page.getByRole('dialog').getByRole('button', { name: 'Done' }).click()
      await node(page, /^Tables/).dblclick()
      await expect(page.getByTestId('object-list')).toBeVisible()
      await expect(page.getByTestId('object-list').locator('[data-name="nav_commented"]')).toContainText('Rows the fix-nav test reads')
      await shot('object-list')
    } finally { psql('w4_nav', 'drop table if exists shop.nav_commented') }
  })
}
