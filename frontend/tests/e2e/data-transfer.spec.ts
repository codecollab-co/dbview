import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { command, dialog, dropTables, ENGINE_LIST, ENGINES, killAdapter, openApp, reseed, seed, startAdapter, tableMenu, tasks, waitTask, workDir, type Engine } from './data-helpers'

// Import, export, tasks and SQL files against the real core and real databases.
test.describe.configure({ mode: 'serial' })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const follower = (page: Page) => page.getByTestId('follower')
const ROWS = 100_000

function writeCsv(path: string, rows: number): void {
  const lines = ['id,name,amount,created']
  for (let i = 1; i <= rows; i++) lines.push(`${i},item ${i},${(i % 1000) + 0.25},2026-01-${String((i % 28) + 1).padStart(2, '0')} 10:00:00`)
  writeFileSync(path, `${lines.join('\n')}\n`)
}

/** Walks the import wizard for `file` into a new table and waits for the task to end. */
async function importNew(page: Page, file: string, table: string, opts: { bulk?: boolean } = {}): Promise<void> {
  await command(page, 'Import data…')
  const dlg = dialog(page, 'Import data')
  await dlg.getByLabel('File to import').fill(file)
  await expect(dlg.getByTestId('detected')).toContainText('csv')
  await dlg.getByTestId('import-next').click()
  await dlg.getByTestId('target-new').check()
  await dlg.getByLabel('Table name').fill(table)
  await dlg.getByTestId('reviewed').check()
  await dlg.getByTestId('apply').click()
  await expect(dlg.getByRole('table', { name: 'Column mapping' })).toBeVisible()
  await dlg.getByTestId('import-next').click()
  if (opts.bulk) await dlg.getByTestId('bulk').check()
  await dlg.getByTestId('import-next').click()
  await expect(dlg.getByRole('table', { name: 'Cast report' })).toBeVisible()
  await dlg.getByTestId('start-import').click()
  await expect(follower(page).getByTestId('follower-state')).toHaveText('Done', { timeout: 150_000 })
}

for (const e of ENGINE_LIST) {
  test(`export ${ROWS.toLocaleString('en-US')} rows and import them again (${e.label})`, async ({ page, request }) => {
    test.setTimeout(300_000)
    const dir = workDir(`roundtrip-${e.id}`)
    const [a, b] = [`rt_src`, `rt_back`]
    dropTables(e, [a, b])
    const src = join(dir, 'source.csv')
    const out = join(dir, 'export.csv')
    writeCsv(src, ROWS)
    await seed(request, e, `${e.label} transfer`)
    await openApp(page)

    await importNew(page, src, a, { bulk: true })
    await expect(follower(page).getByTestId('follower-result')).toContainText('100,000')
    expect(e.sql(`SELECT count(*) FROM ${e.quote(a)}`)).toBe(String(ROWS))
    await page.screenshot({ path: `tests/e2e/__screenshots__/data-import-done-${e.id}.png` })
    await follower(page).getByRole('button', { name: 'Done' }).click()

    await tableMenu(page, `${e.label} transfer`, a, 'Export data…')
    const dlg = dialog(page, 'Export data')
    await expect(dlg.getByTestId('export-source')).toContainText(a)
    await dlg.getByLabel('Save to').fill(out)
    await dlg.getByTestId('start-export').click()
    await expect(follower(page).getByTestId('follower-state')).toHaveText('Done', { timeout: 150_000 })
    await expect(follower(page).getByTestId('follower-result')).toContainText('100,000 rows written')
    const lines = readFileSync(out, 'utf8').trimEnd().split('\n')
    expect(lines.length).toBe(ROWS + 1)
    expect(lines[0]).toBe('id,name,amount,created')
    await follower(page).getByRole('button', { name: 'Done' }).click()

    await importNew(page, out, b)
    expect(e.sql(`SELECT count(*) FROM ${e.quote(b)}`)).toBe(String(ROWS))
    expect(e.sql(`SELECT sum(id) FROM ${e.quote(b)}`)).toBe(e.sql(`SELECT sum(id) FROM ${e.quote(a)}`))
    dropTables(e, [a, b])
  })
}

test('a hostile CSV survives the round trip, and the exported file cannot run a formula', async ({ page, request }) => {
  const dir = workDir('hostile')
  const src = join(dir, 'hostile.csv')
  const out = join(dir, 'hostile-out.csv')
  const e = ENGINES.postgres
  dropTables(e, ['hos_a'])
  const cells = [
    '"say ""hi"", then leave"', '"two\nlines"', '"=cmd|\' /C calc\'!A0"', '"+1+1"', '"@SUM(A1)"', '"-2+3"', '"emoji 😀 and ünïcode"', '"a,b;c|d"', '"tab\there"', '""', 'plain',
  ]
  writeFileSync(src, `id,text\n${cells.map((c, i) => `${i + 1},${c}`).join('\n')}\n`)
  await seed(request, e, 'hostile')
  await openApp(page)
  await importNew(page, src, 'hos_a')
  await expect(follower(page).getByTestId('follower-result')).toContainText('11 of 11 rows written')
  expect(e.sql("SELECT text FROM hos_a WHERE id = 1")).toBe('say "hi", then leave')
  expect(e.sql("SELECT length(text) FROM hos_a WHERE id = 2")).toBe('9') // the newline is kept inside the cell
  expect(e.sql("SELECT text FROM hos_a WHERE id = 3")).toBe("=cmd|' /C calc'!A0")
  await follower(page).getByRole('button', { name: 'Done' }).click()

  await tableMenu(page, 'hostile', 'hos_a', 'Export data…')
  const dlg = dialog(page, 'Export data')
  await expect(dlg.getByTestId('safe-prefix')).toBeChecked() // on by default
  await dlg.getByLabel('Save to').fill(out)
  await dlg.getByTestId('start-export').click()
  await expect(follower(page).getByTestId('follower-state')).toHaveText('Done')
  const text = readFileSync(out, 'utf8')
  expect(text).toContain("'=cmd|")
  expect(text).toContain("'+1+1")
  expect(text).toContain("'@SUM(A1)")
  expect(text).toContain('"two\nlines"')
  expect(text).not.toMatch(/(^|,)=cmd/m)
  dropTables(e, ['hos_a'])
})

/** A table with a key, so an interrupted import can continue exactly. */
function keyedTable(e: Engine, name: string): void {
  dropTables(e, [name])
  e.sql(`CREATE TABLE ${e.quote(name)} (id integer NOT NULL PRIMARY KEY, name varchar(60), amount numeric(12,2), created varchar(30))`)
}

async function startSlowImport(page: Page, file: string, table: string): Promise<void> {
  await command(page, 'Import data…')
  const dlg = dialog(page, 'Import data')
  await dlg.getByLabel('File to import').fill(file)
  await expect(dlg.getByTestId('detected')).toBeVisible()
  await dlg.getByTestId('import-next').click()
  await dlg.locator('#im-table').selectOption(table)
  await expect(dlg.getByRole('table', { name: 'Column mapping' })).toBeVisible()
  await dlg.getByTestId('import-next').click()
  await dlg.getByLabel('Rows per batch').fill('200') // small batches: the task stays alive long enough to be stopped
  await dlg.getByTestId('import-next').click()
  await dlg.getByTestId('start-import').click()
}

test('cancel an import part-way, then resume it to the exact count', async ({ page, request }) => {
  test.setTimeout(240_000)
  const e = ENGINES.postgres
  const dir = workDir('cancel')
  const file = join(dir, 'big.csv')
  writeCsv(file, 60_000)
  keyedTable(e, 'cx_target')
  await seed(request, e, 'cancel')
  await openApp(page)
  await startSlowImport(page, file, 'cx_target')
  await expect.poll(async () => Number(e.sql('SELECT count(*) FROM cx_target')), { timeout: 60_000 }).toBeGreaterThan(0)
  await follower(page).getByTestId('follower-cancel').click()
  await expect(follower(page).getByTestId('follower-state')).toHaveText('Cancelled')
  const partial = Number(e.sql('SELECT count(*) FROM cx_target'))
  expect(partial).toBeGreaterThan(0)
  expect(partial).toBeLessThan(60_000)
  await page.screenshot({ path: 'tests/e2e/__screenshots__/data-import-cancelled.png' })

  await follower(page).getByTestId('follower-resume').click()
  await expect(follower(page).getByTestId('follower-state')).toHaveText('Done', { timeout: 150_000 })
  expect(e.sql('SELECT count(*) FROM cx_target')).toBe('60000')
  expect(e.sql('SELECT sum(id) FROM cx_target')).toBe(String((60_000 * 60_001) / 2))
  dropTables(e, ['cx_target'])
})

test('the adapter is killed mid-import: after a restart the task is listed as interrupted and resumes', async ({ page, request }) => {
  test.setTimeout(300_000)
  const e = ENGINES.postgres
  const dir = workDir('kill')
  const file = join(dir, 'big.csv')
  writeCsv(file, 60_000)
  keyedTable(e, 'kx_target')
  const id = await seed(request, e, 'killed')
  await openApp(page)
  await startSlowImport(page, file, 'kx_target')
  await expect.poll(async () => Number(e.sql('SELECT count(*) FROM kx_target')), { timeout: 60_000 }).toBeGreaterThan(0)

  await killAdapter(request)
  await startAdapter(request)
  await reseed(request, e, id, 'killed') // the in-memory password store did not survive the kill
  // after about 15 s without a heartbeat the core marks the task as failed and resumable
  await waitTask(request, (t) => t.kind === 'import' && t.state === 'failed' && t.resumable, 'the interrupted import is resumable', 60_000)
  const partial = Number(e.sql('SELECT count(*) FROM kx_target'))
  expect(partial).toBeLessThan(60_000)

  await page.reload()
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible()
  await page.getByTestId('task-strip').click()
  const panel = dialog(page, 'Tasks')
  await expect(panel.getByRole('region', { name: /Interrupted/ })).toBeVisible()
  await page.screenshot({ path: 'tests/e2e/__screenshots__/data-tasks-interrupted.png' })
  await panel.getByRole('button', { name: /^Resume/ }).click()
  await expect.poll(async () => (await tasks(request)).find((t) => t.kind === 'import')?.state, { timeout: 150_000 }).toBe('succeeded')
  expect(e.sql('SELECT count(*) FROM kx_target')).toBe('60000')
  expect(e.sql('SELECT sum(id) FROM kx_target')).toBe(String((60_000 * 60_001) / 2))
  dropTables(e, ['kx_target'])
})

test('a read-only connection refuses an import and a SQL file, with the reason', async ({ page, request }) => {
  const e = ENGINES.postgres
  const dir = workDir('readonly')
  const file = join(dir, 'a.csv')
  writeCsv(file, 5)
  const sqlFile = join(dir, 'a.sql')
  writeFileSync(sqlFile, 'CREATE TABLE ro_nope (id integer);\n')
  dropTables(e, ['ro_target', 'ro_nope'])
  e.sql('CREATE TABLE ro_target (id integer PRIMARY KEY, name text, amount numeric, created text)')
  const id = await seed(request, e, 'readonly', 'read-only')
  await openApp(page)

  await command(page, 'Import data…')
  const dlg = dialog(page, 'Import data')
  await expect(dlg.getByTestId('import-readonly')).toContainText('read-only')
  await dlg.getByLabel('File to import').fill(file)
  await dlg.getByTestId('import-next').click()
  await dlg.locator('#im-table').selectOption('ro_target')
  await expect(dlg.getByRole('table', { name: 'Column mapping' })).toBeVisible()
  await dlg.getByTestId('import-next').click()
  await dlg.getByTestId('import-next').click()
  await expect(dlg.getByText(/connection is read-only. Run a dry run/)).toBeVisible()
  await expect(dlg.getByTestId('start-import')).toBeDisabled()
  // a dry run writes nothing, so it is allowed
  await dlg.getByRole('button', { name: 'Back' }).click()
  await dlg.getByTestId('dry-run').check()
  await dlg.getByTestId('import-next').click()
  await expect(dlg.getByTestId('start-import')).toBeEnabled()
  await dlg.getByTestId('start-import').click()
  await expect(follower(page).getByTestId('follower-result')).toContainText('Dry run')
  expect(e.sql('SELECT count(*) FROM ro_target')).toBe('0')
  await page.keyboard.press('Escape')

  await command(page, 'Run SQL file…')
  const rf = dialog(page, 'Run a SQL file')
  await expect(rf.getByTestId('runfile-readonly')).toContainText('read-only')
  await rf.getByLabel('SQL file').fill(sqlFile)
  await expect(rf.getByTestId('start-run-file')).toBeDisabled()

  // the core refuses it too, whatever the screen does
  const r = await request.post('/rpc/TransferService.StartImport', { data: { connectionId: id, table: 'ro_target', path: file, read: {}, policy: 'error', onError: 'stop' } })
  expect(r.status()).toBe(422)
  expect(((await r.json()) as { error: { code: string } }).error.code).toBe('READONLY_BLOCKED')
  dropTables(e, ['ro_target'])
})

for (const e of [ENGINES.postgres, ENGINES.mysql, ENGINES.mariadb, ENGINES.sqlite]) {
  test(`run a SQL file: per-statement log, carry on after an error, one transaction (${e.label})`, async ({ page, request }) => {
    const dir = workDir(`runfile-${e.id}`)
    dropTables(e, ['rf_a', 'rf_b'])
    await seed(request, e, `${e.label} script`)
    const good = join(dir, 'good.sql')
    const bad = join(dir, 'bad.sql')
    writeFileSync(good, 'CREATE TABLE rf_a (id integer);\nINSERT INTO rf_a VALUES (1);\nINSERT INTO rf_a VALUES (2);\n')
    writeFileSync(bad, 'CREATE TABLE rf_b (id integer);\nINSERT INTO rf_b VALUES (1);\nINSERT INTO rf_missing VALUES (2);\nINSERT INTO rf_b VALUES (3);\n')
    await openApp(page)

    await command(page, 'Run SQL file…')
    let dlg = dialog(page, 'Run a SQL file')
    await dlg.getByLabel('SQL file').fill(good)
    await dlg.getByTestId('start-run-file').click()
    await expect(follower(page).getByTestId('follower-state')).toHaveText('Done')
    await expect(follower(page).getByTestId('follower-result')).toContainText('3 statements, 0 failed')
    await expect(follower(page).getByRole('log')).toContainText(/statement/i)
    expect(e.sql('SELECT count(*) FROM rf_a')).toBe('2')
    await follower(page).getByRole('button', { name: 'Done' }).click()

    // carry on: the failing statement is listed, the rest ran
    await command(page, 'Run SQL file…')
    dlg = dialog(page, 'Run a SQL file')
    await dlg.getByLabel('SQL file').fill(bad)
    await dlg.getByTestId('rf-continue').check()
    await dlg.getByTestId('start-run-file').click()
    await expect(follower(page).getByTestId('follower-state')).toHaveText(/Done|Failed/)
    expect(e.sql('SELECT count(*) FROM rf_b')).toBe('2')
    await follower(page).getByRole('button', { name: 'Open in Tasks' }).click()
    await expect(dialog(page, 'Tasks').getByRole('list', { name: 'Statements that failed' })).toContainText('Statement 3')
    await page.keyboard.press('Escape')
    dropTables(e, ['rf_a', 'rf_b'])
  })
}

test('the task center: the strip counts running tasks, the panel keeps a history, and a finished task can be removed', async ({ page, request }) => {
  test.setTimeout(180_000)
  const e = ENGINES.postgres
  const dir = workDir('center')
  const file = join(dir, 'c.csv')
  writeCsv(file, 120_000)
  keyedTable(e, 'tc_target')
  await seed(request, e, 'center')
  await openApp(page)
  await expect(page.getByTestId('task-strip')).toContainText('Tasks')
  await startSlowImport(page, file, 'tc_target')
  await expect(page.getByTestId('task-strip')).toContainText('1 task running')
  await follower(page).getByRole('button', { name: 'Open in Tasks' }).click()
  const panel = dialog(page, 'Tasks')
  const row = panel.getByTestId('task-row').first()
  // the import may already be over by the time the panel opens: the row is there either way, with a bar and a row count
  await expect(row.getByTestId('task-state')).toHaveText(/Running|Done/)
  await expect(row.getByRole('progressbar')).toBeVisible()
  await expect(row).toContainText(/rows/)
  await expect(row.getByTestId('task-state')).toHaveText('Done', { timeout: 150_000 })
  await expect(panel.getByRole('region', { name: 'History' })).toBeVisible()
  await page.screenshot({ path: 'tests/e2e/__screenshots__/data-tasks-panel.png' })
  await row.getByRole('button', { name: /^Remove/ }).click()
  await expect(panel.getByTestId('task-row')).toHaveCount(0)
  await expect(page.getByTestId('task-strip')).toContainText('Tasks')
  dropTables(e, ['tc_target'])
})



for (const e of ENGINE_LIST) {
  test(`generate test data: the preview shows the first rows, then the rows are written (${e.label})`, async ({ page, request }) => {
    dropTables(e, ['gen_t'])
    e.sql('CREATE TABLE gen_t (id integer PRIMARY KEY, name varchar(40) NOT NULL, email varchar(80))')
    await seed(request, e, `${e.label} generate`)
    await openApp(page)
    await tableMenu(page, `${e.label} generate`, 'gen_t', 'Generate test data…')
    const dlg = dialog(page, 'Generate test data')
    await expect(dlg.getByTestId('gen-target')).toContainText('gen_t')
    await dlg.getByLabel('Rows', { exact: true }).fill('50')
    await dlg.getByTestId('gen-preview').click()
    await expect(dlg.getByRole('table', { name: 'Sample rows' }).locator('tbody tr')).toHaveCount(20)
    await expect(dlg.getByTestId('gen-sample-note')).toContainText('First 20 of 50 rows')
    await page.screenshot({ path: test.info().outputPath('generate.png') })
    await dlg.getByLabel('Generator of name').selectOption('word') // a rule changes the preview at once
    await expect(dlg.getByLabel('Generator of name')).toHaveValue('word')
    await dlg.getByTestId('gen-start').click()
    await expect(follower(page).getByTestId('follower-state')).toHaveText('Done', { timeout: 60_000 })
    await expect(follower(page).getByTestId('follower-result')).toContainText('50 of 50 rows written')
    expect(e.sql('SELECT count(*) FROM gen_t')).toBe('50')
    dropTables(e, ['gen_t'])
  })
}

test('generate test data is greyed out in the tree on a read-only connection, and nothing is written', async ({ page, request }) => {
  const e = ENGINES.postgres
  dropTables(e, ['gen_ro'])
  e.sql('CREATE TABLE gen_ro (id integer PRIMARY KEY, note text)')
  await seed(request, e, 'PostgreSQL gen ro', 'read-only')
  await openApp(page)
  await tableMenu(page, 'PostgreSQL gen ro', 'gen_ro', 'Export data…') // opens the connection; exporting only reads, so it is allowed
  await page.keyboard.press('Escape')
  await expect(dialog(page, 'Export data')).toHaveCount(0)
  await page.getByRole('tree', { name: 'Explorer' }).getByRole('treeitem', { name: /^gen_ro/ }).first().click({ button: 'right' })
  await expect(page.getByRole('menuitem', { name: /Generate test data/ })).toHaveAttribute('aria-disabled', 'true')
  expect(e.sql('SELECT count(*) FROM gen_ro')).toBe('0')
  dropTables(e, ['gen_ro'])
})

test('a JSON file: the file type chip is chosen, the rows are written, and Open table shows the table', async ({ page, request }) => {
  const e = ENGINES.postgres
  const file = join(workDir('json-import'), 'people.json')
  writeFileSync(file, JSON.stringify([{ id: 1, name: 'Ada' }, { id: 2, name: 'Grace' }]))
  dropTables(e, ['jsn_t'])
  e.sql('CREATE TABLE jsn_t (id integer PRIMARY KEY, name text)')
  await seed(request, e, 'PostgreSQL json')
  await openApp(page)
  await tableMenu(page, 'PostgreSQL json', 'jsn_t', 'Import data…')
  const dlg = dialog(page, 'Import data')
  await dlg.getByTestId('type-json').click()
  await expect(dlg.getByTestId('type-json')).toHaveAttribute('aria-pressed', 'true')
  await dlg.getByLabel('File to import').fill(file)
  await expect(dlg.getByTestId('detected')).toContainText('json')
  for (let i = 0; i < 3; i++) await dlg.getByTestId('import-next').click()
  await dlg.getByTestId('start-import').click()
  await expect(follower(page).getByTestId('follower-state')).toHaveText('Done', { timeout: 60_000 })
  expect(e.sql('SELECT string_agg(name, \',\' ORDER BY id) FROM jsn_t')).toBe('Ada,Grace')
  await follower(page).getByTestId('open-imported').click()
  await expect(page.getByRole('tab', { name: /jsn_t/ })).toBeVisible()
  dropTables(e, ['jsn_t'])
})
