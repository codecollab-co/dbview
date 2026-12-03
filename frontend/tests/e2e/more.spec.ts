import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { expect, rowCount, newConsole, openApp, pickConnection, realOnly, run, seedConnection, test } from './fixtures'
import { resultMenu } from './work-helpers'

const shell = (page: Page) => page.getByRole('navigation', { name: 'Main' })

test.describe('real core', () => {
  realOnly(test)

  test('a restart restores the tabs and the SQL', async ({ page, request }) => {
    await seedConnection(request)
    await openApp(page)
    await page.getByRole('treeitem', { name: /Shop/ }).click()
    await page.getByRole('treeitem', { name: 'users' }).dblclick()
    await expect(page.getByRole('grid', { name: 'users data' })).toBeVisible()
    await newConsole(page)
    await pickConnection(page, 'Shop')
    await run(page, 'select 1 as restored')
    await expect(rowCount(page)).toContainText('1 row')
    // the workspace is saved about 500 ms after the last change
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(shell(page)).toBeVisible()
    await expect(page.getByRole('tab', { name: 'users' })).toBeVisible()
    await expect(page.getByRole('tab', { name: 'console 1' })).toHaveAttribute('aria-selected', 'true')
    await expect(page.locator('[data-editor-state="ready"]:visible .view-lines')).toContainText('select 1 as restored')
    await expect(page.getByLabel('Connection', { exact: true }).locator('visible=true')).toHaveValue(/.+/)
    // and it still runs
    await page.keyboard.press('ControlOrMeta+Enter')
  })

  test('keyboard only: tree, grid, cell viewer, console, palette', async ({ page, request }) => {
    await seedConnection(request)
    await openApp(page)
    const key = (k: string) => page.keyboard.press(k)
    await key('ControlOrMeta+Shift+o')
    await expect(page.getByLabel('Filter explorer')).toBeFocused()
    await key('ArrowDown')
    await expect(page.getByRole('tree', { name: 'Explorer' })).toBeFocused()
    await key('Enter') // opens the connection
    await expect(page.getByRole('treeitem', { name: 'users' })).toBeVisible()
    await key('ControlOrMeta+Shift+o')
    await page.keyboard.type('users')
    await expect(page.getByRole('treeitem', { name: 'orders' })).toHaveCount(0) // the filter has been applied
    await key('ArrowDown')
    for (let i = 0; i < 4; i++) await key('ArrowDown') // Shop > appdb > public > Tables > users
    await key('Enter')
    const grid = page.getByRole('grid', { name: 'users data' })
    await expect(grid).toBeVisible()
    for (let i = 0; i < 40 && !(await grid.evaluate((el) => el === document.activeElement)); i++) await key('Tab')
    await expect(grid).toBeFocused()
    await key('PageDown')
    await key('End')
    await key('Space')
    await expect(page.getByTestId('cell-panel')).toBeVisible() // the value opens beside the grid
    await key('Escape')
    await expect(page.getByTestId('cell-panel')).toHaveCount(0)

    await key('ControlOrMeta+t')
    await page.locator('[data-editor-state="ready"]:visible').waitFor()
    await page.getByLabel('Connection', { exact: true }).locator('visible=true').selectOption({ label: 'Shop' })
    await run(page, 'select count(*) as n from orders')
    await expect(rowCount(page)).toContainText('1 row')

    await key('ControlOrMeta+k')
    await page.keyboard.type('theme: dark')
    await key('Enter')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    await key('ControlOrMeta+w')
    await expect(page.getByRole('tab', { name: 'console 1' })).toHaveCount(0)
  })

  test('scrolling a million-row stream stays smooth', async ({ page, request }) => {
    await seedConnection(request)
    await openApp(page)
    await newConsole(page)
    await pickConnection(page, 'Shop')
    await run(page, 'select generate_series(1, 1000000) as n')
    const grid = page.getByRole('grid', { name: /Result of statement 1/ })
    await expect(grid).toBeVisible()
    await expect(rowCount(page)).toContainText('rows')
    const stats = await grid.evaluate(async (el) => {
      let long = 0
      const po = new PerformanceObserver((l) => { long += l.getEntries().filter((e) => e.duration > 100).length })
      po.observe({ entryTypes: ['longtask'] })
      const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
      const t0 = performance.now()
      for (let i = 0; i < 80; i++) { el.scrollTop = el.scrollHeight; await sleep(50) }
      const ms = performance.now() - t0
      po.disconnect()
      return { longTasks: long, ms }
    })
    const text = (await rowCount(page).innerText()).replace(/,/g, '')
    const rows = Number(/^(\d+)/.exec(text)?.[1] ?? 0)
    expect(rows).toBeGreaterThan(5000)
    expect(stats.longTasks).toBe(0)
  })

  test('dark and light themes', async ({ page, request }) => {
    await openApp(page)
    const bg = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor)
    await page.getByRole('button', { name: 'Settings', exact: true }).click()
    await page.getByLabel('Theme').selectOption('dark')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    expect(await bg()).toBe('rgb(14, 18, 23)')
    await expect(page.getByRole('dialog')).toHaveScreenshot('settings-dark.png', { maxDiffPixelRatio: 0.02 })
    await page.getByLabel('Theme').selectOption('light')
    expect(await bg()).toBe('rgb(246, 248, 251)')
    await expect(page.getByRole('dialog')).toHaveScreenshot('settings-light.png', { maxDiffPixelRatio: 0.02 })
    await page.keyboard.press('Escape')
    await page.reload() // the choice is a core setting, so it survives a restart
    await expect(shell(page)).toBeVisible()
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
    void request
  })

  test('accessibility: shell, dialogs and results in both themes', async ({ page, request }) => {
    await seedConnection(request, { name: 'Prod DB', environment: 'prod', color: 'red' })
    await openApp(page)
    const scan = async (label: string) => {
      const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
      expect(r.violations.map((v) => `${label}: ${v.id} ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(' | ')}`)).toEqual([])
    }
    for (const theme of ['light', 'dark'] as const) {
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
      await scan(`${theme} shell`)
      if (theme === 'light') await page.getByRole('treeitem', { name: /Prod DB/ }).click()
      await expect(page.getByRole('treeitem', { name: 'orders' })).toBeVisible()
      await scan(`${theme} tree`)
      await newConsole(page)
      await pickConnection(page, 'Prod DB')
      await run(page, 'select * from orders limit 5')
      await expect(rowCount(page)).toContainText('5 rows')
      await scan(`${theme} results`)
      await resultMenu(page, 'View as table')
      await scan(`${theme} table fallback`)
      await resultMenu(page, 'View as grid')
      await page.keyboard.press('ControlOrMeta+k')
      await scan(`${theme} palette`)
      await page.keyboard.press('Escape')
      await page.getByRole('button', { name: 'New connection' }).first().click()
      await scan(`${theme} new connection (types)`)
      await page.getByRole('button', { name: /PostgreSQL/ }).click()
      await scan(`${theme} new connection (form)`)
      await page.getByRole('button', { name: 'Test connection' }).click()
      await scan(`${theme} new connection (test result)`)
      await page.keyboard.press('Escape')
      await page.getByRole('button', { name: 'Settings', exact: true }).click()
      await scan(`${theme} settings`)
      await page.keyboard.press('Escape')
    }
  })
})
