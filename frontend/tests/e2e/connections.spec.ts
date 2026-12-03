import { expect, openApp, PG, realOnly, test } from './fixtures'

realOnly(test)

test('create, test and save a connection', async ({ page }) => {
  await openApp(page)
  await expect(page.getByRole('complementary', { name: 'Explorer' }).getByText('No connections yet')).toBeVisible()
  await page.getByRole('button', { name: 'New connection' }).first().click()
  await page.getByRole('button', { name: /^PostgreSQL/ }).click()
  const dlg = page.getByRole('dialog')

  // validation at the form edge
  await dlg.getByLabel('Name').fill('')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(dlg.getByText('Give the connection a name.')).toBeVisible()

  await dlg.getByLabel('Name').fill('Shop DB')
  await dlg.getByLabel('Host').fill(PG.host)
  await dlg.getByLabel('Port').fill(String(PG.port))
  await dlg.getByLabel('Database', { exact: true }).fill(PG.database)
  await dlg.getByLabel('User').fill(PG.user)

  // a wrong password fails at the authenticate step, with the step list
  await dlg.getByLabel('Password').fill('wrong-password')
  await dlg.getByRole('button', { name: 'Test connection' }).click()
  const report = dlg.getByTestId('test-report')
  await expect(report.getByRole('heading', { name: 'Connection test failed' })).toBeVisible()
  await expect(report.getByRole('list', { name: 'Test steps' }).getByRole('listitem').last()).toContainText(/auth|password/i)

  // the right one passes every step
  await dlg.getByLabel('Password').fill(PG.secret)
  await dlg.getByRole('button', { name: 'Test connection' }).click()
  await expect(report.getByRole('heading', { name: /^Connected/ })).toBeVisible()
  await expect(report.getByLabel('failed')).toHaveCount(0)

  await dlg.getByLabel('Environment').selectOption('prod')
  await dlg.getByRole('button', { name: 'Save connection' }).click()
  await expect(dlg).toBeHidden()
  const row = page.getByRole('treeitem', { name: /Shop DB/ })
  await expect(row).toBeVisible()
  await expect(row.getByText('prod')).toBeVisible()
})
