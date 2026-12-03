import { expect, test, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { consoleMenu, consoleWith, dropDb, editorText, ENGINE_LIST, ENGINES, ensureDb, openApp, openTable, seed, seedTables } from './work-helpers'
import { clickRail } from './rail'

test.describe.configure({ mode: 'serial' })
test.afterAll(() => { for (const e of ENGINE_LIST) dropDb(e) }) // the schema work_alt goes with the database

const sleepSql = (id: string) => (id === 'postgres' ? 'select pg_sleep(30)' : 'select sleep(30)')

for (const e of ENGINE_LIST) {
  test.describe(`editor on ${e.label}`, () => {
    test.beforeAll(() => ensureDb(e))
    test.beforeEach(async ({ page, request }) => {
      seedTables(e)
      await request.post('/e2e/reset', { data: {} })
      await seed(request, e, 'Work')
      await openApp(page)
    })

    test('format SQL, explain with a plan tab', async ({ page }) => {
      await consoleWith(page, 'Work', 'select id,name from work_items where qty=1 order by id')
      const before = await editorText(page).innerText()
      await page.getByRole('button', { name: 'Format', exact: true }).click()
      await expect.poll(async () => (await editorText(page).innerText()) !== before).toBe(true)
      expect(await editorText(page).innerText()).toContain('work_items')

      await page.getByRole('button', { name: 'Explain', exact: true }).click()
      await expect(page.getByRole('tab', { name: 'Plan' })).toHaveAttribute('aria-selected', 'true')
      const plan = page.getByTestId('plan-view')
      await expect(plan).toContainText('work_items')
      await plan.getByRole('tab', { name: 'Text' }).click()
      await expect(page.getByTestId('plan-text')).toContainText('work_items')
    })

    test('stop a running statement', async ({ page }) => {
      await consoleWith(page, 'Work', sleepSql(e.id))
      await page.keyboard.press('ControlOrMeta+Enter')
      await page.getByRole('button', { name: 'Stop', exact: true }).first().click()
      await expect(page.getByText('Cancelled', { exact: true })).toBeVisible()
    })

    test('manual transaction: rollback drops the change, commit keeps it', async ({ page }) => {
      await consoleWith(page, 'Work', `insert into work_items (name) values ('txn-row')`)
      await consoleMenu(page, 'Console settings', 'Manual transaction')
      await expect(page.getByTestId('txn-open')).toContainText('Transaction open')
      await page.keyboard.press('ControlOrMeta+Enter')
      await expect(page.getByTestId('txn-open')).toContainText('1 statement')
      await expect(page.getByText('Closing this tab rolls the transaction back.')).toBeVisible()
      expect(e.sql(`select count(*) from work_items where name = 'txn-row'`)).toBe('0') // not visible outside before the commit
      await page.getByRole('group', { name: 'Transaction' }).getByRole('button', { name: 'Rollback' }).click()
      await expect(page.getByTestId('txn-open')).toContainText('0 statements') // manual mode begins the next transaction at once
      expect(e.sql(`select count(*) from work_items where name = 'txn-row'`)).toBe('0')

      await page.keyboard.press('ControlOrMeta+Enter')
      await expect(page.getByTestId('txn-open')).toContainText('1 statement')
      await page.getByRole('group', { name: 'Transaction' }).getByRole('button', { name: 'Commit' }).click()
      await expect(page.getByTestId('txn-open')).toContainText('0 statements')
      expect(e.sql(`select count(*) from work_items where name = 'txn-row'`)).toBe('1')
    })
  })
}

test.describe('editor extras on PostgreSQL', () => {
  const e = ENGINES.postgres
  test.beforeAll(() => ensureDb(e))
  test.beforeEach(async ({ page, request }) => {
    seedTables(e)
    await request.post('/e2e/reset', { data: {} })
    await seed(request, e, 'Work')
    await openApp(page)
  })

  test('join suggestions come from foreign keys', async ({ page }) => {
    await page.getByRole('treeitem', { name: /Work/ }).first().click() // opens the connection so completion has its tables
    await consoleWith(page, 'Work', 'select * from work_orders o join ')
    await page.keyboard.press('Control+Space')
    const widget = page.locator('.suggest-widget')
    await expect(widget).toContainText('work_items', { timeout: 20_000 })
    await expect(widget).toContainText('o.item_id = work_items.id')
  })

  test('autocomplete: tables after FROM, columns after an alias dot, keywords and snippets, accepted with Enter', async ({ page }) => {
    await page.getByRole('treeitem', { name: /Work/ }).first().click() // opens the connection so completion has its tables
    await consoleWith(page, 'Work', 'select * from work_it')
    const widget = page.locator('.suggest-widget')
    await page.keyboard.press('Control+Space')
    await expect(widget).toContainText('work_items', { timeout: 20_000 })
    await page.keyboard.press('Enter')
    await expect(editorText(page)).toContainText('select * from work_items')
    // columns of the aliased table
    await page.keyboard.type(' wi where wi.')
    await page.keyboard.press('Control+Space')
    await expect(widget).toContainText('qty', { timeout: 20_000 })
    await expect(widget).toContainText('integer') // the column's type is the detail
    await page.keyboard.press('Escape')
    // keywords and a snippet
    await page.keyboard.press('Meta+a').catch(() => undefined)
    await page.evaluate(() => (window as unknown as { __e2eClear?: () => void }).__e2eClear?.())
    await page.keyboard.type('se') // a word equal to a snippet's name offers the longer ones only
    await page.keyboard.press('Control+Space')
    await expect(widget).toContainText('select * from … limit 100')
    await expect(widget).toContainText('select')
    await page.keyboard.press('Escape')
  })

  test('the editor takes its options from the editor settings', async ({ page, request }) => {
    const r = await request.post('/rpc/SettingsService.SetEditorSetting', { data: { key: 'editor.lineNumbers', value: 'false' } })
    expect(r.ok(), await r.text()).toBeTruthy()
    await page.reload()
    await consoleWith(page, 'Work', 'select 1')
    await expect(page.locator('[data-editor-state="ready"]:visible .line-numbers')).toHaveCount(0)
    await request.post('/rpc/SettingsService.ResetEditorSettings', { data: {} })
  })

  test('the console screens have no accessibility violations in both themes', async ({ page }) => {
    await consoleWith(page, 'Work', 'select id, name from work_items limit 20')
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('20 rows')
    await page.getByRole('button', { name: 'Explain', exact: true }).click()
    await expect(page.getByTestId('plan-view')).toContainText('work_items')
    await consoleMenu(page, 'Console settings', 'Manual transaction')
    for (const theme of ['light', 'dark'] as const) {
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
      const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
      expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `${theme} console`).toEqual([])
      await page.screenshot({ path: `test-results-work/work-console-${theme}.png` })
    }
    await page.getByRole('group', { name: 'Transaction' }).getByRole('button', { name: 'Rollback' }).click().catch(() => undefined)
  })
})

test.describe('console toolbar, status and scope on PostgreSQL', () => {
  const e = ENGINES.postgres
  test.beforeAll(() => { ensureDb(e); e.sql('create schema if not exists work_alt'); e.sql('create table if not exists work_alt.t_alt (a int)') })
  test.beforeEach(async ({ page, request }) => {
    seedTables(e)
    await request.post('/e2e/reset', { data: {} })
    await seed(request, e, 'Work')
    await openApp(page)
  })

  test('one icon row, the editor has most of the height, hint, Ln and Col, Cmd+R runs all', async ({ page }) => {
    await page.getByRole('button', { name: 'New console' }).first().click()
    await page.locator('[data-editor-state="ready"]:visible').waitFor()
    await page.getByLabel('Connection', { exact: true }).locator('visible=true').selectOption({ label: 'Work' })
    const tool = page.getByRole('toolbar', { name: 'Console' }).locator('visible=true')
    const box = await tool.boundingBox()
    expect(box?.height ?? 999).toBeLessThan(48) // one row
    await expect(page.getByText(/to invoke AI/)).toBeVisible() // the hint of an empty editor
    await expect(page.getByTestId('cursor-pos')).toHaveText('Ln 1, Col 1')
    const host = await page.locator('[data-editor-state="ready"]:visible').boundingBox()
    expect(host?.height ?? 0).toBeGreaterThan(300)
    await page.locator('[data-editor-state="ready"]:visible .view-lines').click()
    await page.keyboard.type('select 1 as a;\nselect 2 as b')
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('cursor-pos')).toHaveText('Ln 2, Col 14')
    await expect(page.getByText(/to invoke AI/)).toHaveCount(0)
    await page.keyboard.press('ControlOrMeta+r') // run all
    await expect(page.getByRole('tablist', { name: 'Results' }).locator('visible=true').getByRole('tab', { name: /^\d select \d as [ab]/ })).toHaveCount(2) // both statements ran, one tab each
    // the status line of the result: result, time consumed, rows
    await expect(page.locator('.rfoot').locator('visible=true')).toContainText('Time consumed')
  })

  const logShots = async (page: Page, name: string) => {
    for (const theme of ['light', 'dark'] as const) {
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
      await page.screenshot({ path: `test-results-work/shots/output-log-${name}-${theme}.png` })
      const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
      expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `${theme} output log`).toEqual([])
    }
  }
  const resultTabs = (page: Page) => page.getByRole('tablist', { name: 'Results' }).locator('visible=true')
  const outputRows = async (page: Page) => {
    await resultTabs(page).getByRole('tab', { name: 'Output', exact: true }).click()
    const log = page.getByRole('table', { name: 'Output log' }).locator('visible=true')
    return { log, rows: log.locator('tbody tr') }
  }

  test('output log (streamed): one row per statement, a row opens its result', async ({ page }) => {
    await consoleWith(page, 'Work', 'select id from work_items limit 3;\nupdate work_items set name = name where id < 3;\nselect * from work_no_such_table')
    await page.keyboard.press('ControlOrMeta+r') // run all
    const { log, rows } = await outputRows(page)
    await expect(log.getByRole('row')).toHaveCount(4) // the header and one row per statement
    await expect(rows.nth(0)).toContainText('Done')
    await expect(rows.nth(0)).toContainText('3 rows')
    await expect(rows.nth(0)).toContainText(/\d+ ?ms|\d(\.\d+)? ?s/) // the time column
    await expect(rows.nth(1)).toContainText('2 affected')
    await expect(rows.nth(2)).toContainText('Failed')
    await expect(rows.nth(2)).toContainText('work_no_such_table')
    await logShots(page, 'streamed')
    await rows.nth(0).getByRole('button').click() // the statement opens its result tab
    await expect(resultTabs(page).getByRole('tab', { selected: true })).toContainText('select id from work_items')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('3 rows')
    await resultTabs(page).getByRole('tab', { name: 'Output', exact: true }).click()
    await rows.nth(0).locator('td').nth(2).click() // anywhere on the row
    await expect(resultTabs(page).getByRole('tab', { selected: true })).toContainText('select id from work_items')
  })

  test('output log (paged): results kept with Pin from separate runs are listed too', async ({ page }) => {
    // Paged mode runs one SELECT at a time, so the log gathers the pinned results and the new one.
    await consoleWith(page, 'Work', 'select id from work_items limit 3;\nselect id from work_items limit 5;\nselect * from work_no_such_table')
    await consoleMenu(page, 'Console settings', 'Paged results')
    const line = (n: number) => page.locator('[data-editor-state="ready"]:visible .view-line').nth(n)
    await line(0).click()
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('3 rows')
    await page.getByRole('button', { name: 'Pin', exact: true }).locator('visible=true').click()
    await line(1).click()
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(resultTabs(page).getByRole('tab', { name: /select id from work_items/ })).toHaveCount(2) // the pinned result and the new one
    const { log, rows } = await outputRows(page)
    await expect(log.getByRole('row')).toHaveCount(3)
    await expect(rows.nth(0)).toContainText('3 rows')
    await expect(rows.nth(1)).toContainText('5 rows')
    await logShots(page, 'paged')
    await rows.nth(0).getByRole('button').click()
    await expect(resultTabs(page).getByRole('tab', { selected: true })).toContainText('3 rows') // the pinned one
  })

  test('history from the console: the toolbar button lists what ran on this connection and a row goes into the console', async ({ page }) => {
    await consoleWith(page, 'Work', 'select 7301 as marker_a')
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('1 row')
    const tool = page.getByRole('toolbar', { name: 'Console' }).locator('visible=true')
    await tool.getByRole('button', { name: 'History', exact: true }).click()
    const row = page.getByTestId('hist-row').filter({ hasText: 'marker_a' }).first()
    await expect(row).toBeVisible({ timeout: 20_000 })
    await expect(page.locator('#hist-conn')).toHaveValue(/.+/) // filtered to this console's connection
    await page.evaluate(() => (window as unknown as { __e2eClear?: () => void }).__e2eClear?.())
    await row.locator('button').first().click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Insert into the console in front' }).click()
    await expect(editorText(page)).toContainText('select 7301 as marker_a')
    await expect(page.getByRole('tab', { name: /console/ })).toHaveCount(1) // no second console was opened
  })

  test('Mod+S saves a console opened from a saved query back to it without asking', async ({ page }) => {
    await consoleWith(page, 'Work', 'select 11 as first_text')
    await page.getByRole('toolbar', { name: 'Console' }).locator('visible=true').getByRole('button', { name: 'Save query' }).click()
    const dlg = page.getByRole('dialog', { name: 'Save query' })
    await dlg.getByLabel('Name').fill('work saved one')
    await dlg.getByRole('button', { name: 'Save', exact: true }).click()
    await clickRail(page, 'Saved queries')
    await page.getByRole('list', { name: 'Saved queries' }).locator('.saved-open', { hasText: 'work saved one' }).click()
    await page.locator('[data-editor-state="ready"]:visible .view-lines').click()
    await page.keyboard.press('End')
    await page.keyboard.type(' -- edited')
    await page.keyboard.press('Escape')
    await page.keyboard.press('ControlOrMeta+s')
    await expect(page.getByText('Saved work saved one')).toHaveCount(2) // the toast of the dialog save and this one
    await expect(page.getByRole('dialog')).toHaveCount(0)
    // open it again: the new text is there
    await page.getByRole('list', { name: 'Saved queries' }).locator('.saved-open', { hasText: 'work saved one' }).click()
    await expect(editorText(page)).toContainText('-- edited')
  })

  test('the database and schema pickers move the session', async ({ page }) => {
    await consoleWith(page, 'Work', 'select count(*) as n from t_alt')
    const tool = page.getByRole('toolbar', { name: 'Console' }).locator('visible=true')
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(page.getByRole('alert').first()).toBeVisible() // t_alt is not in the default schema
    await tool.getByRole('button', { name: 'Database' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'w4_work' })).toHaveAttribute('aria-checked', 'true')
    await page.keyboard.press('Escape')
    await tool.getByRole('button', { name: 'Schema' }).click()
    await page.getByRole('menuitemradio', { name: 'work_alt' }).click()
    await expect(tool.getByRole('button', { name: 'Schema' })).toContainText('work_alt')
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(page.getByTestId('row-count').locator('visible=true').first()).toContainText('1 row')
  })
})

test('a definition opens in a read-only Monaco viewer with SQL highlighting', async ({ page, request }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page)
  await openTable(page, 'Work', 'work_items')
  const tree = page.getByRole('tree', { name: 'Explorer' })
  await tree.getByRole('treeitem', { name: /^public/ }).first().click() // expand schema and folder down to the table
  await page.keyboard.press('ArrowRight')
  await tree.getByRole('treeitem', { name: /^Tables/ }).first().click()
  await page.keyboard.press('ArrowRight')
  await page.getByRole('treeitem', { name: 'work_items', exact: true }).first().click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'View DDL' }).click()
  const viewer = page.getByTestId('ddl-text')
  await expect(viewer.locator('.monaco-editor')).toBeVisible({ timeout: 20_000 })
  await expect(viewer).toContainText(/CREATE\s+TABLE/i)
  expect(await viewer.locator('.view-lines span[class*="mtk"]').count()).toBeGreaterThan(3) // tokens carry colour classes: highlighted
  await expect(viewer.locator('textarea')).toHaveAttribute('readonly')
})
