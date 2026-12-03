// Words for the plan view: risk labels, what the connection mode means for Apply, and the outcome of an apply.
import type { ddl } from '../../api/data'
import type { AccessMode } from '../../api/types'

export type RiskLevel = 'info' | 'warning' | 'destructive'
const LABELS: Readonly<Record<string, string>> = {
  data_loss: 'Destroys data', irreversible: 'Cannot be undone', lock: 'Locks the table', rewrite: 'Rewrites the table', long_running: 'May take a long time',
  may_fail: 'May fail', not_transactional: 'Not undone on failure', dependency: 'Other objects depend on it', breaking: 'May break callers',
}
export const riskLabel = (code: string): string => LABELS[code] ?? code.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase())
export const riskLevel = (level: string): RiskLevel => (level === 'destructive' || level === 'warning' ? level : 'info')

/** Every risk of the plan, once per code, the worst level first. */
export function planRisks(plan: ddl.Plan): readonly { readonly code: string; readonly level: RiskLevel; readonly text: string }[] {
  const rank: Record<RiskLevel, number> = { destructive: 0, warning: 1, info: 2 }
  const seen = new Map<string, { code: string; level: RiskLevel; text: string }>()
  for (const s of plan.steps ?? []) for (const r of s.risks ?? []) {
    const level = riskLevel(r.level)
    const prev = seen.get(r.code)
    if (!prev || rank[level] < rank[prev.level]) seen.set(r.code, { code: r.code, level, text: r.text })
  }
  return [...seen.values()].sort((a, b) => rank[a.level] - rank[b.level])
}

export type ApplyGate =
  | { readonly kind: 'empty' }
  | { readonly kind: 'blocked'; readonly why: string }
  | { readonly kind: 'confirm'; readonly approve: boolean; readonly destructive: boolean }

/** What the person may do with this plan, from the core's verdict. The core decides; this only words it. */
export function applyGate(plan: ddl.Plan, mode: AccessMode | null): ApplyGate {
  if (plan.empty) return { kind: 'empty' }
  const v = plan.approval.verdict
  if (v === 'block') return { kind: 'blocked', why: plan.approval.code === 'READONLY_BLOCKED' || mode === 'read-only' ? MODE_TEXT['read-only'] : (plan.approval.reason ?? 'The safety check refuses these statements.') }
  return { kind: 'confirm', approve: v === 'needs-approval', destructive: plan.destructive }
}

export const MODE_TEXT: Readonly<Record<AccessMode, string>> = {
  'read-only': 'This connection is read-only, so DBView will not run schema changes on it. Edit the connection and set its mode to Ask or Full to apply them.',
  ask: 'This connection asks before it changes anything. Reviewing the statements below and confirming counts as the approval.',
  full: 'This connection allows changes. Nothing runs until you confirm below.',
}

export type Outcome = { readonly tone: 'ok' | 'failed'; readonly headline: string; readonly detail: string }

/** BEGIN and COMMIT frame a transaction: the core does not count them in `completed`, so the banner must not count them either. */
export const isFraming = (sql: string): boolean => sql === 'BEGIN' || sql === 'COMMIT'

export function outcome(a: ddl.Applied): Outcome {
  const total = (a.steps ?? []).filter((s) => !isFraming(s.sql)).length
  if (a.failed === 0) return { tone: 'ok', headline: `Applied: ${a.completed} of ${total} step${total === 1 ? '' : 's'} ran.`, detail: 'The explorer was refreshed.' }
  if (a.rolledBack) return { tone: 'failed', headline: `Step ${a.failed} failed and everything was rolled back.`, detail: 'Nothing was changed in the database.' }
  return {
    tone: 'failed',
    headline: `Step ${a.failed} failed.`,
    detail: a.completed > 0 ? `${a.completed} earlier step${a.completed === 1 ? '' : 's'} stay applied: this database commits each statement on its own. The later steps did not run.` : 'No step ran before it, so nothing was changed.',
  }
}

export const STATUS_LABEL: Readonly<Record<string, string>> = { ok: 'Done', failed: 'Failed', rolled_back: 'Rolled back', skipped: 'Not run' }
export const statusLabel = (s: string): string => STATUS_LABEL[s] ?? s

/** All statements of a plan as one script, for the SQL tab and for copying. */
export const planScript = (plan: ddl.Plan): string => (plan.steps ?? []).map((s) => `${s.sql.replace(/;\s*$/, '')};`).join('\n\n')
