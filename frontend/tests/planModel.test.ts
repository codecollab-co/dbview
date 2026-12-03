import { describe, expect, it } from 'vitest'
import type { ddl } from '../src/api/data'
import { applyGate, outcome, planRisks, planScript, riskLabel, statusLabel } from '../src/features/designer/planModel'
import { buildPlanSpec, definitionSpec, planForm, templateFor } from '../src/features/designer/definitionModel'

const plan = (over: Partial<ddl.Plan> = {}): ddl.Plan => ({
  action: 'drop_table', connection: 'c', dialect: 'postgres', server: { product: 'PostgreSQL', version: '18' }, transactional: true, empty: false, destructive: true, fingerprint: 'abc',
  approval: { verdict: 'allow' }, steps: [
    { sql: 'DROP TABLE t', purpose: 'drop', kind: 'ddl', risks: [{ level: 'info', code: 'lock', text: 'locks' }, { level: 'destructive', code: 'data_loss', text: 'rows go' }] },
    { sql: 'DROP VIEW v;', purpose: 'drop', kind: 'ddl', risks: [{ level: 'warning', code: 'lock', text: 'locks more' }] },
  ], ...over,
} as ddl.Plan)

describe('risks', () => {
  it('words the known codes and tidies the unknown ones', () => {
    expect(riskLabel('long_running')).toBe('May take a long time')
    expect(riskLabel('some_new_code')).toBe('Some new code')
  })
  it('lists each code once at its worst level, worst first', () => {
    expect(planRisks(plan()).map((r) => [r.code, r.level])).toEqual([['data_loss', 'destructive'], ['lock', 'warning']])
  })
})

describe('applyGate', () => {
  it('says there is nothing to do for an empty plan', () => { expect(applyGate(plan({ empty: true }), 'full').kind).toBe('empty') })
  it('explains a read-only block with the connection mode', () => {
    const g = applyGate(plan({ approval: { verdict: 'block', code: 'READONLY_BLOCKED' } }), 'read-only')
    expect(g.kind === 'blocked' && g.why).toMatch(/read-only/)
  })
  it('uses the core reason for any other block', () => {
    const g = applyGate(plan({ approval: { verdict: 'block', reason: 'Not allowed here.' } }), 'full')
    expect(g).toEqual({ kind: 'blocked', why: 'Not allowed here.' })
  })
  it('asks for approval on an ask connection and flags destructive plans', () => {
    expect(applyGate(plan({ approval: { verdict: 'needs-approval' } }), 'ask')).toEqual({ kind: 'confirm', approve: true, destructive: true })
    expect(applyGate(plan({ destructive: false }), 'full')).toEqual({ kind: 'confirm', approve: false, destructive: false })
  })
})

describe('outcome', () => {
  const steps = [{ index: 1, sql: 'a', status: 'ok', durationMs: 1 }, { index: 2, sql: 'b', status: 'failed', durationMs: 1 }]
  it('reports success', () => { expect(outcome({ plan: plan(), steps: steps.slice(0, 1), completed: 1, failed: 0, rolledBack: false }).tone).toBe('ok') })
  it('says a rolled-back failure changed nothing', () => {
    const o = outcome({ plan: plan(), steps, completed: 0, failed: 2, rolledBack: true })
    expect(o).toMatchObject({ tone: 'failed' })
    expect(o.detail).toMatch(/Nothing was changed/)
  })
  it('says earlier steps stay applied where each statement commits alone', () => {
    expect(outcome({ plan: plan(), steps, completed: 1, failed: 2, rolledBack: false }).detail).toMatch(/1 earlier step stays|1 earlier step stay/)
  })
  it('does not count BEGIN and COMMIT: 3 statements in a transaction read "3 of 3"', () => {
    const framed = ['BEGIN', 'CREATE TABLE t (id int)', 'COMMENT ON TABLE t IS \'x\'', 'CREATE INDEX i ON t (id)', 'COMMIT'].map((sql, k) => ({ index: k + 1, sql, status: 'ok', durationMs: 1 }))
    expect(outcome({ plan: plan(), steps: framed, completed: 3, failed: 0, rolledBack: false }).headline).toBe('Applied: 3 of 3 steps ran.')
  })
  it('labels step statuses', () => { expect(statusLabel('rolled_back')).toBe('Rolled back') })
})

describe('planScript', () => {
  it('ends every statement with one semicolon', () => { expect(planScript(plan())).toBe('DROP TABLE t;\n\nDROP VIEW v;') })
})

describe('planForm and buildPlanSpec', () => {
  it('asks for a new name when a rename has none, starting from the old name', () => {
    const f = planForm({ action: 'rename_table', schema: 's', name: 't' })
    expect(f.inputs).toEqual([{ field: 'newName', label: 'New name', initial: 't', required: true }])
    expect(buildPlanSpec(f, { action: 'rename_table', schema: 's', name: 't' }, { newName: ' u ' }, {})).toMatchObject({ newName: 'u' })
    expect(buildPlanSpec(f, { action: 'rename_table', name: 't' }, { newName: ' ' }, {})).toBeNull()
  })
  it('offers cascade and data only when the caller did not decide', () => {
    expect(planForm({ action: 'drop_table', name: 't' }).toggles.map((t) => t.field)).toEqual(['cascade'])
    expect(planForm({ action: 'drop_table', name: 't', cascade: true }).toggles).toEqual([])
    expect(planForm({ action: 'copy_table', name: 't' }).toggles).toEqual([{ field: 'withData', label: 'Copy the rows too', initial: true }])
  })
  it('sets ticked flags and removes unticked ones', () => {
    const f = planForm({ action: 'copy_table', name: 't' })
    const spec = { action: 'copy_table' as const, name: 't' }
    expect(buildPlanSpec(f, spec, { newName: 'c' }, { withData: true })).toMatchObject({ withData: true, newName: 'c' })
    expect(buildPlanSpec(f, spec, { newName: 'c' }, { withData: false })).not.toHaveProperty('withData')
  })
  it('keeps an optional input out of the spec when empty', () => {
    const f = planForm({ action: 'create_database' })
    const spec = buildPlanSpec(f, { action: 'create_database' }, { name: 'd', charset: '' }, {})
    expect(spec).toEqual({ action: 'create_database', name: 'd' })
  })
})

describe('definitionSpec', () => {
  const view = { connectionId: 'c' as never, kind: 'view' as const, schema: 's', name: 'v' }
  it('plans nothing until the text changed', () => {
    expect(definitionSpec(view, 'v', 'SELECT 1', 'SELECT 1')).toBeNull()
    expect(definitionSpec(view, 'v', 'SELECT 2', 'SELECT 1')).toMatchObject({ action: 'replace_view', name: 'v', definition: 'SELECT 2' })
  })
  it('needs a name for a new object and carries routine details', () => {
    expect(definitionSpec({ ...view, create: true, name: '' }, ' ', 'SELECT 1', '')).toBeNull()
    expect(definitionSpec({ ...view, kind: 'trigger', onTable: 't' }, 'tr', 'CREATE TRIGGER ...', 'old')).toMatchObject({ action: 'replace_routine', routine: 'trigger', onTable: 't' })
    expect(templateFor({ ...view, create: true })).toMatch(/SELECT/)
  })
})
