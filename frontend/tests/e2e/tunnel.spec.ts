import { execFileSync } from 'node:child_process'
import AxeBuilder from '@axe-core/playwright'
import { expect, newConsole, openApp, PG, pickConnection, run, test } from './fixtures'

const ssh = { 'tunnel.kind': 'ssh', 'tunnel.ssh.host': 'bastion.example.test', 'tunnel.ssh.port': '22', 'tunnel.ssh.user': 'me', 'tunnel.ssh.auth': 'agent' }
const viaSsh = { id: 'c-ssh', name: 'Via SSH', typeId: 'postgres', host: 'db.internal', port: 5432, database: 'd', user: 'u', hasSecret: true, environment: 'dev', mode: 'read-only', color: 'teal', tls: 'prefer', options: ssh }

// The fake core stands in for an SSH server that is not known yet; the real core needs a running sshd (tests/tunnel in the backend covers that).
test.describe('unknown SSH server (fake core)', () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript((c) => { if (!localStorage.getItem('dbview.fake.connections')) localStorage.setItem('dbview.fake.connections', JSON.stringify([c])) }, viaSsh)
  })

  test('opening a connection asks before trusting the server, then shows the tunnel state', async ({ page }) => {
    await openApp(page, '?api=fake')
    await page.getByRole('treeitem', { name: /Via SSH/ }).click()
    const dlg = page.getByRole('dialog', { name: 'Unknown SSH server' })
    await expect(dlg).toBeVisible()
    await expect(dlg.getByTestId('trust-host')).toHaveText('bastion.example.test:22')
    await expect(dlg.getByTestId('trust-type')).toHaveText('ssh-ed25519')
    await expect(dlg.getByTestId('trust-fingerprint')).toContainText('SHA256:')
    expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])

    // cancelling trusts nothing and the tree says why
    await dlg.getByRole('button', { name: 'Cancel' }).click()
    await expect(page.getByRole('treeitem', { name: 'orders' })).toHaveCount(0)

    await page.getByRole('treeitem', { name: /Via SSH/ }).click() // collapse
    await page.getByRole('treeitem', { name: /Via SSH/ }).click() // open again: retries the failed load
    await expect(page.getByRole('dialog', { name: 'Unknown SSH server' })).toBeVisible()
    await page.getByRole('button', { name: 'Trust and continue' }).click()
    await expect(page.getByRole('treeitem', { name: 'orders' })).toBeVisible()
    await expect(page.getByRole('img', { name: 'Tunnel up' }).first()).toBeVisible()
  })

  test('the connection form trusts a server in place and retests', async ({ page }) => {
    await openApp(page, '?api=fake')
    await page.getByRole('treeitem', { name: /Via SSH/ }).click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Edit connection…' }).click()
    const dlg = page.getByRole('dialog', { name: 'Edit Via SSH' })
    await expect(dlg.getByLabel('Connect through')).toHaveValue('ssh')
    await expect(dlg.getByLabel('SSH host')).toHaveValue('bastion.example.test')
    await expect(dlg.getByLabel(/SSH password or key passphrase/)).toHaveValue('') // write-only: never filled in
    await dlg.getByRole('button', { name: 'Test connection' }).click()
    await expect(dlg.getByTestId('trust-fingerprint')).toBeVisible()
    await dlg.getByRole('button', { name: 'Trust and continue' }).click()
    await expect(dlg.getByRole('heading', { name: /^Connected/ })).toBeVisible()
  })
})

test('tunnel settings are validated, saved with the connection, and the secret never comes back', async ({ page, request, real }) => {
  test.skip(!real, 'needs the adapter')
  await request.post('/e2e/reset', { data: {} })
  await openApp(page)
  await page.getByRole('button', { name: 'New connection' }).first().click()
  await page.getByRole('button', { name: /^PostgreSQL/ }).click()
  const dlg = page.getByRole('dialog')
  await dlg.getByLabel('Name').fill('Tunnelled')
  await dlg.getByLabel('Host').fill('db.internal')
  await dlg.getByLabel('Port').fill(String(PG.port))
  await dlg.getByText('SSH tunnel and cloud tunnels').click()
  await dlg.getByLabel('Connect through').selectOption('ssh')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(dlg.getByText('Enter ssh host.')).toBeVisible()
  await expect(dlg.getByText('Enter ssh user.')).toBeVisible()

  await dlg.getByLabel('SSH host').fill('bastion.example.test')
  await dlg.getByLabel('SSH port (optional)').fill('99999')
  await dlg.getByLabel('SSH user').fill('me')
  await dlg.getByLabel('Login with').selectOption('password')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(dlg.getByText('SSH port must be a number from 1 to 65535.')).toBeVisible()
  await dlg.getByLabel('SSH port (optional)').fill('22')
  await dlg.getByLabel(/SSH password or key passphrase/).fill('tunnel-secret-e2e')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(dlg).toBeHidden()

  const list = (await (await request.post('/rpc/ConnectionService.ListConnections', { data: {} })).json()) as { items: { id: string; options?: Record<string, string> }[] }
  const saved = list.items[0]
  expect(saved?.options).toMatchObject({ 'tunnel.kind': 'ssh', 'tunnel.ssh.host': 'bastion.example.test', 'tunnel.ssh.port': '22', 'tunnel.ssh.user': 'me', 'tunnel.ssh.auth': 'password' })
  expect(JSON.stringify(list)).not.toContain('tunnel-secret-e2e')

  await page.getByRole('treeitem', { name: /Tunnelled/ }).click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Edit connection…' }).click()
  await expect(page.getByLabel('SSH host')).toHaveValue('bastion.example.test')
  await expect(page.getByLabel(/SSH password or key passphrase/)).toHaveValue('')
  await expect(page.getByLabel(/SSH password or key passphrase/)).toHaveAttribute('placeholder', 'Leave empty to keep the saved one')
})

// A real OpenSSH server in Docker (the backend's test image, on an ephemeral host port) in front of the UI test database.
test.describe('real SSH server', () => {
  let sshPort = 0
  const docker = (...args: string[]): string => execFileSync('docker', args, { encoding: 'utf8' }).trim()
  test.beforeAll(() => {
    try { docker('image', 'inspect', 'dbview-test-sshd') } catch { return }
    docker('rm', '-f', 'dbview-ui-ssh').toString()
    docker('run', '-d', '--name', 'dbview-ui-ssh', '-p', '127.0.0.1::22', '-e', 'AUTHORIZED_KEY=', 'dbview-test-sshd')
    sshPort = Number(docker('port', 'dbview-ui-ssh', '22/tcp').split(':').pop())
  })
  test.afterAll(() => { try { docker('rm', '-f', 'dbview-ui-ssh') } catch { /* never started */ } })

  test('trust the server once, open through the tunnel and see the tunnel up', async ({ page, request, real }) => {
    test.skip(!real || sshPort === 0, 'needs the adapter and the dbview-test-sshd image')
    await request.post('/e2e/reset', { data: {} })
    await expect.poll(async () => { try { return docker('exec', 'dbview-ui-ssh', 'true') === '' } catch { return false } }).toBe(true)
    await new Promise((r) => setTimeout(r, 1000))
    const saved = await request.post('/rpc/ConnectionService.SaveConnection', { data: {
      connection: { name: 'Over SSH', typeId: 'postgres', host: 'host.docker.internal', port: PG.port, database: PG.database, user: PG.user, mode: 'full', environment: 'dev', color: 'teal',
        options: { 'tunnel.kind': 'ssh', 'tunnel.ssh.host': '127.0.0.1', 'tunnel.ssh.port': String(sshPort), 'tunnel.ssh.user': 'tester', 'tunnel.ssh.auth': 'password' } },
      secret: PG.secret } })
    const id = ((await saved.json()) as { id: string }).id
    await request.post('/rpc/ConnectionService.SetTunnelSecret', { data: { connectionId: id, secret: 'tunnel-test-pw' } })

    await openApp(page)
    await page.getByRole('treeitem', { name: /Over SSH/ }).click()
    const dlg = page.getByRole('dialog', { name: 'Unknown SSH server' })
    await expect(dlg.getByTestId('trust-host')).toHaveText(`127.0.0.1:${sshPort}`)
    await expect(dlg.getByTestId('trust-type')).toHaveText(/^(ssh|ecdsa)-/)
    await expect(dlg.getByTestId('trust-fingerprint')).toHaveText(/^SHA256:/)
    await dlg.getByRole('button', { name: 'Trust and continue' }).click()
    await expect(page.getByRole('treeitem', { name: 'orders' })).toBeVisible({ timeout: 20_000 })
    await expect(page.getByRole('img', { name: 'Tunnel up' }).first()).toBeVisible()

    await newConsole(page)
    await pickConnection(page, 'Over SSH')
    await run(page, 'select count(*) as n from users')
    await expect(page.getByTestId('results').getByRole('grid')).toBeVisible()
  })
})
