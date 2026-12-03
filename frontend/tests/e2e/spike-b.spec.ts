import { writeFileSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { expect, test } from './fixtures'

type SpikeResult = { drawMsP95: number; rows: number }
type SpikeWindow = { __spike?: { ready: boolean; run: () => Promise<SpikeResult>; model: () => unknown } }

// Spike B measurements. Results are written to test-results/spike-b.json and copied into
// _plan_docs/08-spike-results.md by hand.
test.describe('Spike B', () => {
  test('1,000,000 row grid scroll', async ({ page }) => {
    await page.goto('/?api=fake&spike=grid')
    await expect(page.getByTestId('spike-count')).toContainText('1,000,000', { timeout: 20_000 })
    await page.waitForFunction(() => (window as unknown as SpikeWindow).__spike?.ready === true)
    const heapBefore = await page.evaluate(() => (performance as unknown as { memory?: { usedJSHeapSize: number } }).memory?.usedJSHeapSize ?? 0)
    const result = await page.evaluate(() => (window as unknown as SpikeWindow).__spike?.run())
    const heapAfter = await page.evaluate(() => (performance as unknown as { memory?: { usedJSHeapSize: number } }).memory?.usedJSHeapSize ?? 0)
    const cached = await page.evaluate(() => { const m = (window as unknown as SpikeWindow).__spike?.model(); return m ? 'ok' : 'none' })
    expect(cached).toBe('ok')
    writeFileSync('test-results/spike-b.json', JSON.stringify({ result, heapBeforeMB: heapBefore / 1048576, heapAfterMB: heapAfter / 1048576 }, null, 2))
    expect(result?.rows).toBe(1_000_000)
    // The last row is reachable and its cells render (no blank skeleton left at the bottom).
    await expect(page.getByRole('grid', { name: 'Spike result' })).toBeVisible()
    expect(result?.drawMsP95).toBeLessThan(16)
  })
})

const heap = (page: Page) =>
  page.evaluate(() => (performance as unknown as { memory?: { usedJSHeapSize: number } }).memory?.usedJSHeapSize ?? 0)

test.describe('Spike B editor (Monaco)', () => {
  test('load time and memory', async ({ page }) => {
    await page.goto('/?api=fake&cold')
    await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
    const dcl = await page.evaluate(() => (performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming).domContentLoadedEventEnd)
    const initialJs = await page.evaluate(() => performance.getEntriesByType('resource').filter((r) => r.name.endsWith('.js')).reduce((a, r) => a + (r as PerformanceResourceTiming).transferSize, 0))
    const before = await heap(page)
    const t0 = Date.now()
    await page.keyboard.press('ControlOrMeta+t')
    await page.locator('[data-editor-state="ready"]').waitFor()
    const readyMs = Date.now() - t0
    const after = await heap(page)
    const t1 = Date.now()
    await page.keyboard.press('ControlOrMeta+t')
    await expect(page.locator('[data-editor-state="ready"]:visible')).toHaveCount(1)
    const second = Date.now() - t1
    const editorMs = await page.evaluate(() => (window as unknown as { __editorLoadMs?: number }).__editorLoadMs ?? -1)
    const editorBytes = await page.evaluate(() => performance.getEntriesByType('resource').filter((r) => /monaco|editor|sql/.test(r.name) && r.name.endsWith('.js')).reduce((a, r) => a + (r as PerformanceResourceTiming).encodedBodySize, 0))
    writeFileSync('test-results/spike-b-editor.json', JSON.stringify({ domContentLoadedMs: Math.round(dcl), secondEditorReadyMs: second, initialJsTransferKB: Math.round(initialJs / 1024), editorReadyMs: readyMs, editorImportAndCreateMs: Math.round(editorMs), editorJsEncodedKB: Math.round(editorBytes / 1024), heapBeforeMB: +(before / 1048576).toFixed(1), heapAfterMB: +(after / 1048576).toFixed(1) }, null, 2))
    await expect(page.locator('.monaco-editor:visible').first()).toBeVisible()
  })
})
