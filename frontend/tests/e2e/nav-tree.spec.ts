import { expect, test } from '@playwright/test'
import { mariaConn, mysqlConn, node, openApp, pgConn, psql, rpc, seed, tree } from './nav-helpers'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
})

test.describe('explorer tree on PostgreSQL', () => {
  test('lists every database, then schemas, then folders by kind with counts', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await expect(node(page, 'w4_nav')).toBeVisible()
    await expect(node(page, 'appdb')).toBeVisible()
    await expect(node(page, 'postgres')).toBeVisible()

    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    for (const s of ['audit', 'bulk', 'public', 'shop']) await expect(node(page, s)).toBeVisible()
    await expect(node(page, 'pg_catalog')).toHaveCount(0) // system schemas stay hidden until asked for
    await page.getByRole('button', { name: 'Show system databases' }).click()
    await expect(node(page, 'pg_catalog')).toBeVisible()
    await expect(node(page, 'information_schema')).toBeVisible()
    await page.getByRole('button', { name: 'Hide system databases' }).click()
    await expect(node(page, 'pg_catalog')).toHaveCount(0)
    await node(page, 'shop').click()
    for (const f of ['Tables', 'Views', 'Materialized views', 'Functions', 'Procedures', 'Triggers', 'Sequences', 'Types']) await expect(node(page, new RegExp(`^${f}`))).toBeVisible()
    await expect(node(page, /^Tables/)).toContainText('2') // the Tables folder opened by itself: customers and orders (big_orders is a view)
    await expect(node(page, 'orders')).toBeVisible()
    await node(page, /^Functions/).click()
    await expect(node(page, 'add_tax')).toBeVisible()
    await node(page, /^Triggers/).click()
    await expect(node(page, 'orders_audit')).toBeVisible()
    await node(page, /^Sequences/).click()
    await expect(node(page, 'orders_id_seq')).toBeVisible()
  })

  test('another database of the same connection cannot be queried: the menu says so and offers a new connection', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await node(page, 'appdb').click({ button: 'right' })
    await expect(page.getByRole('menuitem', { name: 'New console here' })).toHaveAttribute('aria-disabled', 'true')
    await expect(page.getByRole('menuitem', { name: 'New connection to this database…' })).toBeVisible()
  })

  test('10 500 tables: only the rows in view are drawn, and the last one can be reached', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    await node(page, 'bulk').click()
    const folder = node(page, /^Tables/)
    await expect(folder).toContainText('10500')
    expect(await tree(page).getByRole('treeitem').count()).toBeLessThan(120)
    await page.locator('.tree').evaluate((el) => { el.scrollTop = el.scrollHeight })
    await expect(node(page, 't10500')).toBeVisible()
    await page.locator('.tree').evaluate((el) => { el.scrollTop = 0 })
    await expect(node(page, /^Tables/)).toBeVisible()
  })

  test('what was open stays open after a reload', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    await node(page, 'shop').click()
    await expect(node(page, 'orders')).toBeVisible()
    await node(page, /^Views/).click()
    await expect(node(page, 'big_orders').first()).toBeVisible()
    await page.waitForTimeout(1200) // the workspace is saved shortly after a change
    await page.reload()
    await expect(node(page, 'orders')).toBeVisible({ timeout: 20_000 })
    await expect(node(page, 'big_orders').first()).toBeVisible()
  })

  test('refresh of one node reads it again', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    await node(page, 'shop').click()
    await expect(node(page, 'orders')).toBeVisible()
    try {
      psql('w4_nav', 'create table shop.nav_fresh (id int)')
      await expect(node(page, 'nav_fresh')).toHaveCount(0)
      await node(page, 'shop').click({ button: 'right' })
      await page.getByRole('menuitem', { name: 'Refresh' }).click()
      await expect(node(page, 'nav_fresh')).toBeVisible()
    } finally { psql('w4_nav', 'drop table if exists shop.nav_fresh') }
  })

  test('the filter narrows the tree, and the server finds tables by column name', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await node(page, /^Shop/).click()
    await expect(node(page, 'w4_nav')).toBeVisible() // the connection's own database opens by itself
    await node(page, 'shop').click()
    await expect(node(page, 'orders')).toBeVisible()
    await page.getByLabel('Filter explorer').fill('cust')
    await expect(node(page, 'customers')).toBeVisible()
    await expect(node(page, 'orders')).toHaveCount(0)
    const server = page.getByRole('region', { name: 'Matches on the server' })
    // `customer_id` is a column of orders: only the server search knows
    await expect(server.getByRole('button', { name: /^orders\.customer_id/ })).toBeVisible()
    await page.getByLabel('Filter explorer').fill('zzzz_nothing')
    await expect(page.getByText('Nothing matches “zzzz_nothing”')).toBeVisible()
    await expect(server.getByText('Nothing on the server matches')).toBeVisible()
    await page.getByLabel('Filter explorer').press('Escape')
    await expect(node(page, 'orders')).toBeVisible()
  })

  test('keyboard: arrows move, right opens, left closes', async ({ page, request }) => {
    await seed(request, pgConn())
    await openApp(page)
    await tree(page).focus()
    await page.keyboard.press('Home')
    await page.keyboard.press('ArrowRight')
    await expect(node(page, 'w4_nav')).toBeVisible()
    await page.keyboard.press('ArrowLeft')
    await expect(node(page, 'w4_nav')).toHaveCount(0)
  })
})

test.describe('explorer tree on MySQL and MariaDB', () => {
  for (const [label, conn] of [['MySQL', mysqlConn()], ['MariaDB', mariaConn()]] as const) {
    test(`${label}: all databases, with no schema level`, async ({ page, request }) => {
      await seed(request, conn)
      await openApp(page)
      await node(page, new RegExp(`^${conn.name}`)).click()
      await expect(node(page, 'w4_nav_a')).toBeVisible()
      await expect(node(page, 'w4_nav_b')).toBeVisible()
      await expect(node(page, 'information_schema')).toHaveCount(0)
      // the connection's own database opened by itself: folders sit directly under it
      await expect(node(page, /^Tables/).first()).toBeVisible()
      await expect(node(page, 'pets')).toBeVisible()
      await expect(node(page, /^Views/)).toBeVisible()
      await node(page, 'w4_nav_b').click()
      await expect(node(page, 'toys')).toBeVisible()
      await expect(node(page, /^Functions/)).toBeVisible()
      await expect(node(page, /^Procedures/)).toBeVisible()
    })
  }

  test('MySQL: another database of the same server can be queried', async ({ page, request }) => {
    await seed(request, mysqlConn())
    await openApp(page)
    await node(page, /^MySQL nav/).click()
    await node(page, 'w4_nav_b').click()
    await node(page, 'toys').click({ button: 'right' })
    await expect(page.getByRole('menuitem', { name: 'Open data' })).not.toHaveAttribute('aria-disabled', 'true')
    await page.getByRole('menuitem', { name: 'Open data' }).click()
    await expect(page.getByRole('tab', { name: 'toys' })).toBeVisible()
  })
})

test('the core lists the same databases the tree shows', async ({ request }) => {
  const id = await seed(request, pgConn())
  const s = await rpc<{ sessionId: string }>(request, 'ConnectionService.OpenConnection', { id })
  const cats = await rpc<{ items: { name: string }[] }>(request, 'SchemaService.ListCatalogs', { sessionId: s.sessionId })
  expect(cats.items.map((c) => c.name)).toContain('w4_nav')
})
