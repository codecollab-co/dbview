import { execFileSync } from 'node:child_process'
import AxeBuilder from '@axe-core/playwright'
import type { APIRequestContext, Page } from '@playwright/test'
import { expect, newConsole, openApp, pickConnection, realOnly, run, seedConnection, test as base } from './fixtures'
import { aiPick, consoleMenu } from './work-helpers'
import { startFakeModel, type FakeModel } from './fakeModel'
import { clickRail, rail, railButton } from './rail'

const KEY = 'sk-e2e-0123456789abcdef0123456789'
const test = base.extend<{ model: FakeModel }>({
  // eslint-disable-next-line no-empty-pattern
  model: async ({}, use) => { const m = await startFakeModel(); await use(m); await m.close() },
})
realOnly(test)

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

async function ask(page: Page, text: string): Promise<void> {
  await page.getByLabel('Message').fill(text)
  await page.getByRole('button', { name: 'Send' }).click()
}

test('provider keys are write-only and the provider can be tested', async ({ page, model }) => {
  await openApp(page)
  await page.getByRole('button', { name: 'AI assistant' }).click()
  await expect(page.getByText('No AI provider yet')).toBeVisible()
  await page.getByRole('button', { name: 'Add a provider' }).click()
  const dlg = page.getByRole('dialog', { name: 'AI providers' })
  await dlg.getByRole('button', { name: 'Save provider' }).click()
  await expect(dlg.getByText('Give the provider a name.')).toBeVisible()

  await dlg.getByLabel('Name').fill('Local model')
  await dlg.getByLabel('Base URL').fill(model.url)
  await dlg.getByLabel('Default model').fill('gpt-x')
  await dlg.getByLabel('API key (write-only)').fill(KEY)
  await dlg.getByRole('button', { name: 'Test connection' }).click()
  await expect(dlg.getByTestId('provider-models')).toContainText('gpt-x, gpt-y')
  expect(model.requests.some((r) => r.auth === `Bearer ${KEY}`)).toBe(true)

  // after saving, the key is gone from the form and from the page
  await expect(dlg.getByLabel('API key (write-only)')).toHaveValue('')
  await expect(dlg.getByLabel('API key (write-only)')).toHaveAttribute('placeholder', /A key is stored/)
  expect(await page.content()).not.toContain(KEY)
  await page.reload()
  await page.getByRole('button', { name: 'AI assistant' }).click()
  await page.getByRole('button', { name: 'AI providers' }).click()
  await page.getByRole('button', { name: /Local model/ }).click()
  await expect(page.getByLabel('API key (write-only)')).toHaveValue('')
  expect(await page.content()).not.toContain(KEY)

  // remove the key, then delete the provider
  await page.getByLabel('Remove the stored key').check()
  await page.getByRole('button', { name: 'Save provider' }).click()
  await expect(page.getByLabel('API key (write-only)')).toHaveAttribute('placeholder', 'Paste the key')
  await page.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByTestId('provider-message')).toContainText('Provider removed')
})

test('chat streams, shows what was sent, keeps history, and can be stopped', async ({ page, model }) => {
  await seedConnection(page.request)
  await openApp(page)
  await addProvider(page, model)
  await aiPick(page, 'Connection', 'Shop')
  await ask(page, 'Show me five orders')
  const answer = page.getByRole('article', { name: 'Answer' }).last()
  await expect(answer).toHaveAttribute('data-status', 'streaming')
  await expect(answer).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  await expect(answer.locator('pre').first()).toContainText('SELECT id, customer FROM orders LIMIT 5;')
  // proposals are never run: the panel only offers copy and a new console
  await expect(answer.getByRole('button', { name: 'Run' })).toHaveCount(0)

  await answer.getByRole('button', { name: 'What was sent' }).click()
  const sent = page.getByTestId('sent-text')
  await expect(sent).toContainText('Show me five orders')
  await expect(sent).not.toContainText(KEY)
  await page.keyboard.press('Escape')

  await answer.getByRole('button', { name: 'Open in new console' }).click()
  await expect(page.getByRole('tab', { name: /console/ }).last()).toBeVisible()
  await expect(page.locator('[data-editor-state="ready"]:visible .view-lines')).toContainText('SELECT id, customer FROM orders LIMIT 5;')

  // history and search
  await page.getByRole('button', { name: 'Chat history' }).click()
  await expect(page.getByRole('list', { name: 'Chats' }).getByRole('button', { name: 'Show me five orders', exact: true })).toBeVisible()
  await page.getByLabel('Search chats').fill('five orders')
  await expect(page.getByRole('list', { name: 'Search results' }).getByRole('button').first()).toBeVisible()
  await page.getByRole('list', { name: 'Search results' }).getByRole('button').first().click()
  await expect(page.getByRole('log', { name: 'Conversation' })).toContainText('Show me five orders')
  await page.getByRole('button', { name: 'Chat history' }).click()
  await page.getByLabel('Search chats').fill('')
  await page.getByRole('button', { name: /Delete chat/ }).first().click()
  await expect(page.getByText('No saved chats yet.')).toBeVisible()

  // stop a generation that never answers
  await page.getByRole('button', { name: 'New chat' }).click()
  await ask(page, '@@hang@@')
  await page.getByRole('button', { name: 'Stop' }).click()
  await expect(page.getByText('Stopped.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Send' })).toBeVisible()
})

test('explain, optimise and fix act on the editor and on a failed result', async ({ page, model }) => {
  await seedConnection(page.request)
  await openApp(page)
  await addProvider(page, model)
  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select * from no_such_table_xyz')
  await expect(page.getByTestId('results').getByRole('alert')).toBeVisible()

  await page.getByRole('button', { name: 'Fix with AI' }).first().click()
  await expect(page.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  await expect(page.getByRole('log', { name: 'Conversation' })).toContainText('This query failed')
  await page.getByRole('button', { name: 'What was sent' }).last().click()
  const sent = page.getByTestId('sent-text')
  await expect(sent).toContainText('no_such_table_xyz')
  await expect(sent).toContainText('NOT_FOUND: relation "no_such_table_xyz" does not exist')
  await page.keyboard.press('Escape')

  await run(page, 'select id from orders')
  await consoleMenu(page, 'AI actions', 'Explain with AI')
  await expect(page.getByRole('log', { name: 'Conversation' })).toContainText('Explain this query.')
  await expect(page.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  await consoleMenu(page, 'AI actions', 'Optimise with AI')
  await expect(page.getByRole('log', { name: 'Conversation' })).toContainText('Optimise this query')
  await expect(page.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', 'done', { timeout: 15_000 })
  await page.getByRole('button', { name: 'What was sent' }).last().click()
  await expect(page.getByTestId('sent-text')).toContainText('select id from orders')
})

/** The agent policy has no binding yet (app-api, contract 3.7), so the test sets it in the adapter's own database. */
async function allowAgentWrites(request: APIRequestContext, connectionId: string): Promise<void> {
  const health = (await (await request.get('/health')).json()) as { home: string }
  execFileSync('sqlite3', [`${health.home}/app.db`, `UPDATE connection SET agent_policy='write-with-approval' WHERE id='${connectionId}'`])
}

test('an agent write waits for a person: reject, then approve', async ({ page, model, request }) => {
  const id = await seedConnection(request)
  await allowAgentWrites(request, id)
  await openApp(page)
  await addProvider(page, model)
  await aiPick(page, 'Connection', 'Shop')
  await aiPick(page, 'Mode', /^Agent/)

  await ask(page, '@@agent@@ touch order 1')
  const card = page.getByRole('region', { name: /Approval request on Shop/ }).first()
  await expect(card).toBeVisible({ timeout: 15_000 })
  await expect(card).toContainText('UPDATE orders SET status = status WHERE id = 1')
  await expect(rail(page).getByRole('button', { name: 'More tools, 1 approval waiting' })).toBeVisible() // the badge shows although the group is folded
  // nothing approves it by itself
  await page.waitForTimeout(1500)
  await expect(card).toHaveAttribute('data-status', 'pending')
  await expect(card.getByRole('button', { name: 'Approve' })).toBeVisible()

  await card.getByRole('button', { name: 'Reject' }).click()
  await expect(card).toHaveAttribute('data-status', 'rejected')
  await expect(await railButton(page, 'Approvals')).toBeVisible()
  await expect(page.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', /done|failed/, { timeout: 15_000 })

  // a second request, approved from the approvals list
  await page.getByRole('button', { name: 'New chat' }).click()
  await ask(page, '@@agent@@ touch order 1 again')
  await expect(page.getByRole('button', { name: /^(More tools, 1 approval waiting|Approvals, 1 waiting)$/ }).first()).toBeVisible({ timeout: 15_000 })
  await clickRail(page, 'Approvals, 1 waiting')
  const list = page.getByRole('dialog', { name: 'Approvals' })
  await expect(list.getByRole('region', { name: /Approval request/ })).toHaveCount(2)
  await list.getByRole('region', { name: /Approval request/ }).filter({ has: page.getByRole('button', { name: 'Approve' }) }).getByRole('button', { name: 'Approve' }).click()
  await expect(list.getByText(/Approved and run|Approved/)).toBeVisible({ timeout: 15_000 })
})

test('accessibility: panel, providers, sent text and approvals in both themes', async ({ page, model, request }) => {
  const id = await seedConnection(request)
  await allowAgentWrites(request, id)
  await openApp(page)
  const scan = async (label: string) => {
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).exclude('.monaco-editor').analyze()
    expect(r.violations.map((v) => `${label}: ${v.id} ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(' | ')}`)).toEqual([])
  }
  await page.getByRole('button', { name: 'AI assistant' }).click()
  await page.getByRole('button', { name: 'Add a provider' }).click()
  await scan('providers dialog (new)')
  const dlg = page.getByRole('dialog', { name: 'AI providers' })
  await dlg.getByLabel('Name').fill('Local model')
  await dlg.getByLabel('Base URL').fill(model.url)
  await dlg.getByLabel('Default model').fill('gpt-x')
  await dlg.getByLabel('API key (write-only)').fill(KEY)
  await dlg.getByRole('button', { name: 'Test connection' }).click()
  await expect(dlg.getByTestId('provider-message')).toContainText('Connected')
  await scan('providers dialog (tested)')
  await dlg.getByRole('button', { name: 'Done' }).click()
  await aiPick(page, 'Connection', 'Shop')
  await aiPick(page, 'Mode', /^Agent/)
  await ask(page, '@@agent@@ touch order 1')
  await expect(page.getByRole('region', { name: /Approval request on Shop/ }).first()).toBeVisible({ timeout: 15_000 })
  for (const theme of ['light', 'dark'] as const) {
    await page.evaluate((th) => document.documentElement.setAttribute('data-theme', th), theme)
    await scan(`${theme} panel with an approval card`)
    await page.getByRole('button', { name: 'Chat history' }).click()
    await scan(`${theme} history`)
    await page.getByRole('button', { name: 'Chat history' }).click()
    await clickRail(page, 'Approvals, 1 waiting')
    await scan(`${theme} approvals`)
    await page.keyboard.press('Escape')
  }
  await page.getByRole('region', { name: /Approval request on Shop/ }).first().getByRole('button', { name: 'Reject' }).click()
  await expect(page.getByRole('article', { name: 'Answer' }).last()).toHaveAttribute('data-status', /done|failed/, { timeout: 15_000 })
  await page.getByRole('button', { name: 'What was sent' }).last().click()
  await scan('sent dialog')
})
