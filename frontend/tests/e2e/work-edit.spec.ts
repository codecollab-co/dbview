import { expect, test, type Page } from '@playwright/test'
import { dropDb, ENGINE_LIST, ensureDb, gotoCell, openApp, openTable, seed, seedTables, type Engine } from './work-helpers'

test.describe.configure({ mode: 'serial' })
test.afterAll(() => { for (const e of ENGINE_LIST) dropDb(e) })

const bar = (page: Page) => page.getByTestId('edit-bar')
const tools = (page: Page) => page.getByRole('toolbar', { name: 'Result tools' })
const pending = (page: Page) => page.getByTestId('pending-count')

/** Types a value into the focused cell of the grid. */
async function setCell(page: Page, table: string, row: number, col: number, colName: string, value: string): Promise<void> {
  await gotoCell(page, table, row, col)
  await page.keyboard.press('Enter')
  await page.getByLabel(`Edit ${colName}`).fill(value)
  await page.keyboard.press('Enter')
}

async function startEditing(page: Page, e: Engine, mode: 'read-only' | 'ask' | 'full', request: Parameters<typeof seed>[0], table = 'work_items'): Promise<void> {
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work', mode)
  await openApp(page)
  await openTable(page, 'Work', table)
}

for (const e of ENGINE_LIST) {
  test.describe(`editing on ${e.label}`, () => {
    test.beforeAll(() => ensureDb(e))
    test.beforeEach(() => seedTables(e))

    test('edit, preview with match counts, commit, add and delete rows', async ({ page, request }) => {
      await startEditing(page, e, 'full', request)
      await expect(tools(page).getByRole('button', { name: 'Submit changes' })).toBeDisabled() // nothing pending yet
      await setCell(page, 'work_items', 0, 1, 'name', 'renamed-1') // a double click or Enter opens the edit session by itself
      await expect(pending(page)).toHaveText('1 pending')

      await tools(page).getByRole('button', { name: 'Preview changes' }).click()
      const dlg = page.getByRole('dialog', { name: 'Preview changes' })
      await expect(dlg.getByTestId('preview-sql')).toContainText('renamed-1')
      await expect(dlg.getByTestId('preview-matches')).toContainText('1 of 1 row')
      await dlg.getByRole('button', { name: 'Cancel' }).click()
      expect(e.sql('select name from work_items where id = 1')).toBe('item-1') // nothing written yet

      await tools(page).getByRole('button', { name: 'Add row' }).click()
      await expect(pending(page)).toHaveText('2 pending')
      await expect(page.getByRole('grid', { name: 'work_items data' })).toBeFocused() // the new row has the focus
      await page.keyboard.press('ArrowRight') // the new row has the focus on its first column
      await page.keyboard.press('Enter')
      await page.getByLabel('Edit name').fill('added-row')
      await page.keyboard.press('Enter')
      await gotoCell(page, 'work_items', 1, 0)
      await tools(page).getByRole('button', { name: 'Delete rows' }).click()
      await expect(pending(page)).toHaveText('3 pending')

      await tools(page).getByRole('button', { name: 'Submit changes' }).click()
      await page.getByRole('dialog', { name: 'Preview changes' }).getByRole('button', { name: 'Commit' }).click()
      await expect(page.getByText('Committed 3 changes')).toBeVisible()
      expect(e.sql('select name from work_items where id = 1')).toBe('renamed-1')
      expect(e.sql('select count(*) from work_items where id = 2')).toBe('0')
      expect(e.sql(`select count(*) from work_items where name = 'added-row'`)).toBe('1')
      e.sql(`update work_items set name = 'item-1' where id = 1`)
    })

    test('discard rolls nothing into the database; undo and redo', async ({ page, request }) => {
      await startEditing(page, e, 'full', request)
      await setCell(page, 'work_items', 2, 1, 'name', 'never-written')
      await expect(pending(page)).toHaveText('1 pending')
      await bar(page).getByRole('button', { name: 'Undo' }).click()
      await expect(pending(page)).toHaveCount(0)
      await bar(page).getByRole('button', { name: 'Redo' }).click()
      await expect(pending(page)).toHaveText('1 pending')
      await tools(page).getByRole('button', { name: 'Revert changes' }).click()
      await expect(pending(page)).toHaveCount(0)
      await expect(bar(page)).toHaveCount(0)
      expect(e.sql('select name from work_items where id = 3')).toBe('item-3')
    })

    test('a row that changed behind the edit is a conflict and nothing is written', async ({ page, request }) => {
      await startEditing(page, e, 'full', request)
      await setCell(page, 'work_items', 4, 1, 'name', 'mine')
      e.sql(`update work_items set name = 'theirs' where id = 5`)
      await tools(page).getByRole('button', { name: 'Preview changes' }).click()
      const dlg = page.getByRole('dialog', { name: 'Preview changes' })
      await expect(dlg.getByRole('list', { name: 'Changes to write' })).toContainText('row not found')
      await expect(dlg.getByRole('button', { name: 'Commit' })).toBeDisabled()
      await dlg.getByRole('button', { name: 'Cancel' }).click()
      expect(e.sql('select name from work_items where id = 5')).toBe('theirs')
      e.sql(`update work_items set name = 'item-5' where id = 5`)
    })

    test('a read-only connection blocks editing and says why', async ({ page, request }) => {
      await startEditing(page, e, 'read-only', request)
      const add = tools(page).getByRole('button', { name: 'Add row' })
      await expect(add).toBeDisabled()
      await expect(add).toHaveAttribute('title', /read-only/)
      await gotoCell(page, 'work_items', 0, 1)
      await page.keyboard.press('Enter') // no cell editor opens on a read-only connection
      await expect(page.getByLabel('Edit name')).toHaveCount(0)
    })

    test('a table without a key asks for the key columns', async ({ page, request }) => {
      await startEditing(page, e, 'full', request, 'work_nokey')
      await tools(page).getByRole('button', { name: 'Add row' }).click() // opens the edit session; a table without a key asks for the key columns
      const picker = page.getByRole('group', { name: 'Choose the key columns' })
      await expect(picker).toBeVisible()
      await picker.getByLabel('a', { exact: true }).check()
      await picker.getByLabel(/may match more than one row/).check()
      await picker.getByRole('button', { name: 'Use these columns' }).click()
      await expect(bar(page)).toContainText('Rows are found by a') // the pending new row keeps the note on screen
    })
  })
}
