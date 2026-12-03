import { expect, test as base, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { startFakeModel, type FakeModel } from './fakeModel'
import { aiChip, aiPick, consoleWith, dropDb, editorText, ENGINES, ensureDb, openApp, seed, seedTables } from './work-helpers'
import { railButton } from './rail'

const KEY = 'sk-e2e-0123456789abcdef0123456789'
const test = base.extend<{ model: FakeModel }>({
  // eslint-disable-next-line no-empty-pattern
  model: async ({}, use) => { const m = await startFakeModel(); await use(m); await m.close() },
})
test.afterAll(() => dropDb(ENGINES.postgres))

async function addProvider(page: Page, model: FakeModel): Promise<void> {
  await page.getByRole('button', { name: 'AI assistant' }).click()
  await page.getByRole('button', { name: 'Add a provider' }).click()
  const dlg = page.getByRole('dialog', { name: 'AI providers' })
  await dlg.getByLabel('Name').fill('Local model')
  await dlg.getByLabel('Base URL').fill(model.url)
  await dlg.getByLabel('Default model').fill('gpt-x')
  await dlg.getByLabel('API key (write-only)').fill(KEY)
  await dlg.getByRole('button', { name: 'Save provider' }).click()
  await expect(dlg.getByTestId('provider-message')).toHaveText('Saved Local model.')
  await dlg.getByRole('button', { name: 'Done' }).click()
}

test('pin a table with @, put the answer into the editor, usage, rename and attachments', async ({ page, request, model }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  page.on('pageerror', (err) => console.log('PAGEERR', err.message.slice(0, 600)))
  await openApp(page)
  await page.getByRole('treeitem', { name: /Work/ }).first().click() // opens the connection: the tables for @ come from it
  await consoleWith(page, 'Work', 'select 1')
  await addProvider(page, model)
  await aiPick(page, 'Connection', 'Work')

  const box = page.getByLabel('Message')
  await box.pressSequentially('what is in @work_i')
  const list = page.getByRole('listbox', { name: 'Tables' })
  await expect(list.getByRole('option', { name: 'work_items' })).toBeVisible({ timeout: 20_000 })
  await box.press('Enter')
  await expect(page.getByRole('list', { name: 'Tables pinned to this question' })).toContainText('work_items')
  await expect(box).toHaveValue('what is in ')
  await expect(page.getByRole('button', { name: 'Attach' })).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Attach' })).toHaveAttribute('title', /not available/)

  await page.getByRole('button', { name: 'Send' }).click()
  const answer = page.getByRole('article', { name: 'Answer' }).last()
  await expect(answer).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  expect(model.requests.at(-1)?.body ?? '').toContain('work_items')
  await expect(page.getByTestId('ai-usage')).toContainText('tokens in')

  // the answer goes into the editor with a preview; nothing is run
  await answer.getByRole('button', { name: 'Put in the editor…' }).click()
  const dlg = page.getByRole('dialog', { name: 'Put the answer in the editor' })
  await expect(dlg.getByTestId('ai-diff')).toContainText('SELECT id, customer FROM orders LIMIT 5;')
  await expect(dlg.getByTestId('ai-diff')).toContainText('select 1')
  await dlg.getByRole('button', { name: 'Insert' }).click()
  await expect(editorText(page)).toContainText('SELECT id, customer FROM orders LIMIT 5;')

  for (const theme of ['light', 'dark'] as const) {
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme)
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
    expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `${theme} ai panel`).toEqual([])
    await page.screenshot({ path: `test-results-work/work-ai-${theme}.png` })
  }

  await page.getByRole('button', { name: 'Rename chat', exact: true }).click()
  const prompt = page.getByRole('dialog', { name: 'Rename chat' })
  await prompt.getByLabel('Title').fill('Items chat')
  await prompt.getByRole('button', { name: 'Rename' }).click()
  await page.getByRole('button', { name: 'Chat history' }).click()
  await expect(page.getByRole('list', { name: 'Chats' })).toContainText('Items chat')
})

test('@ lists the tables of the chosen connection although no console loaded them, and filters as you type', async ({ page, request, model }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page) // no console, no opened connection: nothing has loaded the table names yet
  await addProvider(page, model)
  await aiPick(page, 'Connection', 'Work')
  const box = page.getByLabel('Message')
  const list = page.getByRole('listbox', { name: 'Tables' })
  await box.pressSequentially('@')
  await expect(list.getByRole('option').first()).toBeVisible({ timeout: 20_000 }) // a bare @ offers the first tables
  await expect(list.getByRole('option', { name: 'work_items' })).toBeVisible()
  await box.pressSequentially('work_n')
  await expect(list.getByRole('option')).toHaveCount(1) // typing narrows the list
  await expect(list.getByRole('option', { name: 'work_nokey' })).toBeVisible()
  await box.press('Escape')
  await box.fill('')
  await box.pressSequentially('@zzz_no_such')
  await expect(list).toContainText('No table matches.')
})

test('the panel starts on the connection in use instead of "No connection"', async ({ page, request, model }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page)
  await page.getByRole('treeitem', { name: /Work/ }).first().click() // the connection in use
  await addProvider(page, model)
  await expect(aiChip(page, 'Connection')).toHaveText('Work')
  await aiPick(page, 'Connection', 'No connection') // a deliberate choice stays
  await page.getByRole('treeitem', { name: /Work/ }).first().click()
  await expect(aiChip(page, 'Connection')).toHaveText('No connection')
})

test('the full-page chat shares the panel store: history, search, pin, rename, delete, tables, SQL into a console', async ({ page, request, model }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page)
  await page.getByRole('treeitem', { name: /Work/ }).first().click()
  await addProvider(page, model)
  await page.getByRole('button', { name: 'AI assistant' }).click() // close the side panel: the page is the only chat on screen
  const chatButton = await railButton(page, 'Chat')
  await chatButton.click()
  const ws = page.getByRole('region', { name: 'AI workspace' })
  await expect(ws).toBeVisible()
  await expect(aiChip(ws, 'Connection')).toHaveText('Work')

  const box = ws.getByLabel('Message')
  await box.pressSequentially('what is in @work_i')
  await expect(ws.getByRole('listbox', { name: 'Tables' }).getByRole('option', { name: 'work_items' })).toBeVisible({ timeout: 20_000 })
  await box.press('Enter')
  await expect(ws.getByRole('button', { name: 'Attach' })).toHaveAttribute('title', /not available/)
  await ws.getByRole('button', { name: 'Send' }).click()
  await expect(ws.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  expect(model.requests.at(-1)?.body ?? '').toContain('work_items')

  // the chat is in the list on the left
  const list = ws.getByRole('list', { name: 'Chats' })
  await expect(list.getByRole('listitem')).toHaveCount(1, { timeout: 10_000 })
  await ws.getByRole('button', { name: /^Rename chat/ }).click()
  await page.getByRole('dialog', { name: 'Rename chat' }).getByLabel('Title').fill('Work items question')
  await page.getByRole('dialog', { name: 'Rename chat' }).getByRole('button', { name: 'Rename' }).click()
  await expect(list).toContainText('Work items question')
  await ws.getByRole('button', { name: /^Pin chat/ }).click()
  await expect(ws.getByRole('button', { name: /^Unpin chat/ })).toBeVisible()
  await ws.getByLabel('Search chats').fill('what is in')
  await expect(ws.getByRole('list', { name: 'Search results' })).toContainText('Work items question', { timeout: 10_000 })
  await ws.getByLabel('Search chats').fill('')

  // a result card puts the SQL into a console
  await ws.getByRole('article', { name: 'Answer' }).last().getByRole('button', { name: 'Open in new console' }).click()
  await expect(page.locator('[data-editor-state="ready"]:visible')).toBeVisible()
  await expect(editorText(page)).toContainText('SELECT id, customer FROM orders LIMIT 5;')

  // delete the chat from the list
  await chatButton.click()
  await page.getByRole('button', { name: /^Delete chat/ }).click()
  await expect(page.getByText('No saved chats yet.')).toBeVisible({ timeout: 10_000 })
  await page.evaluate(() => localStorage.removeItem('dbview.ai.pinnedChats'))
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
  expect(r.violations.map((v) => v.id + ': ' + v.nodes.map((n) => n.target.join(' ')).join(' | '))).toEqual([])
})

for (const theme of ['light', 'dark'] as const) {
  test(`the header is a compact strip of menus, keyboard and tooltips work (${theme})`, async ({ page, request, model }) => {
    const e = ENGINES.postgres
    ensureDb(e); seedTables(e)
    await page.emulateMedia({ colorScheme: theme })
    await request.post('/e2e/reset', { data: {} })
    await seed(request, e, 'Work')
    await openApp(page)
    await page.getByRole('treeitem', { name: /Work/ }).first().click()
    await addProvider(page, model)
    const panel = page.getByRole('complementary', { name: 'AI assistant' })
    const strip = panel.getByRole('group', { name: 'Chat settings' })
    await expect(panel.locator('select')).toHaveCount(1) // only the "what you want" picker of the composer is left
    await expect(strip.getByRole('button')).toHaveCount(3)
    expect((await strip.boundingBox())?.height ?? 999).toBeLessThan(48)

    // keyboard: open with Enter, move with the arrows, choose with Enter, focus comes back to the button
    await aiChip(panel, 'Mode').focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('menu', { name: 'Mode' })).toBeVisible()
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Enter')
    await expect(aiChip(panel, 'Mode')).toHaveText('Agent')
    await expect(aiChip(panel, 'Mode')).toBeFocused()
    await aiChip(panel, 'Mode').click()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('menu')).toHaveCount(0)
    await expect(aiChip(panel, 'Mode')).toBeFocused()

    // the model name is typed in a dialog; the provider is a radio of the same menu
    await aiPick(panel, 'Model', /^Model:/)
    const dlg = page.getByRole('dialog', { name: 'Model' })
    await dlg.getByLabel('Model name').fill('gpt-y')
    await dlg.getByRole('button', { name: 'Use' }).click()
    await expect(aiChip(panel, 'Model')).toHaveText('gpt-y')

    // tooltips carry the shortcuts (the defaults; they follow Settings > Shortcuts)
    await expect(panel.getByRole('button', { name: 'New chat' })).toHaveAttribute('title', /New chat \(.+\)/)
    await expect(page.getByRole('button', { name: 'Close chat' })).toHaveAttribute('title', /Close chat \(.*A\)/)
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'AI assistant' })).toHaveAttribute('title', /AI assistant \(.*A\)/)

    // a narrow panel (long names) must not push the strip out of the panel
    await aiPick(panel, 'Mode', /^Chat/)
    const box = await panel.boundingBox()
    const sb = await strip.boundingBox()
    expect((sb?.x ?? 0) + (sb?.width ?? 0)).toBeLessThanOrEqual((box?.x ?? 0) + (box?.width ?? 0) + 1)

    await page.screenshot({ path: `test-results-work/shots/ai-header-${theme}.png` })
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
    expect(r.violations.map((v) => v.id + ': ' + v.nodes.map((n) => n.target.join(' ')).join(' | '))).toEqual([])
    await aiChip(panel, 'Connection').click()
    await expect(page.getByRole('menu', { name: 'Connection' })).toBeVisible()
    await page.screenshot({ path: `test-results-work/shots/ai-header-menu-${theme}.png` })
    const r2 = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
    expect(r2.violations.map((v) => v.id + ': ' + v.nodes.map((n) => n.target.join(' ')).join(' | '))).toEqual([])
  })
}
