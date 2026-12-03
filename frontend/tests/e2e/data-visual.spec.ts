import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { command, dialog, dropTables, ENGINES, openApp, seed, tableMenu, waitTask, workDir } from './data-helpers'

// Every new screen in both themes: no serious accessibility violation, and a screenshot to look at.
test.describe.configure({ mode: 'serial' })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const pg = ENGINES.postgres
const THEMES = ['light', 'dark'] as const

async function theme(page: Page, t: (typeof THEMES)[number]): Promise<void> {
  await page.evaluate((v) => document.documentElement.setAttribute('data-theme', v), t)
}
async function check(page: Page, name: string): Promise<void> {
  for (const t of THEMES) {
    await theme(page, t)
    await page.screenshot({ path: `tests/e2e/__screenshots__/data-${name}-${t}.png` })
    const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()
    const bad = r.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
    expect(bad.map((v) => `${v.id}: ${v.nodes.slice(0, 2).map((n) => n.target.join(' ')).join(' | ')}`), `${name} (${t})`).toEqual([])
  }
}

test('designer, plan, import, export and tasks look right in both themes', async ({ page, request }) => {
  test.setTimeout(180_000)
  const dir = workDir('visual')
  const csv = join(dir, 'v.csv')
  writeFileSync(csv, `id,name,amount\n${Array.from({ length: 300 }, (_, i) => `${i + 1},n${i + 1},${i}.5`).join('\n')}\n`)
  dropTables(pg, ['vis_t', 'vis_new'])
  pg.sql('CREATE TABLE vis_t (id integer PRIMARY KEY, name varchar(40) NOT NULL, amount numeric(10,2), note text)')
  await seed(request, pg, 'visual')
  await openApp(page)

  await tableMenu(page, 'visual', 'vis_t', 'Design table…')
  const designer = page.getByTestId('designer')
  await expect(designer.getByTestId('column-row').first()).toBeVisible()
  await check(page, 'designer-columns')
  await designer.getByLabel('Column 3 name').fill('total')
  await designer.getByLabel('Column 4 remove').click()
  await designer.getByRole('tab', { name: 'SQL preview' }).click()
  await expect(designer.getByTestId('destructive')).toBeVisible()
  await check(page, 'designer-plan')

  await command(page, 'Import data…')
  const imp = dialog(page, 'Import data')
  await imp.getByLabel('File to import').fill(csv)
  await expect(imp.getByTestId('detected')).toBeVisible()
  await check(page, 'import-file')
  await imp.getByTestId('import-next').click()
  await imp.getByTestId('target-new').check()
  await check(page, 'import-target')
  await page.keyboard.press('Escape')

  await tableMenu(page, 'visual', 'vis_t', 'Export data…')
  await expect(dialog(page, 'Export data')).toBeVisible()
  await check(page, 'export')
  await page.keyboard.press('Escape')

  // a finished task for the panel
  await command(page, 'Run SQL file…')
  const sqlFile = join(dir, 'v.sql')
  writeFileSync(sqlFile, 'select 1;\nselect 2;\n')
  const rf = dialog(page, 'Run a SQL file')
  await rf.getByLabel('SQL file').fill(sqlFile)
  await check(page, 'runfile')
  await rf.getByTestId('start-run-file').click()
  await waitTask(request, (t) => t.kind === 'run-file' && t.state === 'succeeded', 'the run-file task finishes')
  await check(page, 'follower')
  await page.getByTestId('follower').getByRole('button', { name: 'Open in Tasks' }).click()
  await expect(dialog(page, 'Tasks')).toBeVisible()
  await check(page, 'tasks')
  dropTables(pg, ['vis_t', 'vis_new'])
})
