import { expect, test, type Page } from '@playwright/test'
import { group, node, openApp, pgConn, rpc, seed, tree } from './nav-helpers'

test.beforeEach(async ({ request }) => {
  const r = await request.get('/health')
  test.skip(!r.ok(), 'the nav e2e adapter is not running')
  await request.post('/e2e/reset', { data: {} })
})

const menu = (page: Page) => page.getByRole('menu')
async function newGroup(page: Page, name: string): Promise<void> {
  await page.getByRole('button', { name: 'New group' }).click()
  await page.getByLabel('Group name').fill(name)
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(group(page, name)).toBeVisible()
}

test.describe('connection groups', () => {
  test('create, rename, colour, collapse (kept across a reload), delete', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await newGroup(page, 'Work')
    await expect(group(page, 'Work')).toContainText('0')
    await expect(page.getByText('No connections in this group')).toBeVisible()

    await group(page, 'Work').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Rename group…' }).click()
    await page.getByLabel('Group name').fill('Client work')
    await page.getByRole('button', { name: 'Rename' }).click()
    await expect(group(page, 'Client work')).toBeVisible()

    await group(page, 'Client work').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Colour' }).click()
    await menu(page).getByRole('menuitemradio', { name: 'green' }).click()
    const groups = await rpc<{ items: { name: string; color: string; collapsed: boolean }[] }>(request, 'ConnectionService.ListGroups')
    expect(groups.items.find((g) => g.name === 'Client work')?.color).toBe('green')

    await group(page, 'Client work').click() // open → collapsed toggles
    await expect(group(page, 'Client work')).toHaveAttribute('aria-expanded', 'false')
    await page.reload()
    await expect(group(page, 'Client work')).toHaveAttribute('aria-expanded', 'false')
    await group(page, 'Client work').click()
    await expect(group(page, 'Client work')).toHaveAttribute('aria-expanded', 'true')

    await group(page, 'Client work').click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Delete group…' }).click()
    await page.getByRole('button', { name: 'Delete group' }).click()
    await expect(group(page, 'Client work')).toHaveCount(0)
    await expect(node(page, /^Alpha/)).toBeVisible() // its connections stay
  })

  test('move a connection into a group from the menu, then out again', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await newGroup(page, 'Work')
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Move to group' }).click()
    await menu(page).getByRole('menuitemradio', { name: 'Work' }).click()
    await expect(group(page, 'Work')).toContainText('1')
    await expect(node(page, /^Alpha/)).toHaveAttribute('aria-level', '2')
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Move to group' }).click()
    await menu(page).getByRole('menuitemradio', { name: 'No group' }).click()
    await expect(node(page, /^Alpha/)).toHaveAttribute('aria-level', '1')
  })

  test('drag a connection onto a group, and drag groups to reorder', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await newGroup(page, 'One')
    await newGroup(page, 'Two')
    await node(page, /^Alpha/).dragTo(group(page, 'Two'))
    await expect(group(page, 'Two')).toContainText('1')
    await expect(node(page, /^Alpha/)).toHaveAttribute('aria-level', '2')
    const order = async () => (await tree(page).locator('[data-kind="group"]').allInnerTexts()).map((t) => t.replace(/\d+$/, '').trim())
    expect(await order()).toEqual(['One', 'Two'])
    await group(page, 'Two').dragTo(group(page, 'One'))
    await expect.poll(order).toEqual(['Two', 'One'])
    const g = await rpc<{ items: { name: string }[] }>(request, 'ConnectionService.ListGroups')
    expect(g.items.map((x) => x.name)).toEqual(['Two', 'One'])
  })

  test('duplicate copies the saved password: the copy opens without asking', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Duplicate connection…' }).click()
    await expect(page.getByRole('dialog', { name: /^Edit Copy of Alpha/ })).toBeVisible()
    await page.getByRole('button', { name: 'Save connection' }).click()
    await expect(node(page, /^Copy of Alpha/)).toBeVisible()
    await expect(node(page, 'w4_nav')).toBeVisible() // Save opened it and it connected: the password came along
  })

  test('colour of a connection from its menu', async ({ page, request }) => {
    const id = await seed(request, pgConn('Alpha'))
    await openApp(page)
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Colour' }).click()
    await menu(page).getByRole('menuitemradio', { name: 'pink' }).click()
    const list = await rpc<{ items: { id: string; color: string }[] }>(request, 'ConnectionService.ListConnections')
    expect(list.items.find((c) => c.id === id)?.color).toBe('pink')
  })
})

test.describe('connection dialog', () => {
  test('watermark shows behind the tabs of that connection and stays after a reload', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'), { environment: 'prod' })
    await openApp(page)
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Watermark text…' }).click()
    await page.getByLabel(/Text shown faintly/).fill('PRODUCTION')
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await node(page, /^Alpha/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'New console' }).click()
    await expect(page.getByTestId('watermark')).toHaveText('PRODUCTION')
    await page.waitForTimeout(1200)
    await page.reload()
    await expect(page.getByTestId('watermark')).toHaveText('PRODUCTION')
  })

  test('new connection: group, credential kind, driver options and watermark fields exist', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await newGroup(page, 'Work')
    await page.getByRole('button', { name: 'New connection' }).click()
    await page.getByRole('button', { name: /^PostgreSQL/ }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByLabel('Group').selectOption({ label: 'Work' })
    await expect(dlg.getByLabel('Authentication')).toBeVisible()
    await dlg.getByLabel('Authentication').selectOption({ label: 'AWS RDS IAM login' })
    await expect(dlg.getByLabel(/AWS profile/)).toBeVisible()
    await dlg.getByText('Advanced options').click()
    await expect(dlg.getByRole('button', { name: 'Add an option' })).toBeVisible()
    await dlg.getByText('Colour and watermark').click()
    await expect(dlg.getByLabel(/Watermark text/)).toBeVisible()
  })

  test('SQLite shows a file path, not host and port', async ({ page, request }) => {
    await seed(request, pgConn('Alpha'))
    await openApp(page)
    await page.getByRole('button', { name: 'New connection' }).click()
    await page.getByRole('button', { name: /^SQLite/ }).click()
    const dlg = page.getByRole('dialog')
    await expect(dlg.getByLabel('Database file')).toBeVisible()
    await expect(dlg.getByLabel('Host')).toHaveCount(0)
    await expect(dlg.getByText('SSH tunnel and cloud tunnels')).toHaveCount(0)
  })

  test('F8: after the tunnel settings change, the saved tunnel password is not reused and the form says so', async ({ page, request }) => {
    const id = await seed(request, pgConn('Via SSH'), { options: { 'tunnel.kind': 'ssh', 'tunnel.ssh.host': '127.0.0.1', 'tunnel.ssh.port': '2222', 'tunnel.ssh.user': 'me', 'tunnel.ssh.auth': 'password' } })
    await rpc(request, 'ConnectionService.SetTunnelSecret', { connectionId: id, secret: 'bastion-pw' })
    await openApp(page)
    await node(page, /^Via SSH/).click({ button: 'right' })
    await menu(page).getByRole('menuitem', { name: 'Edit connection…' }).click()
    const dlg = page.getByRole('dialog', { name: 'Edit Via SSH' })
    await expect(dlg.getByText(/tunnel settings changed/)).toHaveCount(0)
    await dlg.getByLabel(/SSH host/).fill('127.0.0.2')
    await expect(dlg.getByText(/tunnel settings changed/)).toBeVisible()
    await dlg.getByLabel(/SSH password or key passphrase/).fill('typed-not-saved')
    await expect(dlg.getByText(/tunnel settings changed/)).toHaveCount(0)
  })
})
