import { expect, test, type Page } from '@playwright/test'
import { execFile } from 'node:child_process'
import { command, dialog, dropTables, ENGINE_LIST, ENGINES, openApp, pkColumns, seed, tableMenu } from './data-helpers'
import { newConsole, pickConnection, run, rowCount } from './fixtures'

// The table designer and the plan dialog, against the real core, on the four databases that support DDL plans.
test.describe.configure({ mode: 'serial' })
test.beforeEach(async ({ request }) => { await request.post('/e2e/reset', { data: {} }) })

const designer = (page: Page) => page.getByTestId('designer')
const tab = (page: Page, name: string) => designer(page).getByRole('tab', { name })

async function addColumn(page: Page, n: number, name: string, type: string, extra: { length?: string; precision?: string; scale?: string; notNull?: boolean } = {}): Promise<void> {
  await designer(page).getByTestId('add-column').click()
  await designer(page).getByLabel(`Column ${n} name`).fill(name)
  await designer(page).getByLabel(`Column ${n} type`).selectOption(type)
  if (extra.length) await designer(page).getByLabel(`Column ${n} length`).fill(extra.length)
  if (extra.precision) await designer(page).getByLabel(`Column ${n} precision`).fill(extra.precision)
  if (extra.scale) await designer(page).getByLabel(`Column ${n} scale`).fill(extra.scale)
  if (extra.notNull) await designer(page).getByLabel(`Column ${n} not null`).check()
}

for (const e of ENGINE_LIST) {
  test(`create a table in the designer and fill it (${e.label})`, async ({ page, request }) => {
    const table = 'dsg_people'
    dropTables(e, [table])
    await seed(request, e, `${e.label} designer`)
    await openApp(page)
    await command(page, 'New table…')
    await expect(designer(page)).toBeVisible()

    await tab(page, 'Basic').click()
    await designer(page).getByLabel('Table name').fill(table)
    await designer(page).getByLabel('Table comment').fill('made in the designer')
    await tab(page, 'Columns').click()
    await designer(page).getByLabel('Column 1 auto-increment').check() // never on by itself: the person asks for it
    await addColumn(page, 2, 'name', 'varchar', { length: '40', notNull: true })
    await addColumn(page, 3, 'price', 'decimal', { precision: '10', scale: '2' })
    await tab(page, 'Constraints').click()
    await designer(page).getByRole('button', { name: 'Add check' }).click()
    await designer(page).getByLabel('Condition').fill('price >= 0')
    await tab(page, 'Indexes').click()
    await designer(page).getByTestId('add-index').click()
    await designer(page).getByRole('group', { name: 'Columns of index 1' }).getByRole('button', { name: 'name' }).click()

    await designer(page).getByTestId('review-apply').click()
    const plan = designer(page).getByTestId('plan')
    await expect(plan)
    .toContainText('CREATE TABLE')
    await expect(plan.getByTestId('fingerprint')).toHaveText(/^[0-9a-f]{8,}$/)
    await expect(plan.getByTestId('mode-note')).toContainText('allows changes')
    // nothing runs without the explicit confirmation
    await expect(plan.getByTestId('apply')).toBeDisabled()
    expect(() => e.sql(`SELECT 1 FROM ${e.quote(table)}`)).toThrow()
    await plan.getByTestId('reviewed').check()
    await plan.getByTestId('apply').click()
    const done = designer(page).getByTestId('applied-summary')
    await expect(done.getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
    await expect(done.getByTestId('applied-step').first()).toContainText('Done')
    expect(e.sql(`SELECT count(*) FROM ${e.quote(table)}`)).toBe('0')
    expect(pkColumns(e, table)).toBe(1)

    // the designer now shows the table as it is in the database: planning it again changes nothing
    await expect(page.getByRole('tab', { name: new RegExp(table) })).toBeVisible()
    await expect(plan.getByTestId('plan-empty')).toBeVisible()

    // insert data from a console
    await newConsole(page)
    await pickConnection(page, `${e.label} designer`)
    await run(page, `insert into ${table} (name, price) values ('widget', 9.5), ('gadget', 3)`)
    await expect(page.getByTestId('status-result')).toContainText('2 affected')
    expect(e.sql(`SELECT count(*) FROM ${e.quote(table)}`)).toBe('2')
    await run(page, `select * from ${table} order by id`)
    await expect(rowCount(page)).toContainText('2 rows')
    dropTables(e, [table])
  })

  test(`alter a table: the plan shows the exact SQL and its risks (${e.label})`, async ({ page, request }) => {
    const table = 'dsg_alter'
    dropTables(e, [table])
    e.sql(`CREATE TABLE ${e.quote(table)} (id integer NOT NULL PRIMARY KEY, note varchar(40) NOT NULL, qty integer, junk varchar(10))`)
    e.sql(`INSERT INTO ${e.quote(table)} (id, note, qty, junk) VALUES (1, 'a', 5, 'x'), (2, 'b', 6, 'y')`)
    await seed(request, e, `${e.label} alter`)
    await openApp(page)
    await tableMenu(page, `${e.label} alter`, table, 'Design table…')
    await expect(designer(page)).toBeVisible()
    await expect(designer(page).getByLabel('Column 1 name')).toHaveValue('id')

    // nothing changed yet: an empty plan
    await tab(page, 'SQL preview').click()
    await expect(designer(page).getByTestId('plan-empty')).toBeVisible()

    await tab(page, 'Columns').click()
    await designer(page).getByLabel('Column 2 length').fill('80')
    await designer(page).getByLabel('Column 3 name').fill('amount')
    await addColumn(page, 5, 'extra', 'text')
    await tab(page, 'SQL preview').click()
    const plan = designer(page).getByTestId('plan')
    await expect(plan)
    .toContainText('ALTER')
    await expect(plan.locator('[data-risk]').first()).toBeVisible()
    await plan.getByTestId('reviewed').check()
    await plan.getByTestId('apply').click()
    await expect(designer(page).getByTestId('applied-summary').getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
    // the data survived the rename and the new column exists
    expect(e.sql(`SELECT sum(amount) FROM ${e.quote(table)}`)).toBe('11')
    expect(e.sql(`SELECT count(extra) FROM ${e.quote(table)}`)).toBe('0')

    // dropping a column is destructive: labelled, and still needs the confirmation
    await tab(page, 'Columns').click()
    await designer(page).getByLabel('Column 4 remove').click()
    await tab(page, 'SQL preview').click()
    await expect(plan.getByTestId('destructive')).toBeVisible()
    await expect(plan.locator('[data-risk="data_loss"]').first()).toBeVisible()
    await expect(plan.getByTestId('apply')).toBeDisabled()
    expect(e.sql(`SELECT count(junk) FROM ${e.quote(table)}`)).toBe('2') // not applied
    dropTables(e, [table])
  })
}

test('a read-only connection explains why the plan cannot run', async ({ page, request }) => {
  await seed(request, ENGINES.postgres, 'ro designer', 'read-only')
  await openApp(page)
  await command(page, 'New table…')
  await tab(page, 'Basic').click()
  await designer(page).getByLabel('Table name').fill('dsg_ro')
  await designer(page).getByTestId('review-apply').click()
  const plan = designer(page).getByTestId('plan')
  await expect(plan)
    .toContainText('CREATE TABLE') // the SQL is still shown
  await expect(plan.getByTestId('blocked')).toContainText('read-only')
  await expect(plan.getByTestId('apply')).toHaveCount(0)
  expect(() => ENGINES.postgres.sql('SELECT 1 FROM dsg_ro')).toThrow()
})

test('an ask connection asks for approval before the change runs', async ({ page, request }) => {
  const e = ENGINES.postgres
  dropTables(e, ['dsg_modes'])
  e.sql('CREATE TABLE dsg_modes (id integer PRIMARY KEY, a text)')
  await seed(request, e, 'ask designer', 'ask')
  await openApp(page)
  await tableMenu(page, 'ask designer', 'dsg_modes', 'Design table…')
  await designer(page).getByLabel('Column 2 comment').fill('hello')
  await tab(page, 'SQL preview').click()
  const plan = designer(page).getByTestId('plan')
  await expect(plan.getByTestId('mode-note')).toContainText('asks before')
  await plan.getByTestId('reviewed').check()
  await expect(plan.getByTestId('apply')).toHaveText('Approve and run')
  await plan.getByTestId('apply').click()
  await expect(designer(page).getByTestId('applied-summary').getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
  dropTables(e, ['dsg_modes'])
})

test('drop table: one plan dialog with the dependencies and the destructive label', async ({ page, request }) => {
  const e = ENGINES.postgres
  dropTables(e, ['dsg_parent'])
  e.sql('DROP VIEW IF EXISTS dsg_parent_v')
  e.sql('CREATE TABLE dsg_parent (id integer PRIMARY KEY, a text)')
  e.sql('CREATE VIEW dsg_parent_v AS SELECT id FROM dsg_parent')
  await seed(request, e, 'drop plan')
  await openApp(page)
  await tableMenu(page, 'drop plan', 'dsg_parent', 'Drop table…')
  const dlg = dialog(page, /Drop table dsg_parent/)
  await expect(dlg.getByTestId('destructive')).toBeVisible()
  await expect(dlg.getByTestId('dependencies')).toContainText('dsg_parent_v')
  await expect(dlg)
    .toContainText('DROP TABLE')
  await dlg.getByTestId('reviewed').check()
  await dlg.getByTestId('apply').click()
  await expect(dlg.getByTestId('apply-result')).toBeVisible()
  e.sql('DROP VIEW IF EXISTS dsg_parent_v')
})

test('edit a view as SQL', async ({ page, request }) => {
  const e = ENGINES.postgres
  e.sql('DROP VIEW IF EXISTS dsg_view')
  e.sql("CREATE VIEW dsg_view AS SELECT 1 AS one")
  await seed(request, e, 'view edit')
  await openApp(page)
  await tableMenu(page, 'view edit', 'dsg_view', 'Edit as SQL…', 'Views')
  const dlg = dialog(page, /Edit view dsg_view/)
  await expect(dlg.getByLabel('The SELECT behind the view')).toHaveValue(/SELECT/i)
  await dlg.getByLabel('The SELECT behind the view').fill('SELECT 1 AS one, 2 AS two')
  await expect(dlg)
    .toContainText(/VIEW/)
  await dlg.getByTestId('reviewed').check()
  await dlg.getByTestId('apply').click()
  await expect(dlg.getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
  expect(e.sql('SELECT two FROM dsg_view')).toBe('2')
  e.sql('DROP VIEW IF EXISTS dsg_view')
})

for (const e of ENGINE_LIST) {
  test(`new table: the key is explicit, auto-increment is off, and the plan shows the key (${e.label})`, async ({ page, request }) => {
    const [kept, loose, auto] = ['dsg_key_kept', 'dsg_key_loose', 'dsg_key_auto']
    dropTables(e, [kept, loose, auto])
    await seed(request, e, `${e.label} key`)
    await openApp(page)
    const start = async (name: string): Promise<void> => {
      await command(page, 'New table…')
      await tab(page, 'Basic').click()
      await designer(page).getByLabel('Table name').fill(name)
      await tab(page, 'Columns').click()
    }
    const plan = designer(page).getByTestId('plan')
    const preview = async (): Promise<void> => { await designer(page).getByTestId('review-apply').click(); await expect(plan).toContainText('CREATE TABLE') }

    // 1. the starter column: key ticked, auto-increment NOT ticked, no identity in the SQL
    await start(kept)
    await expect(designer(page).getByLabel('Column 1 primary key')).toBeChecked()
    await expect(designer(page).getByLabel('Column 1 auto-increment')).not.toBeChecked()
    await addColumn(page, 2, 'label', 'varchar', { length: '20' })
    await preview()
    await expect(designer(page).getByTestId('key-note')).toHaveText('Primary key: id')
    await expect(plan).toContainText('PRIMARY KEY')
    await expect(plan).not.toContainText(/IDENTITY|AUTO_INCREMENT|AUTOINCREMENT/)
    await plan.getByTestId('reviewed').check()
    await plan.getByTestId('apply').click()
    await expect(designer(page).getByTestId('applied-summary').getByTestId('apply-result')).toContainText(/Applied: \d+ of \d+ steps? ran/)
    expect(pkColumns(e, kept)).toBe(1)

    // 2. the clicks of the audit: untick the key. The plan has no key, and the preview says so loudly instead of leaving it to the reader
    await openApp(page) // a fresh page: the designer of the first table is gone
    await command(page, 'New table…')
    await tab(page, 'Basic').click()
    await designer(page).getByLabel('Table name').fill(loose)
    await tab(page, 'Columns').click()
    await designer(page).getByLabel('Column 1 primary key').uncheck()
    await preview()
    await expect(designer(page).getByTestId('key-note')).toHaveAttribute('data-kind', 'none')
    await expect(designer(page).getByTestId('key-note')).toContainText('No primary key')
    await expect(plan).not.toContainText('PRIMARY KEY')

    // 3. auto-increment only when ticked
    await tab(page, 'Columns').click()
    await designer(page).getByLabel('Column 1 primary key').check()
    await designer(page).getByLabel('Column 1 auto-increment').check()
    await designer(page).getByTestId('review-apply').click()
    await expect(plan).toContainText(e.id === 'postgres' ? 'GENERATED BY DEFAULT AS IDENTITY' : e.id === 'sqlite' ? 'AUTOINCREMENT' : 'AUTO_INCREMENT')
    await expect(designer(page).getByTestId('key-note')).toHaveText('Primary key: id')
    dropTables(e, [kept, loose, auto])
  })
}

test('an auto-increment column without a key is refused on the MySQL family before any plan is asked for', async ({ page, request }) => {
  const e = ENGINES.mysql
  await seed(request, e, 'my auto')
  await openApp(page)
  await command(page, 'New table…')
  await tab(page, 'Basic').click()
  await designer(page).getByLabel('Table name').fill('dsg_auto_nokey')
  await tab(page, 'Columns').click()
  await designer(page).getByLabel('Column 1 primary key').uncheck()
  await designer(page).getByLabel('Column 1 auto-increment').check()
  await designer(page).getByTestId('review-apply').click()
  await expect(designer(page).getByRole('alert')).toContainText('must be part of the primary key')
})

test('an empty index row is rejected with a message, not dropped, and a foreign key can be made from the Indexes tab', async ({ page, request }) => {
  const e = ENGINES.postgres
  dropTables(e, ['dsg_child', 'dsg_parent2'])
  e.sql('CREATE TABLE dsg_parent2 (id integer PRIMARY KEY)')
  await seed(request, e, 'index rows')
  await openApp(page)
  await command(page, 'New table…')
  await tab(page, 'Basic').click()
  await designer(page).getByLabel('Table name').fill('dsg_child')
  await tab(page, 'Columns').click()
  await addColumn(page, 2, 'parent_id', 'integer')
  await tab(page, 'Indexes').click()
  await designer(page).getByTestId('add-index').click()
  await expect(designer(page).getByTestId('index-empty')).toContainText('has no columns')
  await designer(page).getByTestId('review-apply').click()
  await expect(designer(page).getByRole('alert')).toContainText('Index 1 has no columns')
  await expect(designer(page).getByTestId('plan')).toHaveCount(0)
  // turn that row into a foreign key with the Type list, as the reference tool does
  await tab(page, 'Indexes').click()
  await designer(page).getByLabel('Type').selectOption('foreign')
  await expect(designer(page).getByTestId('fk-row')).toHaveCount(1)
  await designer(page).getByRole('group', { name: 'Columns of foreign key 1' }).getByRole('button', { name: 'parent_id' }).click()
  await designer(page).getByLabel('Points at table').fill('dsg_parent2')
  await designer(page).getByLabel('Referenced columns').fill('id')
  await designer(page).getByTestId('review-apply').click()
  await expect(designer(page).getByTestId('plan')).toContainText('FOREIGN KEY')
  await designer(page).getByTestId('plan').getByTestId('reviewed').check()
  await designer(page).getByTestId('plan').getByTestId('apply').click()
  await expect(designer(page).getByTestId('applied-summary').getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
  expect(e.sql("SELECT count(*) FROM information_schema.table_constraints WHERE table_name = 'dsg_child' AND constraint_type = 'FOREIGN KEY'")).toBe('1')
  dropTables(e, ['dsg_child', 'dsg_parent2'])
})

test('a slow apply shows progress and can be cancelled; the plan is read again afterwards', async ({ page, request }) => {
  const e = ENGINES.postgres
  dropTables(e, ['dsg_slow'])
  e.sql('CREATE TABLE dsg_slow (id integer PRIMARY KEY, a text)')
  await seed(request, e, 'cancel designer')
  await openApp(page)
  await tableMenu(page, 'cancel designer', 'dsg_slow', 'Design table…')
  await designer(page).getByLabel('Column 2 comment').fill('slow one')
  await addColumn(page, 3, 'extra', 'text')
  await tab(page, 'SQL preview').click()
  const plan = designer(page).getByTestId('plan')
  await plan.getByTestId('reviewed').check()
  // another session holds the table lock, so the ALTER waits
  const holder = execFile('docker', ['exec', '-i', 'dbview-test-pg', 'psql', '-U', 'postgres', '-d', 'w4_data', '-X', '-q', '-c', 'BEGIN; LOCK TABLE dsg_slow IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(20); COMMIT'])
  await expect.poll(() => e.sql("SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation WHERE c.relname = 'dsg_slow' AND l.mode = 'AccessExclusiveLock'"), { timeout: 10_000 }).toBe('1')
  try {
    await plan.getByTestId('apply').click()
    const progress = designer(page).getByTestId('apply-progress')
    await expect(progress).toContainText('Running')
    await page.waitForTimeout(1500)
    await expect(progress).toContainText(/[1-9] s/)
    await progress.getByTestId('apply-cancel').click()
    await expect(designer(page).getByTestId('apply-cancelled')).toBeVisible()
    await expect(progress).toHaveCount(0)
  } finally { holder.kill() }
  expect(e.sql("SELECT count(*) FROM information_schema.columns WHERE table_name = 'dsg_slow' AND column_name = 'extra'")).toBe('0')
  e.sql("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE '%LOCK TABLE dsg_slow%' AND pid <> pg_backend_pid()")
  dropTables(e, ['dsg_slow'])
})

test('a view, a function and a trigger open in a read-only highlighted viewer; Edit as SQL goes to the plan dialog', async ({ page, request }) => {
  const e = ENGINES.postgres
  for (const s of ['DROP TRIGGER IF EXISTS dsg_trg ON dsg_def_t', 'DROP VIEW IF EXISTS dsg_def_v', 'DROP FUNCTION IF EXISTS dsg_def_fn()', 'DROP FUNCTION IF EXISTS dsg_trg_fn()', 'DROP TABLE IF EXISTS dsg_def_t']) e.sql(s)
  e.sql('CREATE TABLE dsg_def_t (id integer PRIMARY KEY, a text)')
  e.sql('CREATE VIEW dsg_def_v AS SELECT id, a FROM dsg_def_t WHERE id > 0')
  e.sql('CREATE FUNCTION dsg_def_fn() RETURNS integer LANGUAGE sql AS $$ SELECT 41 + 1 $$')
  e.sql('CREATE FUNCTION dsg_trg_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$')
  e.sql('CREATE TRIGGER dsg_trg BEFORE INSERT ON dsg_def_t FOR EACH ROW EXECUTE FUNCTION dsg_trg_fn()')
  await seed(request, e, 'definitions')
  await openApp(page)
  for (const [node, folder, title, text] of [['dsg_def_v', 'Views', /Definition of view dsg_def_v/, /CREATE\s+(OR\s+REPLACE\s+)?VIEW/i], ['dsg_def_fn', 'Functions', /Definition of function dsg_def_fn/, /CREATE\s+(OR\s+REPLACE\s+)?FUNCTION/i], ['dsg_trg', 'Triggers', /Definition of trigger dsg_trg/, /CREATE\s+(OR\s+REPLACE\s+)?TRIGGER/i]] as const) {
    await tableMenu(page, 'definitions', node, 'View definition…', folder)
    const dlg = dialog(page, title)
    const viewer = dlg.getByTestId('definition-viewer')
    await expect(viewer.locator('.view-line').first()).toBeVisible({ timeout: 20_000 })
    await expect(viewer).toContainText(text)
    expect(await viewer.locator('[class*="mtk"]').count()).toBeGreaterThan(2) // tokens: highlighted
    await expect(dlg.getByRole('textbox', { name: /^The (SELECT|full CREATE)/ })).toHaveCount(0) // nothing editable yet
    await dlg.getByTestId('edit-as-sql').click()
    const edit = dialog(page, new RegExp(`Edit ${node === 'dsg_def_v' ? 'view' : node === 'dsg_def_fn' ? 'function' : 'trigger'} ${node}`))
    if (node === 'dsg_def_v') {
      await expect(edit.getByLabel('The SELECT behind the view')).toHaveValue(/SELECT/i)
      await edit.getByLabel('The SELECT behind the view').fill('SELECT id, a, 1 AS extra FROM dsg_def_t')
      await expect(edit).toContainText(/VIEW/)
      await edit.getByTestId('reviewed').check()
      await edit.getByTestId('apply').click()
      await expect(edit.getByTestId('apply-result')).toHaveAttribute('data-tone', 'ok')
      expect(e.sql("SELECT count(*) FROM information_schema.columns WHERE table_name = 'dsg_def_v'")).toBe('3')
    } else await expect(edit.getByRole('textbox', { name: 'The full CREATE statement' })).toHaveValue(text)
    await page.keyboard.press('Escape')
    await expect(edit).toHaveCount(0)
  }
  for (const s of ['DROP TRIGGER IF EXISTS dsg_trg ON dsg_def_t', 'DROP VIEW IF EXISTS dsg_def_v', 'DROP FUNCTION IF EXISTS dsg_def_fn()', 'DROP FUNCTION IF EXISTS dsg_trg_fn()', 'DROP TABLE IF EXISTS dsg_def_t']) e.sql(s)
})
