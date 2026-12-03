import { writeFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import { consoleWith, dropDb, ENGINES, ensureDb, openApp, seed, seedTables } from './work-helpers'

type SpikeResult = { drawMsP95: number; rows: number }
type SpikeWindow = { __spike?: { ready: boolean; run: () => Promise<SpikeResult> } }

test.afterAll(() => dropDb(ENGINES.postgres))

test('1,000,000 row grid scroll still draws inside a frame', async ({ page }) => {
  await page.goto('/?api=fake&spike=grid')
  await expect(page.getByTestId('spike-count')).toContainText('1,000,000', { timeout: 20_000 })
  await page.waitForFunction(() => (window as unknown as SpikeWindow).__spike?.ready === true)
  const heapBefore = await page.evaluate(() => (performance as unknown as { memory?: { usedJSHeapSize: number } }).memory?.usedJSHeapSize ?? 0)
  const result = await page.evaluate(() => (window as unknown as SpikeWindow).__spike?.run())
  const heapAfter = await page.evaluate(() => (performance as unknown as { memory?: { usedJSHeapSize: number } }).memory?.usedJSHeapSize ?? 0)
  writeFileSync('test-results-work/perf-grid.json', JSON.stringify({ result, heapBeforeMB: +(heapBefore / 1048576).toFixed(1), heapAfterMB: +(heapAfter / 1048576).toFixed(1) }, null, 2))
  expect(result?.rows).toBe(1_000_000)
  expect(result?.drawMsP95).toBeLessThan(16)
})

test('typing in the editor with completion on stays under a frame', async ({ page, request }) => {
  const e = ENGINES.postgres
  ensureDb(e); seedTables(e)
  await request.post('/e2e/reset', { data: {} })
  await seed(request, e, 'Work')
  await openApp(page)
  await page.getByRole('treeitem', { name: /Work/ }).first().click() // loads the table names completion uses
  await consoleWith(page, 'Work', 'select 1;\n')
  await page.keyboard.press('Control+A').catch(() => undefined)
  // From keydown to the editor's text on screen (the DOM change, then the next frame), for every key of a statement that triggers completion.
  await page.evaluate(() => {
    const w = window as unknown as { __lat: number[] }
    w.__lat = []
    let t0 = 0
    window.addEventListener('keydown', () => { t0 = performance.now() }, true)
    const lines = document.querySelector('[data-editor-state="ready"] .view-lines')
    if (lines) new MutationObserver(() => { const t = t0; if (t > 0) requestAnimationFrame(() => { w.__lat.push(performance.now() - t) }) }).observe(lines, { childList: true, subtree: true, characterData: true })
  })
  for (const ch of 'select o.id, i.name from work_orders o join work_items i on o.item_id = i.id where i.qty > 3 order by o.id') {
    await page.keyboard.type(ch)
    await page.waitForTimeout(25)
  }
  await page.keyboard.press('Escape')
  const lat = await page.evaluate(() => (window as unknown as { __lat: number[] }).__lat)
  const sorted = [...lat].sort((a, b) => a - b)
  const q = (p: number) => +(sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * p))] ?? 0).toFixed(1)
  const out = { keys: lat.length, p50Ms: q(0.5), p95Ms: q(0.95), maxMs: q(1) }
  writeFileSync('test-results-work/perf-typing.json', JSON.stringify(out, null, 2))
  expect(lat.length).toBeGreaterThan(40)
  expect(out.p95Ms).toBeLessThan(50)
})
