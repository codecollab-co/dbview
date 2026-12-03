#!/usr/bin/env node
// Smoke check of `make run-web`: opens the UI in headless Chromium, opens demo-pg, runs a query on the demo data and
// saves a screenshot (default .dbview-demo/web-check.png). Needs make run-web running, and Playwright from frontend/node_modules.
import { createRequire } from 'node:module'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const { chromium } = createRequire(join(root, 'frontend/package.json'))('@playwright/test')
const url = process.env.DEMO_WEB_URL ?? 'http://127.0.0.1:55460'
const out = process.argv[2] ?? join(root, '.dbview-demo/web-check.png')

const browser = await chromium.launch()
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
const problems = []
page.on('pageerror', (e) => problems.push(`page error: ${e.message}`))
try {
  await page.goto(url)
  await page.getByRole('navigation', { name: 'Main' }).waitFor({ timeout: 15000 })
  const tree = page.getByRole('tree', { name: 'Explorer' })
  // The tree opens some levels by itself (and remembers them), so click a node only when it is closed.
  const open = async (name) => {
    const node = tree.getByRole('treeitem', { name }).first()
    await node.waitFor({ timeout: 20000 })
    if ((await node.getAttribute('aria-expanded')) !== 'true') await node.click()
  }
  await open(/^demo-pg\s/)
  await open(/^demo$/)
  await open(/^shop/)
  await open(/^Tables/)
  await tree.getByRole('treeitem', { name: /^customers/ }).first().waitFor({ timeout: 20000 })
  await tree.getByRole('treeitem', { name: /^customers/ }).first().dblclick()
  await page.getByTestId('row-count').locator('visible=true').first().waitFor({ timeout: 20000 })
  const rows = await page.getByTestId('row-count').locator('visible=true').first().innerText()
  await page.screenshot({ path: out })
  console.log(`ok: demo-pg opened, customers shows "${rows.trim()}", screenshot ${out}`)
} catch (e) {
  await page.screenshot({ path: out }).catch(() => {})
  console.error(`FAILED: ${e.message}\nscreenshot ${out}`, problems.join('\n'))
  process.exitCode = 1
} finally {
  await browser.close()
}
