import { readFileSync } from 'node:fs'
import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import { canvas, createDb, dropDb, openApp, openEr, posOf, seedBig, seedConnection, seedShop, SHOP_RELATIONS, SHOP_TABLES, setTheme, table } from './er-helpers'

// The ER diagram against the real core and PostgreSQL (database w4_data_er). Headless; nothing here opens a window on the person's screen.
test.describe.configure({ mode: 'serial' })
test.beforeAll(() => { createDb(); seedShop(); seedBig(100) })
test.afterAll(() => { dropDb() })
test.beforeEach(async ({ request }) => {
  await request.post('/e2e/reset', { data: {} })
  await seedConnection(request, 'Shop ER')
})

test('draws the tables and the relationships of the schema', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  for (const t of SHOP_TABLES) await expect(table(page, t)).toBeVisible()
  await expect(page.getByTestId('er-edge')).toHaveCount(SHOP_RELATIONS)
  await expect(page.getByTestId('er-foot')).toContainText(`${SHOP_TABLES.length} of ${SHOP_TABLES.length} tables · ${SHOP_RELATIONS} relationships`)
  // parents are left of their children
  expect((await posOf(page, 'customers')).x).toBeLessThan((await posOf(page, 'orders')).x)
  expect((await posOf(page, 'orders')).x).toBeLessThan((await posOf(page, 'order_items')).x)
})

test('the schema select switches to another schema and back', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  await expect(table(page, 'customers')).toBeVisible()
  await page.getByLabel('Schema', { exact: true }).selectOption('tenant')
  await expect(table(page, 'accounts')).toBeVisible()
  await expect(table(page, 'customers')).toHaveCount(0)
})

test('shows keys and nullable parents: one-to-one has no crow foot at the profile end', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const profiles = table(page, 'profiles')
  await expect(profiles).toContainText('PK')
  await expect(table(page, 'orders')).toContainText('FK')
  // one crow's foot (a 3-prong path) per to-many relationship: 5 of the 6 links (profiles->customers is one to one)
  const feet = await page.locator('.er-edge .er-mark').evaluateAll((els) => els.filter((e) => (e.getAttribute('d') ?? '').split('M').length === 4).length)
  expect(feet).toBe(SHOP_RELATIONS - 1)
})

test('drag moves one table, the wheel zooms, dragging the background pans', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const before = await posOf(page, 'products')
  const box = await table(page, 'products').boundingBox()
  if (!box) throw new Error('no box')
  await page.mouse.move(box.x + 30, box.y + 12)
  await page.mouse.down()
  await page.mouse.move(box.x + 130, box.y + 82, { steps: 6 })
  await page.mouse.up()
  const after = await posOf(page, 'products')
  expect(after.x).toBeGreaterThan(before.x + 20)
  expect(after.y).toBeGreaterThan(before.y + 20)

  const zoom = page.getByTestId('er-zoom')
  const z0 = (await zoom.textContent()) ?? ''
  const c = await canvas(page).boundingBox()
  if (!c) throw new Error('no canvas')
  await page.mouse.move(c.x + c.width / 2, c.y + c.height / 2)
  await page.mouse.wheel(0, -400)
  await expect(zoom).not.toHaveText(z0)

  const w0 = await page.getByTestId('er-world').getAttribute('transform')
  await page.mouse.move(c.x + c.width - 60, c.y + 40)
  await page.mouse.down()
  await page.mouse.move(c.x + c.width - 160, c.y + 90, { steps: 5 })
  await page.mouse.up()
  expect(await page.getByTestId('er-world').getAttribute('transform')).not.toBe(w0)
})

test('table picker removes and adds tables; the footer counts them', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const picker = page.getByTestId('er-picker')
  await picker.getByRole('checkbox', { name: /^audit_log/ }).uncheck()
  await expect(table(page, 'audit_log')).toHaveCount(0)
  await expect(page.getByTestId('er-foot')).toContainText(`${SHOP_TABLES.length - 1} of ${SHOP_TABLES.length} tables`)
  await picker.getByRole('button', { name: 'None' }).click()
  await expect(page.getByText('No tables selected')).toBeVisible()
  await page.getByRole('button', { name: 'Show all tables' }).click()
  await expect(table(page, 'audit_log')).toBeVisible()
  // removing the parent of a link hides that link and the footer says so
  await picker.getByRole('checkbox', { name: /^customers/ }).uncheck()
  await expect(page.getByTestId('er-foot')).toContainText('more link to tables that are not shown')
})

test('search highlights matches by table or column name and jumps with Enter', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const search = page.getByRole('searchbox', { name: 'Search tables and columns' })
  await search.fill('customer')
  await expect(page.getByText('3 matches')).toBeVisible() // customers, orders.customer_id, profiles.customer_id
  await expect(table(page, 'customers')).toHaveClass(/match/)
  await expect(table(page, 'products')).toHaveClass(/dim/)
  await search.press('Enter')
  await expect(page.locator('.er-table.sel')).toHaveCount(1)
  await search.fill('')
  await expect(page.locator('.er-table.dim')).toHaveCount(0)
})

test('lock keeps the tables where they are, and the diagram still pans', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const lock = page.getByRole('button', { name: 'Lock', exact: true })
  await lock.click()
  await expect(lock).toHaveAttribute('aria-pressed', 'true')
  const before = await posOf(page, 'products')
  const box = await table(page, 'products').boundingBox()
  if (!box) throw new Error('no box')
  await page.mouse.move(box.x + 30, box.y + 12)
  await page.mouse.down()
  await page.mouse.move(box.x + 130, box.y + 82, { steps: 6 })
  await page.mouse.up()
  expect(await posOf(page, 'products')).toEqual(before)
  await table(page, 'products').focus()
  await page.keyboard.press('ArrowRight')
  expect(await posOf(page, 'products')).toEqual(before)
  await expect(page.locator('.er-table.sel')).toHaveCount(1) // it can still be selected
  await lock.click()
  await table(page, 'products').focus()
  await page.keyboard.press('ArrowRight')
  await expect.poll(async () => (await posOf(page, 'products')).x).toBeGreaterThan(before.x)
})

test('comments: always in the tooltips, and drawn on the cards when the Comments button is on', async ({ page }, testInfo) => {
  await openApp(page)
  await openEr(page)
  const customers = table(page, 'customers')
  await expect(customers.locator('.er-name title')).toHaveText('customers: People who buy')
  await expect(customers.locator('.er-row', { hasText: 'email' }).locator('.er-col title')).toContainText('Login address')
  await expect(customers.getByTestId('er-table-comment')).toHaveCount(0)
  const comments = page.getByRole('button', { name: 'Comments' })
  await comments.click()
  await expect(comments).toHaveAttribute('aria-pressed', 'true')
  await expect(customers.getByTestId('er-table-comment')).toHaveText(/^People/) // a narrow card cuts it; the title has all of it
  await expect(customers.getByTestId('er-table-comment').locator('title')).toHaveText('People who buy')
  await expect(customers.locator('.er-row', { hasText: 'email' }).locator('.er-type')).toHaveText('Login address')
  await expect(customers.locator('.er-row', { hasText: 'name' }).locator('.er-type')).toHaveText('text') // no comment: the type stays
  await expect(table(page, 'orders').getByTestId('er-table-comment')).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('er-comments.png') })
  await comments.click()
  await expect(customers.getByTestId('er-table-comment')).toHaveCount(0)
})

test('collapse hides the columns of one table or of all', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const orders = table(page, 'orders')
  const h0 = (await orders.locator('.er-card').boundingBox())?.height ?? 0
  await orders.locator('.er-toggle').click()
  await expect.poll(async () => (await orders.locator('.er-card').boundingBox())?.height ?? 0).toBeLessThan(h0 / 2)
  await page.getByRole('button', { name: 'Expand all tables' }).click()
  await expect.poll(async () => (await orders.locator('.er-card').boundingBox())?.height ?? 0).toBeGreaterThan(h0 - 5) // a selected table has a thicker border
  await page.getByRole('button', { name: 'Collapse all tables' }).click()
  await expect(page.locator('.er-table .er-row')).toHaveCount(0)
})

test('opens the table of a double click and of the toolbar button', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  await table(page, 'customers').dblclick()
  await expect(page.getByRole('tab', { name: /customers/ })).toBeVisible()
  await page.getByRole('tab', { name: /^ER / }).click()
  await table(page, 'products').click()
  await page.getByRole('button', { name: 'Open table' }).click()
  await expect(page.getByRole('tab', { name: /products/ })).toBeVisible()
})

test('keyboard: Tab to a table, arrows move it, Enter opens it, C collapses it', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  await canvas(page).focus()
  await page.keyboard.press('Tab')
  const focused = page.locator('.er-table:focus')
  await expect(focused).toHaveCount(1)
  const name = (await focused.getAttribute('data-table')) ?? ''
  const p0 = await posOf(page, name)
  await page.keyboard.press('ArrowRight')
  await page.keyboard.press('Shift+ArrowDown')
  const p1 = await posOf(page, name)
  expect(p1).toEqual({ x: p0.x + 10, y: p0.y + 50 })
  await page.keyboard.press('c')
  await expect(table(page, name).locator('.er-row')).toHaveCount(0)
  await page.keyboard.press('Enter')
  await expect(page.getByRole('tab', { name: new RegExp(name) })).toBeVisible()
})

test('saves a diagram, reopens it after a reload with the same layout, and deletes it', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const box = await table(page, 'products').boundingBox()
  if (!box) throw new Error('no box')
  await page.mouse.move(box.x + 30, box.y + 12)
  await page.mouse.down()
  await page.mouse.move(box.x + 80, box.y + 140, { steps: 5 })
  await page.mouse.up()
  await table(page, 'audit_log').locator('.er-toggle').click()
  await page.getByTestId('er-picker').getByRole('checkbox', { name: /^coupons/ }).uncheck()
  const moved = await posOf(page, 'products')
  await page.getByRole('button', { name: 'Save…' }).click()
  await page.getByRole('dialog', { name: 'Save diagram' }).getByLabel('Name').fill('Shop core')
  await page.getByRole('button', { name: 'Save diagram' }).click()
  await expect(page.getByTestId('er-foot')).toContainText('Diagram: Shop core')

  // the same name again is refused in the dialog
  await page.getByRole('button', { name: 'Save as…' }).click()
  await page.getByRole('dialog', { name: 'Save diagram' }).getByLabel('Name').fill('shop CORE')
  await page.getByRole('button', { name: 'Save diagram' }).click()
  await expect(page.getByRole('dialog', { name: 'Save diagram' }).getByRole('alert')).toBeVisible()
  await page.getByRole('button', { name: 'Cancel' }).click()

  await page.reload()
  await openEr(page)
  await expect(table(page, 'coupons')).toBeVisible() // a fresh diagram has everything
  await page.getByRole('button', { name: 'Open…' }).click()
  await page.getByRole('button', { name: 'Open Shop core' }).click()
  await expect(table(page, 'coupons')).toHaveCount(0)
  expect(await posOf(page, 'products')).toEqual(moved)
  await expect(table(page, 'audit_log').locator('.er-row')).toHaveCount(0)

  await page.getByRole('button', { name: 'Open…' }).click()
  await page.getByRole('button', { name: 'Delete Shop core' }).click()
  await page.getByRole('button', { name: 'Confirm delete Shop core' }).click()
  await expect(page.getByTestId('er-no-saved')).toBeVisible()
})

test('exports SVG and PNG', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  const [svg] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'SVG' }).click()])
  expect(svg.suggestedFilename()).toBe('er-public.svg')
  const text = readFileSync((await svg.path()) ?? '', 'utf8')
  expect(text).toContain('<svg')
  expect(text).toContain('customers')
  expect(text).not.toContain('var(--') // colours are written out, so the file looks the same anywhere
  const [png] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'PNG' }).click()])
  expect(png.suggestedFilename()).toBe('er-public.png')
  const bytes = readFileSync((await png.path()) ?? '')
  expect([...bytes.subarray(0, 8)]).toEqual([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
  expect(bytes.length).toBeGreaterThan(5000)
})

test('an unreachable database shows the error with a retry, not a blank page', async ({ page, request }) => {
  const bad = await request.post('/rpc/ConnectionService.SaveConnection', { data: { connection: { name: 'Broken', typeId: 'postgres', host: '127.0.0.1', port: 55433, database: 'no_such_db_w2', user: 'postgres', mode: 'full', environment: 'dev', color: 'red' }, secret: 'x' } })
  expect(bad.ok()).toBeTruthy()
  await openApp(page)
  await page.getByRole('tree', { name: 'Explorer' }).getByRole('treeitem', { name: /Broken/ }).click()
  await page.getByRole('tree', { name: 'Explorer' }).getByRole('treeitem', { name: /Broken/ }).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'ER diagram…' }).click()
  await expect(page.getByRole('alert').first()).toBeVisible({ timeout: 20_000 })
  await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible()
})

for (const theme of ['dark', 'light'] as const) {
  test(`screenshot and accessibility, ${theme} theme`, async ({ page }) => {
    await openApp(page)
    await setTheme(page, theme)
    await openEr(page)
    await expect(page.getByTestId('er-edge')).toHaveCount(SHOP_RELATIONS)
    await page.screenshot({ path: `tests/e2e/__screenshots__/er-shop-${theme}.png` })
    for (let i = 0; i < 3; i++) await page.getByRole('button', { name: 'Zoom in' }).click()
    await page.screenshot({ path: `tests/e2e/__screenshots__/er-zoom-${theme}.png` })
    await page.getByRole('button', { name: 'Fit' }).click()
    await table(page, 'orders').click()
    await page.getByRole('searchbox', { name: 'Search tables and columns' }).fill('order')
    await page.screenshot({ path: `tests/e2e/__screenshots__/er-search-${theme}.png` })
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()
    expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)).toEqual([])
  })
}

test('100 tables stay smooth: panning and dragging keep up with the screen', async ({ page }) => {
  await openApp(page)
  await openEr(page)
  await page.getByLabel('Schema', { exact: true }).selectOption('big')
  await expect(page.getByTestId('er-foot')).toContainText('100 of 100 tables · 99 relationships', { timeout: 20_000 })
  await expect(table(page, 't000')).toBeVisible()
  await page.screenshot({ path: 'tests/e2e/__screenshots__/er-big-dark.png' })
  // 60 pointer moves, each followed by two animation frames (the handler paints on the next frame): at 60 Hz a frame is about 17 ms
  for (const kind of ['pan', 'drag'] as const) {
    const t = await page.evaluate(async (k) => {
      const el = document.querySelector('[data-testid=er-canvas]')
      const t50 = document.querySelector('[data-testid=er-table-t050]')
      if (!(el instanceof HTMLElement) || !t50) throw new Error('no canvas')
      const r = el.getBoundingClientRect()
      const tr = t50.getBoundingClientRect()
      const fire = (type: string, x: number, y: number, target: Element): void => { target.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerId: 1, clientX: x, clientY: y, button: 0, buttons: type === 'pointerup' ? 0 : 1, pointerType: 'mouse' })) }
      el.setPointerCapture = () => undefined // a synthetic pointer cannot be captured
      const sx = k === 'drag' ? tr.x + 20 : r.x + r.width - 40
      const sy = k === 'drag' ? tr.y + 10 : r.y + r.height - 40
      fire('pointerdown', sx, sy, k === 'drag' ? (t50.querySelector('.er-head') ?? t50) : el)
      const times: number[] = []
      for (let i = 1; i <= 60; i++) {
        const t0 = performance.now()
        fire('pointermove', sx + i * 4, sy + i * 2, el)
        await new Promise<void>((res) => requestAnimationFrame(() => requestAnimationFrame(() => res())))
        times.push(performance.now() - t0)
      }
      fire('pointerup', sx, sy, el)
      times.sort((a, b) => a - b)
      return { median: times[30] ?? 0, p95: times[57] ?? 0 }
    }, kind)
    expect(t.p95, `${kind}: p95 ${t.p95.toFixed(1)} ms`).toBeLessThan(70)
  }
  // and the real mouse still works with this many tables
  const box = await table(page, 't010').boundingBox()
  if (!box) throw new Error('no box')
  const before = await posOf(page, 't010')
  await page.mouse.move(box.x + 10, box.y + 8)
  await page.mouse.down()
  await page.mouse.move(box.x + 90, box.y + 60, { steps: 4 })
  await page.mouse.up()
  expect((await posOf(page, 't010')).x).toBeGreaterThan(before.x + 20)
})
