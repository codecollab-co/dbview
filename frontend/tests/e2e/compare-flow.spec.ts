// Schema compare against the real core and two PostgreSQL databases (w4_data_cmp_a is the source, w4_data_cmp_b the target).
// Nothing here changes the databases: the specs that apply a script are in compare-apply.spec.ts.
import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import { dropDbs, group, openCompare, pick, resetDbs, row, rpc, runCompare, scan, seedConnections, setTheme, tick, type Conns } from './compare-helpers'
import { clickRail, railButton } from './rail'

test.describe.configure({ mode: 'serial' })

let c: Conns
test.beforeAll(() => resetDbs())
test.afterAll(() => dropDbs())
test.beforeEach(async ({ request }) => { c = await seedConnections(request) })

const SHOT = 'tests/e2e/__screenshots__'

test('compares two connections, filters, selects, and shows both sides with markers', async ({ page }) => {
  await page.goto('/')
  await clickRail(page, 'Compare schemas')
  await expect(page.getByText('Choose two schemas')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Run compare' })).toBeDisabled()
  await scan(page, 'empty compare')

  await pick(page, 'Source', 'cmp-a')
  await pick(page, 'Target', 'cmp-b')
  await expect(page.getByLabel('Source database')).toHaveValue('w4_data_cmp_a')
  await expect(page.getByLabel('Target schema')).toHaveValue('public')
  await runCompare(page)

  const summary = page.getByRole('status', { name: 'Summary' })
  await expect(summary).toContainText('+ 4 only in source')
  await expect(summary).toContainText('- 1 only in target')
  await expect(summary).toContainText('~ 2 changed')
  await expect(page.getByRole('list', { name: 'Notes' })).toContainText('cannot model')
  // four groups and seven items
  await expect(page.getByRole('tree', { name: 'Differences' }).getByRole('treeitem')).toHaveCount(11)
  for (const g of ['Tables', 'Views', 'Functions', 'Sequences']) await expect(group(page, g)).toBeVisible()

  // a sequence is compared only: it says so and cannot be selected
  const seq = row(page, 'ticket_seq')
  await expect(seq).toContainText('compared only')
  await expect(seq).not.toHaveAttribute('aria-checked', /.*/)
  await seq.click()
  await expect(page.getByRole('region', { name: /Details of ticket_seq/ })).toContainText('does not write changes for them yet')
  await seq.focus()
  await page.keyboard.press('Space')
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('0 selected')

  // filters
  await page.getByLabel('Filter by kind').selectOption('table')
  await expect(page.getByRole('tree', { name: 'Differences' }).getByRole('treeitem')).toHaveCount(4)
  await page.getByLabel('Filter by status').selectOption('removed')
  await expect(row(page, 'old_stuff')).toBeVisible()
  await expect(row(page, 'users')).toHaveCount(0)
  await page.getByLabel('Filter by status').selectOption('all')
  await page.getByLabel('Search differences').fill('POST')
  await expect(row(page, 'posts')).toBeVisible()
  await expect(row(page, 'users')).toHaveCount(0)
  await page.getByLabel('Search differences').fill('zzz')
  await expect(page.getByText('Nothing matches')).toBeVisible()
  await page.getByRole('button', { name: 'Clear filters' }).click()
  await expect(page.getByRole('tree', { name: 'Differences' }).getByRole('treeitem')).toHaveCount(11)

  // selection: one item, a group, all, none
  await expect(page.getByRole('button', { name: 'Generate script' })).toBeDisabled()
  await tick(row(page, 'users'))
  await expect(row(page, 'users')).toHaveAttribute('aria-checked', 'true')
  await expect(group(page, 'Tables')).toHaveAttribute('aria-checked', 'mixed')
  await expect(page.getByRole('button', { name: 'Generate script' })).toBeEnabled()
  await tick(group(page, 'Tables'))
  await expect(group(page, 'Tables')).toHaveAttribute('aria-checked', 'true')
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('3 selected')
  await tick(group(page, 'Tables'))
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('0 selected')
  await page.getByRole('button', { name: 'Select all' }).click()
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('6 selected')
  await expect(seq).not.toHaveAttribute('aria-checked', /.*/)
  await page.getByLabel('Filter by kind').selectOption('view')
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('6 selected, 4 hidden by filters')
  await page.getByLabel('Filter by kind').selectOption('all')
  await page.getByRole('button', { name: 'Select none' }).click()
  await expect(page.getByRole('status', { name: 'Selection' })).toHaveText('0 selected')

  // detail of a changed table: the added column is marked in text and with a background tint
  await row(page, 'users').click()
  const detail = page.getByRole('region', { name: 'Details of users' })
  await expect(detail).toContainText('1 difference')
  const nick = detail.locator('.cmp-cols.line[data-mark="added"]').filter({ hasText: 'nick' })
  await expect(nick).toHaveCount(1)
  await expect(nick.getByRole('img', { name: 'only in source' })).toHaveText('+')
  await expect(nick.locator('.cmp-cell').nth(0)).toHaveText('nick text')
  await expect(nick.locator('.cmp-cell').nth(1)).toHaveText('not present')
  await expect(detail.locator('.cmp-cols.line[data-mark="same"]').first()).toBeVisible()
  await expect(await nick.evaluate((el) => getComputedStyle(el).backgroundColor)).not.toBe('rgba(0, 0, 0, 0)')
  // a table only in the target
  await row(page, 'old_stuff').click()
  await expect(page.getByRole('region', { name: 'Details of old_stuff' }).locator('.cmp-cols.line[data-mark="removed"]').first().getByRole('img', { name: 'only in target' })).toHaveText('-')
  // a view and a function: the two CREATE texts side by side, line by line
  await row(page, 'v_posts').click()
  const vd = page.getByRole('region', { name: 'Details of v_posts' })
  await expect(vd.locator('.cmp-text .cmp-cols.line[data-mark="added"]').first()).toContainText('v_posts')
  // a view that differs on both sides: some lines are the same, the others are marked
  await row(page, 'v_emails').click()
  const ve = page.getByRole('region', { name: 'Details of v_emails' })
  await expect(ve.locator('.cmp-text .cmp-cols.line[data-mark="same"]').first()).toBeVisible()
  await expect(ve.locator('.cmp-text .cmp-cols.line:not([data-mark="same"])').first()).toBeVisible()
  await expect(ve.locator('.cmp-text .cmp-cols.line:not([data-mark="same"]) .cmp-mark').first()).toHaveText(/^[+~-]$/)
  await row(page, 'post_count(uid integer)').click()
  await expect(page.getByRole('region', { name: 'Details of post_count(uid integer)' }).locator('.cmp-text .cmp-cols.line[data-mark="added"]').first()).toBeVisible()

  // screenshots in both themes, then axe
  await row(page, 'users').click()
  await page.getByRole('button', { name: 'Select all' }).click()
  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme)
    await scan(page, `compare result ${theme}`)
    await page.screenshot({ path: `${SHOT}/compare-result-${theme}.png` })
  }
  await row(page, 'v_emails').click()
  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme)
    await scan(page, `text diff ${theme}`)
    await page.screenshot({ path: `${SHOT}/compare-textdiff-${theme}.png` })
  }
})

test('the list works from the keyboard: arrows, space, enter, left and right', async ({ page }) => {
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  await group(page, 'Tables').focus()
  await expect(group(page, 'Tables')).toBeFocused()
  await page.keyboard.press('ArrowDown')
  await expect(row(page, 'old_stuff')).toBeFocused() // items come sorted by key
  await page.keyboard.press('ArrowDown')
  await expect(row(page, 'posts')).toBeFocused()
  await page.keyboard.press('ArrowUp')
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('ArrowDown')
  await expect(row(page, 'users')).toBeFocused()
  await page.keyboard.press('Space')
  await expect(row(page, 'users')).toHaveAttribute('aria-checked', 'true')
  await page.keyboard.press('Space')
  await expect(row(page, 'users')).toHaveAttribute('aria-checked', 'false')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('region', { name: 'Details of users' })).toBeVisible()
  await expect(row(page, 'users')).toHaveAttribute('aria-selected', 'true')
  await page.keyboard.press('ArrowLeft') // from an item to its group
  await expect(group(page, 'Tables')).toBeFocused()
  await page.keyboard.press('ArrowLeft') // collapse
  await expect(group(page, 'Tables')).toHaveAttribute('aria-expanded', 'false')
  await expect(row(page, 'users')).toHaveCount(0)
  await page.keyboard.press('ArrowRight') // expand
  await expect(group(page, 'Tables')).toHaveAttribute('aria-expanded', 'true')
  await page.keyboard.press('Space') // a group: all of it
  await expect(group(page, 'Tables')).toHaveAttribute('aria-checked', 'true')
  await page.keyboard.press('End')
  await expect(row(page, 'ticket_seq')).toBeFocused()
  await page.keyboard.press('Home')
  await expect(group(page, 'Tables')).toBeFocused()
  // only one stop of the list is in the tab order
  await expect(page.locator('[role="tree"] [tabindex="0"]')).toHaveCount(1)
})

test('makes a script with risks, reviews it, saves it and copies it', async ({ page }) => {
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  await page.getByRole('button', { name: 'Select all' }).click()
  await expect(page.getByRole('radio', { name: 'Make target match source' })).toBeChecked()
  await page.getByRole('button', { name: 'Generate script' }).click()

  const review = page.getByRole('region', { name: 'Script review' })
  await expect(review).toContainText('Runs on')
  await expect(review.locator('.cmp-target')).toContainText('cmp-b')
  await expect(review.locator('.cmp-target')).toContainText('dev')
  await expect(review).toContainText('Runs in one transaction')
  await expect(review).toContainText('This plan removes data or objects')
  const steps = review.getByRole('list', { name: 'Statements' }).getByRole('listitem')
  await expect(steps.first()).toBeVisible()
  expect(await steps.count()).toBeGreaterThanOrEqual(7)
  await expect(review.getByRole('list', { name: /Risks of step/ }).getByText('Destructive', { exact: true }).first()).toBeVisible()
  await expect(review.locator('pre.sql', { hasText: 'DROP TABLE IF EXISTS "public"."old_stuff"' })).toBeVisible()
  await expect(review.locator('pre.sql', { hasText: 'CREATE TABLE "public"."posts"' })).toBeVisible()
  // the sequence has no plan and was never selected, so nothing is left out
  await expect(review.getByText(/left out of the script/)).toHaveCount(0)
  const apply = review.getByRole('button', { name: /^Apply \d+ statements to cmp-b$/ })
  await expect(apply).toBeEnabled()

  // changing the selection after the script was made: the script is old and Apply is off
  await page.getByRole('radio', { name: 'Make source match target' }).check()
  await expect(review).toContainText('Generate the script again')
  await expect(apply).toBeDisabled()
  await page.getByRole('radio', { name: 'Make target match source' }).check()
  await expect(review).not.toContainText('Generate the script again')
  await expect(apply).toBeEnabled()

  // save as a .sql file
  const [download] = await Promise.all([page.waitForEvent('download'), review.getByRole('button', { name: 'Save script' }).click()])
  expect(download.suggestedFilename()).toMatch(/^schema-compare-cmp-b-\d{4}-\d{2}-\d{2}\.sql$/)
  const path = await download.path()
  const text = readFileSync(path, 'utf8')
  expect(text).toContain('-- DBView schema compare')
  expect(text).toContain('-- Make target match source; the script runs on cmp-b')
  expect(text).toContain('DROP TABLE IF EXISTS "public"."old_stuff";')
  expect(text).toMatch(/-- Destructive: /)

  // copy
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await review.getByRole('button', { name: 'Copy script' }).click()
  await expect(review.getByRole('button', { name: 'Copied' })).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(text)

  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme)
    await scan(page, `script review ${theme}`)
    await page.screenshot({ path: `${SHOT}/compare-script-${theme}.png` })
  }

  // the other direction changes the source connection
  await page.getByRole('radio', { name: 'Make source match target' }).check()
  await page.getByRole('button', { name: 'Generate script' }).click()
  await expect(page.getByRole('region', { name: 'Script review' }).locator('.cmp-target')).toContainText('cmp-a')
  await expect(page.getByRole('region', { name: 'Script review' }).locator('pre.sql', { hasText: 'DROP' }).first()).toBeVisible()
})

test('a read-only target says why nothing can be applied', async ({ page, request }) => {
  await openCompare(page, 'cmp-a', 'cmp-b-readonly')
  await runCompare(page)
  await page.getByRole('button', { name: 'Select all' }).click()
  await page.getByRole('button', { name: 'Generate script' }).click()
  const plan = await rpc<{ plan: { approval: { verdict: string; reason?: string } } }>(request, 'DiffService.Plan', { source: { connectionId: c.a }, target: { connectionId: c.bReadOnly } })
  expect(plan.plan.approval.verdict).toBe('block')
  const review = page.getByRole('region', { name: 'Script review' })
  await expect(review.getByRole('alert')).toContainText('Apply is blocked')
  await expect(review.getByRole('alert')).toContainText(plan.plan.approval.reason ?? 'read-only')
  await expect(review.getByRole('button', { name: /^Apply / })).toBeDisabled()
  // the statements can still be read, saved and copied
  await expect(review.getByRole('button', { name: 'Save script' })).toBeEnabled()
  await page.screenshot({ path: `${SHOT}/compare-blocked-dark.png` })
})

test('a production target is shown prominently and asks for its name even for a safe plan', async ({ page, request }) => {
  await openCompare(page, 'cmp-a', 'cmp-b-prod')
  await runCompare(page)
  await tick(row(page, 'posts'))
  await page.getByRole('button', { name: 'Generate script' }).click()
  const review = page.getByRole('region', { name: 'Script review' })
  await expect(review.locator('.cmp-target.prod')).toContainText('cmp-b-prod')
  await expect(review.locator('.cmp-target.prod')).toContainText('production')
  await expect(review).not.toContainText('This plan removes data or objects')
  const apply = review.getByRole('button', { name: /^Apply \d+ statements? to cmp-b-prod$/ })
  await apply.click()
  const dlg = page.getByRole('dialog', { name: 'Apply to cmp-b-prod' })
  await expect(dlg).toContainText('production')
  const confirm = dlg.getByRole('button', { name: /^Apply \d+ statements? to cmp-b-prod$/ })
  await expect(confirm).toBeDisabled()
  await dlg.getByLabel(/Type cmp-b-prod to confirm/).fill('cmp-b')
  await expect(confirm).toBeDisabled()
  await dlg.getByLabel(/Type cmp-b-prod to confirm/).fill('cmp-b-prod')
  await expect(confirm).toBeEnabled()
  await page.screenshot({ path: `${SHOT}/compare-confirm-prod-dark.png` })
  await scan(page, 'confirm dialog')
  await page.keyboard.press('Escape')
  await expect(dlg).toHaveCount(0)
  // nothing was applied
  expect((await rpc<{ items: unknown[] }>(request, 'DiffService.Compare', { source: { connectionId: c.a }, target: { connectionId: c.b } })).items).toHaveLength(7)
})

test('different database families are refused with the core message and hint', async ({ page, request }) => {
  await openCompare(page, 'cmp-a', 'cmp-lite')
  await page.getByRole('button', { name: 'Run compare' }).click()
  const r = await request.post('/rpc/DiffService.Compare', { data: { source: { connectionId: c.a }, target: { connectionId: c.lite } } })
  expect(r.status()).toBe(422)
  const err = ((await r.json()) as { error: { code: string; message: string; hint?: string } }).error
  expect(err.code).toBe('NOT_SUPPORTED')
  const alert = page.getByRole('alert').filter({ hasText: err.message })
  await expect(alert).toBeVisible()
  if (err.hint) await expect(alert).toContainText(err.hint)
  await expect(page.getByRole('button', { name: 'Generate script' })).toHaveCount(0)
  await page.screenshot({ path: `${SHOT}/compare-not-supported-dark.png` })
})

test('two connections to the same database are the same, and swapping clears the result', async ({ page }) => {
  await openCompare(page, 'cmp-b', 'cmp-b-readonly')
  await runCompare(page)
  await expect(page.getByText('The schemas are the same')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Generate script' })).toHaveCount(0)

  await pick(page, 'Source', 'cmp-a')
  await runCompare(page)
  await expect(row(page, 'posts')).toBeVisible()
  await page.getByRole('button', { name: 'Swap source and target' }).click()
  await expect(page.getByLabel('Source connection').locator('option:checked')).toHaveText('cmp-b-readonly')
  await expect(page.getByLabel('Target connection').locator('option:checked')).toHaveText('cmp-a')
  await expect(page.getByText('Choose two schemas')).toBeVisible()
  await runCompare(page)
  // the other way round: posts is now only in the target
  await expect(row(page, 'posts')).toContainText('Only in target')
  await expect(page.getByRole('status', { name: 'Summary' })).toContainText('+ 1 only in source')
})

test('opens from the palette and from the explorer with the source preselected', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
  await page.keyboard.press('ControlOrMeta+k')
  await page.getByRole('combobox', { name: /command/i }).fill('Compare schemas')
  await page.getByRole('option', { name: /Compare schemas/ }).first().click()
  await expect(page.getByRole('tab', { name: 'Compare schemas' })).toBeVisible()
  await expect(await railButton(page, 'Compare schemas')).toHaveAttribute('aria-pressed', 'true')
  // a second call focuses the same tab
  await clickRail(page, 'Compare schemas')
  await expect(page.getByRole('tab', { name: 'Compare schemas' })).toHaveCount(1)

  const tree = page.getByRole('tree', { name: 'Explorer' })
  // (cmp-a is the first connection, so the palette tab already has it as source: the explorer entry uses cmp-b to open a second tab)
  await tree.getByRole('treeitem', { name: /cmp-b/ }).first().click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Compare schemas…' }).click()
  await expect(page.getByRole('tab', { name: 'Compare schemas' })).toHaveCount(2)
  await expect(page.getByLabel('Source connection').locator('visible=true').locator('option:checked')).toHaveText('cmp-b')
  await expect(page.getByLabel('Source database').locator('visible=true')).toHaveValue('w4_data_cmp_b')
})
