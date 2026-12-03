// Pure logic of the schema compare view: grouping, filters, selection, the side-by-side rows of a table,
// the plan gate and the script text. No React, no API calls; tests/compare-*.test.ts cover it.
import { asConnectionId, type AccessMode, type ConnectionId, type Environment } from '../../api/types'
import type { ApplyResponse, DdlColumn, DdlTable, DiffItem, DiffKind, DiffSide, DiffSideInfo, DiffStatus, Direction, MigrationPlan, StepResult, TableChange } from '../../api/erdiff'

// ---- labels ----

export const KIND_ORDER = ['table', 'view', 'function', 'procedure', 'trigger', 'sequence'] as const satisfies readonly DiffKind[]
export const KIND_LABEL = { table: 'Tables', view: 'Views', function: 'Functions', procedure: 'Procedures', trigger: 'Triggers', sequence: 'Sequences' } as const satisfies Readonly<Record<DiffKind, string>>
/** Items are seen from the source: `added` is only in the source, `removed` only in the target. */
export const STATUS_LABEL = { added: 'Only in source', removed: 'Only in target', changed: 'Changed' } as const satisfies Readonly<Record<DiffStatus, string>>
export const STATUS_MARK = { added: '+', removed: '-', changed: '~' } as const satisfies Readonly<Record<DiffStatus, string>>
export const DIRECTION_LABEL = { to_target: 'Make target match source', to_source: 'Make source match target' } as const satisfies Readonly<Record<Direction, string>>

// ---- filters and groups ----

/** The name as a person reads it: a routine with its argument types (overloads differ by them), the rest by name. */
export const itemLabel = (i: DiffItem): string => (i.kind === 'function' || i.kind === 'procedure' ? i.key.slice(i.key.indexOf(':') + 1) : i.name)

export type Filters = { readonly kind: DiffKind | 'all'; readonly status: DiffStatus | 'all'; readonly text: string }
export const NO_FILTER: Filters = { kind: 'all', status: 'all', text: '' }
export const isFiltered = (f: Filters): boolean => f.kind !== 'all' || f.status !== 'all' || f.text.trim() !== ''

export function filterItems(items: readonly DiffItem[], f: Filters): readonly DiffItem[] {
  const q = f.text.trim().toLowerCase()
  return items.filter((i) => (f.kind === 'all' || i.kind === f.kind) && (f.status === 'all' || i.status === f.status) && (q === '' || i.key.toLowerCase().includes(q)))
}

export type Group = { readonly kind: DiffKind; readonly label: string; readonly items: readonly DiffItem[] }

/** Groups in the fixed kind order; empty kinds are left out and items keep the order of the core. */
export function groupItems(items: readonly DiffItem[]): readonly Group[] {
  return KIND_ORDER.map((kind) => ({ kind, label: KIND_LABEL[kind], items: items.filter((i) => i.kind === kind) })).filter((g) => g.items.length > 0)
}

export type ListRow =
  | { readonly type: 'group'; readonly key: string; readonly group: Group; readonly expanded: boolean }
  | { readonly type: 'item'; readonly key: string; readonly item: DiffItem }

/** The rows a person can move over: each group header followed by its items unless the group is collapsed. */
export function listRows(groups: readonly Group[], collapsed: ReadonlySet<DiffKind>): readonly ListRow[] {
  return groups.flatMap((g): ListRow[] => {
    const expanded = !collapsed.has(g.kind)
    return [{ type: 'group', key: `group:${g.kind}`, group: g, expanded }, ...(expanded ? g.items.map((item): ListRow => ({ type: 'item', key: item.key, item })) : [])]
  })
}

// ---- selection ----

export type Selection = ReadonlySet<string>
export type CheckState = 'none' | 'some' | 'all'
const selectable = (items: readonly DiffItem[]): readonly DiffItem[] => items.filter((i) => i.plannable)

/** An item that has no plan (sequences) never enters the selection. */
export function toggleItem(sel: Selection, item: DiffItem): Selection {
  if (!item.plannable) return sel
  const next = new Set(sel)
  if (!next.delete(item.key)) next.add(item.key)
  return next
}

export function groupCheck(sel: Selection, items: readonly DiffItem[]): CheckState {
  const own = selectable(items)
  const n = own.filter((i) => sel.has(i.key)).length
  return n === 0 ? 'none' : n === own.length ? 'all' : 'some'
}

/** A group that is all selected becomes none; anything else becomes all. */
export function toggleGroup(sel: Selection, items: readonly DiffItem[]): Selection {
  const next = new Set(sel)
  const on = groupCheck(sel, items) !== 'all'
  for (const i of selectable(items)) { if (on) next.add(i.key); else next.delete(i.key) }
  return next
}

export const selectAll = (sel: Selection, visible: readonly DiffItem[]): Selection => new Set([...sel, ...selectable(visible).map((i) => i.key)])
export const selectNone = (): Selection => new Set()

/** Drops keys that are not in a new result. */
export function pruneSelection(sel: Selection, items: readonly DiffItem[]): Selection {
  const keys = new Set(items.map((i) => i.key))
  return new Set([...sel].filter((k) => keys.has(k)))
}

/** The selected keys in the order of the result, so the same selection always makes the same request. */
export const selectedKeys = (sel: Selection, items: readonly DiffItem[]): readonly string[] => items.filter((i) => sel.has(i.key)).map((i) => i.key)
export const planSignature = (keys: readonly string[], direction: Direction): string => `${direction}|${keys.join('\n')}`

// ---- the two sides of a table ----

export type Mark = 'same' | 'added' | 'removed' | 'changed'
export type StructRow = { readonly key: string; readonly left: string | null; readonly right: string | null; readonly mark: Mark }
export type Section = { readonly part: TableChange['part']; readonly title: string; readonly rows: readonly StructRow[] }
export type TableView = { readonly sections: readonly Section[]; /** Changes that match no row (engine, charset, a constraint without a name). */ readonly other: readonly TableChange[] }

export const MARK_CHAR = { same: ' ', added: '+', removed: '-', changed: '~' } as const satisfies Readonly<Record<Mark, string>>

type Entry = { readonly key: string; readonly text: string }
const list = (cols: readonly string[]): string => `(${cols.join(', ')})`

const columnText = (c: DdlColumn): string =>
  [c.name, c.native, c.notNull ? 'NOT NULL' : '', c.default ? `DEFAULT ${c.default}` : '', c.identity ? 'IDENTITY' : ''].filter((x) => x !== undefined && x !== '').join(' ')

function entriesOf(t: DdlTable | undefined, part: TableChange['part']): readonly Entry[] {
  if (!t) return []
  switch (part) {
    case 'column': return t.columns.map((c) => ({ key: c.name, text: columnText(c) }))
    case 'primary_key': return t.primaryKey ? [{ key: 'primary key', text: `${t.primaryKey.name ? `${t.primaryKey.name} ` : ''}${list(t.primaryKey.columns)}` }] : []
    case 'unique': return (t.uniques ?? []).map((u) => ({ key: u.name ?? list(u.columns), text: `UNIQUE ${u.name ? `${u.name} ` : ''}${list(u.columns)}` }))
    case 'check': return (t.checks ?? []).map((c) => ({ key: c.name ?? c.expr, text: `CHECK ${c.name ? `${c.name} ` : ''}(${c.expr})` }))
    case 'foreign_key': return (t.foreignKeys ?? []).map((f) => ({ key: f.name ?? list(f.columns), text: `${f.name ? `${f.name} ` : ''}${list(f.columns)} -> ${f.refTable} ${list(f.refColumns)}` }))
    case 'index': return (t.indexes ?? []).map((x) => ({ key: x.name ?? list(x.columns), text: `${x.unique ? 'UNIQUE ' : ''}INDEX ${x.name ? `${x.name} ` : ''}${list(x.columns)}${x.method ? ` USING ${x.method}` : ''}` }))
    case 'comment': return t.comment ? [{ key: 'comment', text: t.comment }] : []
    default: return []
  }
}

const SECTIONS = [
  { part: 'column', title: 'Columns' }, { part: 'primary_key', title: 'Primary key' }, { part: 'unique', title: 'Unique constraints' },
  { part: 'check', title: 'Check constraints' }, { part: 'foreign_key', title: 'Foreign keys' }, { part: 'index', title: 'Indexes' }, { part: 'comment', title: 'Comment' },
] as const satisfies readonly { part: TableChange['part']; title: string }[]

/** Rows of every part of a table, source on the left. A row is marked from `changes`; a row on one side only is `added` (source) or `removed` (target). */
export function tableView(item: DiffItem): TableView {
  const used = new Set<TableChange>()
  const sections = SECTIONS.map(({ part, title }): Section => {
    const left = entriesOf(item.sourceTable, part)
    const right = entriesOf(item.targetTable, part)
    const keys = [...new Set([...left.map((e) => e.key), ...right.map((e) => e.key)])]
    const rows = keys.map((key): StructRow => {
      const l = left.find((e) => e.key === key)
      const r = right.find((e) => e.key === key)
      const change = item.changes.find((c) => c.part === part && (part === 'primary_key' || part === 'comment' || c.name === key))
      if (change) used.add(change)
      const mark: Mark = l && r ? (change ? 'changed' : 'same') : l ? 'added' : 'removed'
      return { key, left: l?.text ?? null, right: r?.text ?? null, mark }
    })
    return { part, title, rows }
  }).filter((s) => s.rows.length > 0)
  return { sections, other: item.changes.filter((c) => !used.has(c)) }
}

/** Counts of marked rows, for the detail header ("3 differences"). */
export const differenceCount = (v: TableView): number => v.sections.reduce((n, s) => n + s.rows.filter((r) => r.mark !== 'same').length, 0) + v.other.length

// ---- the two sides to compare ----

export type SideDraft = { readonly connectionId: ConnectionId | ''; readonly database: string; readonly schema: string }
export const EMPTY_SIDE: SideDraft = { connectionId: '', database: '', schema: '' }

/** What the core calls the defaults of a connection: its own database and the schema of its session. */
export type SessionDefaults = { readonly catalog: string; readonly schema: string }

/** The request side. The session's own database and schema are left out so the core uses its defaults. */
export function toSide(d: SideDraft, defaults: SessionDefaults | null): DiffSide | null {
  if (d.connectionId === '') return null
  const database = d.database !== '' && d.database !== defaults?.catalog ? d.database : ''
  const schema = d.schema !== '' && (database !== '' || d.schema !== defaults?.schema) ? d.schema : ''
  return { connectionId: d.connectionId, ...(database ? { database } : {}), ...(schema ? { schema } : {}) }
}

/** Tab params are strings: sc/sd/ss for the source side, tc/td/ts for the target side. */
export function paramsOf(source: Partial<SideDraft>, target: Partial<SideDraft> = {}): Readonly<Record<string, string>> {
  const out: Record<string, string> = {}
  const put = (k: string, v: string | undefined) => { if (v) out[k] = v }
  put('sc', source.connectionId); put('sd', source.database); put('ss', source.schema)
  put('tc', target.connectionId); put('td', target.database); put('ts', target.schema)
  return out
}

export function draftsOf(params: Readonly<Record<string, string>>): { readonly source: SideDraft; readonly target: SideDraft } {
  const side = (c: string, d: string, s: string): SideDraft => ({ connectionId: params[c] ? asConnectionId(params[c]) : '', database: params[d] ?? '', schema: params[s] ?? '' })
  return { source: side('sc', 'sd', 'ss'), target: side('tc', 'td', 'ts') }
}

export const describeSide = (s: DiffSideInfo): string => [s.connection, s.database, s.schema].filter((x) => x !== undefined && x !== '').join(' · ')

// ---- the plan ----

export type TargetInfo = { readonly name: string; readonly environment: Environment; readonly mode: AccessMode }

export type Gate =
  | { readonly kind: 'empty' }
  | { readonly kind: 'blocked'; readonly reason: string }
  /** `confirmText` is the name the person must type (destructive plan or production); `needsApproval` is the core's verdict. */
  | { readonly kind: 'ready'; readonly confirmText: string | null; readonly needsApproval: boolean }

export function applyGate(m: MigrationPlan, target: TargetInfo): Gate {
  const p = m.plan
  if (p.empty || p.steps.length === 0) return { kind: 'empty' }
  if (p.approval.verdict === 'block') return { kind: 'blocked', reason: p.approval.reason ?? 'This connection does not allow changes.' }
  if (target.mode === 'read-only') return { kind: 'blocked', reason: `${target.name} is read-only, so nothing can be applied to it.` }
  return { kind: 'ready', confirmText: p.destructive || target.environment === 'prod' ? target.name : null, needsApproval: p.approval.verdict === 'needs-approval' }
}

export const applyLabel = (statements: number, connection: string): string => `Apply ${statements} statement${statements === 1 ? '' : 's'} to ${connection}`

export const transactionNote = (transactional: boolean): string =>
  transactional
    ? 'Runs in one transaction: if a statement fails, none of the changes stay.'
    : 'Each statement commits at once: if one fails, the earlier ones stay applied.'

export const RISK_LABEL = { info: 'Info', warning: 'Warning', destructive: 'Destructive' } as const

export type ScriptMeta = { readonly source: string; readonly target: string; readonly direction: Direction; readonly runsOn: string; /** `YYYY-MM-DD` */ readonly date: string }

const endStatement = (sql: string): string => { const t = sql.trim(); return t.endsWith(';') ? t : `${t};` }

/** The reviewed plan as a .sql file: a header, then each step with its purpose and risks as comments. */
export function scriptText(m: MigrationPlan, meta: ScriptMeta): string {
  const p = m.plan
  const head = [
    '-- DBView schema compare',
    `-- Source: ${meta.source}`,
    `-- Target: ${meta.target}`,
    `-- ${DIRECTION_LABEL[meta.direction]}; the script runs on ${meta.runsOn}`,
    `-- Generated: ${meta.date}`,
    `-- ${p.steps.length} statement${p.steps.length === 1 ? '' : 's'}. ${transactionNote(p.transactional)}`,
    ...(p.warnings ?? []).map((w) => `-- Warning: ${w}`),
  ]
  const steps = p.steps.map((s, i) => [`-- ${i + 1}. ${s.purpose}`, ...(s.risks ?? []).map((r) => `-- ${RISK_LABEL[r.level]}: ${r.text}`), endStatement(s.sql)].join('\n'))
  return `${[head.join('\n'), ...steps].join('\n\n')}\n`
}

export const scriptFileName = (connection: string, date: string): string => `schema-compare-${connection.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'target'}-${date}.sql`

// ---- the result of an apply ----

export type ApplySummary = {
  readonly outcome: 'ok' | 'failed'
  readonly steps: readonly StepResult[]
  readonly rolledBack: boolean
  readonly counts: Readonly<Record<StepResult['status'], number>>
  readonly error: { readonly message: string; readonly hint?: string } | null
}

export function summarizeApply(r: ApplyResponse): ApplySummary {
  const counts = { ok: 0, failed: 0, rolled_back: 0, skipped: 0 }
  for (const s of r.result.steps) counts[s.status]++
  const failed = r.error !== undefined || r.result.failed > 0
  return {
    outcome: failed ? 'failed' : 'ok',
    steps: r.result.steps,
    rolledBack: r.result.rolledBack,
    counts,
    error: r.error ? { message: r.error.message, ...(r.error.hint ? { hint: r.error.hint } : {}) } : failed ? { message: 'A statement failed.' } : null,
  }
}
