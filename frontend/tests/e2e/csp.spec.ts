import { expect, newConsole, openApp, pickConnection, realOnly, run, rowCount, seedConnection, test } from './fixtures'

realOnly(test)

// F13: the production page carries a Content-Security-Policy, and nothing the app does breaks it:
// the editor (with its worker), a query and the result grid must produce no violation.
test('the page has a Content-Security-Policy and the editor and a query still run under it', async ({ page, request }) => {
  await seedConnection(request)
  await page.addInitScript(() => {
    const seen: string[] = []
    ;(window as unknown as { __csp: string[] }).__csp = seen
    document.addEventListener('securitypolicyviolation', (e) => { seen.push(`${e.violatedDirective} ${e.blockedURI} ${e.sourceFile}:${e.lineNumber}:${e.columnNumber} ${e.sample}`) })
  })
  await openApp(page)
  const policy = await page.locator('meta[http-equiv="Content-Security-Policy"]').getAttribute('content')
  expect(policy).toContain("script-src 'self'")
  expect(policy).not.toContain("'unsafe-eval'")
  expect(policy).not.toMatch(/script-src[^;]*'unsafe-inline'/)

  await newConsole(page)
  await pickConnection(page, 'Shop')
  await run(page, 'select 1 as one')
  await expect(rowCount(page)).toContainText('1 row')
  expect(await page.evaluate(() => (window as unknown as { __csp: string[] }).__csp)).toEqual([])
})
