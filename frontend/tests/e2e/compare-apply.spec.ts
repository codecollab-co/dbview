// Schema compare applies a script for real: PostgreSQL databases w4_data_cmp_a (source) and w4_data_cmp_b (target) change here,
// so every test makes them again. Without a sequence in the source the two are the same after an apply.
import { expect, test, type Page } from '@playwright/test'
import { dropDbs, openCompare, resetDbs, row, runCompare, scan, seedConnections, setTheme, sqlA, sqlB } from './compare-helpers'

test.describe.configure({ mode: 'serial' })

test.beforeEach(async ({ request }) => {
  resetDbs({ sequence: false })
  await seedConnections(request)
})
test.afterAll(() => dropDbs())

const SHOT = 'tests/e2e/__screenshots__'
const has = (table: string): string => sqlB(`SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = '${table}'`)

async function generate(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'Select all' }).click()
  await page.getByRole('button', { name: 'Generate script' }).click()
  await expect(page.getByRole('region', { name: 'Script review' })).toBeVisible()
}

/** Opens the confirm dialog from the review and returns it. */
async function openConfirm(page: Page, connection: string) {
  await page.getByRole('region', { name: 'Script review' }).getByRole('button', { name: new RegExp(`^Apply \\d+ statements? to ${connection}$`) }).click()
  return page.getByRole('dialog', { name: `Apply to ${connection}` })
}

test('applies the script after the connection name is typed, then the schemas are the same', async ({ page }) => {
  expect(has('old_stuff')).toBe('1')
  expect(has('posts')).toBe('0')
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  await generate(page)

  const dlg = await openConfirm(page, 'cmp-b')
  await expect(dlg).toContainText('remove data or objects') // the plan drops old_stuff
  const apply = dlg.getByRole('button', { name: /^Apply \d+ statements to cmp-b$/ })
  await expect(apply).toBeDisabled()
  await dlg.getByLabel(/Type cmp-b to confirm/).fill('cmp-a')
  await expect(apply).toBeDisabled()
  await dlg.getByLabel(/Type cmp-b to confirm/).fill('cmp-b')
  await expect(apply).toBeEnabled()
  await apply.click()

  const result = page.getByRole('region', { name: 'Apply result' })
  await expect(result.getByRole('heading', { name: /^Applied \d+ statements$/ })).toBeVisible()
  await expect(result.getByRole('status')).toContainText('The schemas are now the same.')
  const steps = result.getByRole('list', { name: 'Results' }).getByRole('listitem')
  expect(await steps.count()).toBeGreaterThanOrEqual(7)
  await expect(result.locator('.chip.status.ok')).toHaveCount(await steps.count())
  await expect(result.locator('.chip.status.failed')).toHaveCount(0)

  // the target really changed
  expect(has('old_stuff')).toBe('0')
  expect(has('posts')).toBe('1')
  expect(sqlB(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'nick'`)).toBe('1')
  expect(sqlB(`SELECT to_regprocedure('post_count(integer)') IS NOT NULL`)).toBe('t')
  // and the list was compared again by itself
  await expect(page.getByText('The schemas are the same')).toBeVisible()
  await expect(page.getByRole('status', { name: 'Summary' })).toContainText('0 only in source')

  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme)
    await scan(page, `apply result ${theme}`)
    await page.screenshot({ path: `${SHOT}/compare-applied-${theme}.png` })
  }
})

test('a statement that fails is shown with its message, the rest is rolled back, and the compare runs again', async ({ page }) => {
  // The target already has a row, so a new NOT NULL column without a default cannot be added: only the database finds that out.
  sqlA('ALTER TABLE users ALTER COLUMN nick SET NOT NULL')
  sqlB("INSERT INTO users (email) VALUES ('x@example.com')")
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  await row(page, 'users').locator('.cmp-hit').click()
  await row(page, 'posts').locator('.cmp-hit').click()
  await page.getByRole('button', { name: 'Generate script' }).click()
  const dlg = await openConfirm(page, 'cmp-b')
  await dlg.getByRole('button', { name: /^Apply \d+ statements? to cmp-b$/ }).click()

  const result = page.getByRole('region', { name: 'Apply result' })
  await expect(result.getByRole('heading', { name: 'The apply stopped' })).toBeVisible()
  await expect(result.getByRole('alert').first()).toContainText(/.+/)
  await expect(result.locator('.chip.status.failed')).toHaveCount(1)
  await expect(result.locator('.chip.status.rolled_back')).not.toHaveCount(0)
  await expect(result).toContainText('rolled back')
  // nothing stayed: no posts table, the row is still there
  expect(has('posts')).toBe('0')
  expect(sqlB('SELECT count(*) FROM users')).toBe('1')
  // the compare after it shows that the schemas still differ
  await expect(result.getByRole('status')).toContainText('still differ')
  await expect(row(page, 'users')).toBeVisible()
  await page.screenshot({ path: `${SHOT}/compare-failed-dark.png` })
  await scan(page, 'failed apply')
})

test('a target that changed after the review is refused as a conflict and offers to compare again', async ({ page }) => {
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  await generate(page)
  // somebody else changes the target while the person reads the script
  // (a change to a selected item: a new table nobody selected would not change the plan, so the fingerprint would still fit)
  sqlB('ALTER TABLE users ADD COLUMN extra int')
  const dlg = await openConfirm(page, 'cmp-b')
  await dlg.getByLabel(/Type cmp-b to confirm/).fill('cmp-b')
  await dlg.getByRole('button', { name: /^Apply \d+ statements to cmp-b$/ }).click()

  const alert = page.getByRole('alert').filter({ hasText: 'The schemas changed since you reviewed the plan' })
  await expect(alert).toBeVisible()
  await expect(alert).toContainText('Nothing was applied')
  expect(has('posts')).toBe('0')
  expect(has('old_stuff')).toBe('1')
  await page.screenshot({ path: `${SHOT}/compare-conflict-dark.png` })
  await alert.getByRole('button', { name: 'Compare again' }).click()
  await row(page, 'users').click()
  await expect(page.getByRole('region', { name: 'Details of users' }).locator('.cmp-cols.line[data-mark="removed"]').filter({ hasText: 'extra' })).toHaveCount(1)
})
