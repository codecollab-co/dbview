// 300 differences stay smooth: select all, filter and keyboard movement over a list of 300+ rows.
import { expect, test } from '@playwright/test'
import { dropDbs, openCompare, resetDbs, row, runCompare, seedConnections, sqlA } from './compare-helpers'

test.beforeAll(() => {
  resetDbs({ sequence: false })
  sqlA(`DO $$ BEGIN FOR i IN 1..300 LOOP EXECUTE format('CREATE TABLE t_%s (id int PRIMARY KEY, v text)', lpad(i::text, 3, '0')); END LOOP; END $$`)
})
test.afterAll(() => dropDbs())

test('a list of 300 tables selects, filters and moves quickly', async ({ page, request }) => {
  await seedConnections(request)
  await openCompare(page, 'cmp-a', 'cmp-b')
  await runCompare(page)
  const tree = page.getByRole('tree', { name: 'Differences' })
  await expect(tree.getByRole('treeitem').first()).toBeVisible()
  await expect(page.getByRole('status', { name: 'Summary' })).toContainText('+ 303 only in source')

  const timed = async (what: string, act: () => Promise<void>, done: () => Promise<void>, limitMs: number) => {
    const t0 = Date.now()
    await act()
    await done()
    const ms = Date.now() - t0
    console.log(`${what}: ${ms} ms`)
    expect(ms, what).toBeLessThan(limitMs)
  }
  await timed('select all', () => page.getByRole('button', { name: 'Select all' }).click(), () => expect(page.getByRole('status', { name: 'Selection' })).toHaveText('306 selected'), 1500)
  await timed('select none', () => page.getByRole('button', { name: 'Select none' }).click(), () => expect(page.getByRole('status', { name: 'Selection' })).toHaveText('0 selected'), 1500)
  await timed('filter', () => page.getByLabel('Search differences').fill('t_29'), () => expect(tree.getByRole('treeitem')).toHaveCount(11), 1500)
  await page.getByLabel('Search differences').fill('')
  // keyboard over the long list: End goes to the last row, which scrolls into view
  await tree.getByRole('treeitem').first().focus()
  await timed('end key', () => page.keyboard.press('End'), () => expect(tree.getByRole('treeitem').last()).toBeFocused(), 1500)
  await expect(row(page, 'users')).toHaveCount(1)
})
