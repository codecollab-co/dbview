import { describe, expect, it } from 'vitest'
import type { ApplyResponse, MigrationPlan, PlanStep } from '../src/api/erdiff'
import { applyGate, applyLabel, scriptFileName, scriptText, summarizeApply, transactionNote, type TargetInfo } from '../src/features/compare/model'

const step = (over: Partial<PlanStep> = {}): PlanStep => ({ sql: 'ALTER TABLE "users" ADD COLUMN "nick" text', purpose: 'Add column nick', kind: 'alter_table', ...over })
const plan = (over: Partial<MigrationPlan['plan']> = {}, steps: readonly PlanStep[] = [step()]): MigrationPlan => ({
  plan: { connection: 'cmp-b', schema: 'public', dialect: 'postgres', steps, transactional: true, empty: false, destructive: false, approval: { verdict: 'allow' }, fingerprint: 'f1', ...over },
  direction: 'to_target',
  applies: { connection: 'cmp-b', dialect: 'postgres', server: 'PostgreSQL 17', schema: 'public', tables: 1 },
  items: ['table:users'],
  skipped: [],
})
const dev: TargetInfo = { name: 'cmp-b', environment: 'dev', mode: 'full' }

describe('applyGate', () => {
  it('an empty plan has nothing to apply', () => {
    expect(applyGate(plan({ empty: true }, []), dev)).toEqual({ kind: 'empty' })
  })
  it('a block verdict explains itself and nothing can be applied', () => {
    const g = applyGate(plan({ approval: { verdict: 'block', reason: 'cmp-b is read-only', code: 'READONLY_BLOCKED' } }), dev)
    expect(g).toEqual({ kind: 'blocked', reason: 'cmp-b is read-only' })
  })
  it('a read-only connection is blocked even if the verdict says allow', () => {
    expect(applyGate(plan(), { ...dev, mode: 'read-only' }).kind).toBe('blocked')
  })
  it('a safe plan on dev needs no typed name', () => {
    expect(applyGate(plan(), dev)).toEqual({ kind: 'ready', confirmText: null, needsApproval: false })
  })
  it('a destructive plan or a production connection asks for the connection name', () => {
    expect(applyGate(plan({ destructive: true }), dev)).toEqual({ kind: 'ready', confirmText: 'cmp-b', needsApproval: false })
    expect(applyGate(plan(), { ...dev, environment: 'prod' })).toEqual({ kind: 'ready', confirmText: 'cmp-b', needsApproval: false })
  })
  it('needs-approval is carried to the confirm', () => {
    expect(applyGate(plan({ approval: { verdict: 'needs-approval' } }), { ...dev, mode: 'ask' })).toMatchObject({ kind: 'ready', needsApproval: true })
  })
})

describe('texts', () => {
  it('names the target and counts the statements', () => {
    expect(applyLabel(3, 'cmp-b')).toBe('Apply 3 statements to cmp-b')
    expect(applyLabel(1, 'cmp-b')).toBe('Apply 1 statement to cmp-b')
  })
  it('says whether the statements run in one transaction', () => {
    expect(transactionNote(true)).toMatch(/one transaction/)
    expect(transactionNote(false)).toMatch(/commits at once/)
  })
  it('names the file after the connection and the day', () => {
    expect(scriptFileName('Prod DB (eu)', '2026-12-02')).toBe('schema-compare-prod-db-eu-2026-12-02.sql')
    expect(scriptFileName('***', '2026-12-02')).toBe('schema-compare-target-2026-12-02.sql')
  })
})

describe('scriptText', () => {
  const m = plan({ warnings: ['Table old_stuff has 12 rows'] }, [
    step(),
    step({ sql: 'DROP TABLE "old_stuff";', purpose: 'Drop table old_stuff', kind: 'drop_table', risks: [{ level: 'destructive', code: 'drops_data', text: 'Deletes all rows of old_stuff' }] }),
  ])
  const text = scriptText(m, { source: 'cmp-a · public', target: 'cmp-b · public', direction: 'to_target', runsOn: 'cmp-b', date: '2026-12-02' })
  it('starts with a header that says what it is, where it runs and how', () => {
    expect(text.split('\n').slice(0, 8)).toEqual([
      '-- DBView schema compare', '-- Source: cmp-a · public', '-- Target: cmp-b · public',
      '-- Make target match source; the script runs on cmp-b', '-- Generated: 2026-12-02',
      '-- 2 statements. Runs in one transaction: if a statement fails, none of the changes stay.',
      '-- Warning: Table old_stuff has 12 rows', '',
    ])
  })
  it('numbers the steps, lists risks as comments and ends every statement with a semicolon', () => {
    expect(text).toContain('-- 1. Add column nick\nALTER TABLE "users" ADD COLUMN "nick" text;\n')
    expect(text).toContain('-- 2. Drop table old_stuff\n-- Destructive: Deletes all rows of old_stuff\nDROP TABLE "old_stuff";\n')
    expect(text.endsWith(';\n')).toBe(true)
    expect(text).not.toContain(';;')
  })
})

describe('summarizeApply', () => {
  const ok: ApplyResponse = { result: { steps: [{ index: 0, sql: 'a', status: 'ok', durationMs: 3 }, { index: 1, sql: 'b', status: 'ok', durationMs: 4 }], completed: 2, failed: 0, rolledBack: false } }
  it('counts a clean run', () => {
    expect(summarizeApply(ok)).toMatchObject({ outcome: 'ok', counts: { ok: 2, failed: 0, rolled_back: 0, skipped: 0 }, error: null })
  })
  it('carries the failure message and hint, and the rollback', () => {
    const bad: ApplyResponse = {
      result: { steps: [{ index: 0, sql: 'a', status: 'rolled_back', durationMs: 1 }, { index: 1, sql: 'b', status: 'failed', durationMs: 1, errorMessage: 'relation exists' }, { index: 2, sql: 'c', status: 'skipped', durationMs: 0 }], completed: 0, failed: 1, rolledBack: true },
      error: { code: 'DATABASE_ERROR', message: 'Step 2 failed', hint: 'Compare again.' },
    }
    expect(summarizeApply(bad)).toMatchObject({ outcome: 'failed', rolledBack: true, counts: { ok: 0, failed: 1, rolled_back: 1, skipped: 1 }, error: { message: 'Step 2 failed', hint: 'Compare again.' } })
  })
})
