import { useId, useState } from 'react'
import { Copy, Download } from 'lucide-react'
import type { ApplyResponse, Direction, MigrationPlan, PlanStep } from '../../api/erdiff'
import type { ConnectionSummary } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { EmptyState } from '../../components/States'
import { applyLabel, DIRECTION_LABEL, RISK_LABEL, scriptFileName, scriptText, summarizeApply, transactionNote, type ApplySummary, type Gate } from './model'

/** What happened to the apply and to the compare that follows it. */
export type AfterApply =
  | { readonly kind: 'comparing' }
  | { readonly kind: 'same' }
  | { readonly kind: 'differs'; readonly count: number }
  | { readonly kind: 'failed'; readonly message: string }

function download(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 0)
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false)
  return (
    <button className="btn ghost" aria-label={done ? 'Copied' : label} onClick={() => { void navigator.clipboard.writeText(text).then(() => { setDone(true); window.setTimeout(() => setDone(false), 1500) }, () => undefined) }}>
      <Copy size={14} /> {done ? 'Copied' : 'Copy'}
    </button>
  )
}

function Step({ step, n }: { step: PlanStep; n: number }) {
  return (
    <li className="cmp-step" aria-label={`Step ${n}`}>
      <div className="step-head">
        <span className="step-no" aria-hidden="true">{n}</span>
        <strong>{step.purpose}</strong>
        <span className="chip">{step.kind}</span>
        {step.check && <span className="chip">check only</span>}
        <span className="cmp-grow" />
        <CopyButton text={step.sql} label={`Copy step ${n}`} />
      </div>
      {(step.risks ?? []).length > 0 && (
        <ul className="cmp-risks" aria-label={`Risks of step ${n}`}>
          {(step.risks ?? []).map((r, i) => <li key={i} title={r.code}><span className={`chip risk ${r.level}`}>{RISK_LABEL[r.level]}</span> {r.text}</li>)}
        </ul>
      )}
      <pre className="sql mono" tabIndex={0}>{step.sql}</pre>
    </li>
  )
}

export type PlanPanelProps = {
  readonly plan: MigrationPlan
  readonly target: ConnectionSummary | undefined
  readonly gate: Gate
  readonly direction: Direction
  readonly stale: boolean
  readonly sourceName: string
  readonly targetName: string
  readonly busy: boolean
  readonly onApply: () => void
}

/** The reviewed plan: where it runs, the verdict, every statement with its risks, and the ways to take it away (save, copy) or run it. */
export function PlanPanel({ plan: m, target, gate, direction, stale, sourceName, targetName, busy, onApply }: PlanPanelProps) {
  const p = m.plan
  const env = target?.environment ?? 'dev'
  const script = () => scriptText(m, { source: sourceName, target: targetName, direction, runsOn: target?.name ?? p.connection, date: new Date().toISOString().slice(0, 10) })
  return (
    <div className="plan cmp-plan" aria-label="Script review" role="region">
      <div className={`cmp-target ${env}`} data-env={env}>
        <span>Runs on</span>
        <strong>{target?.name ?? p.connection}</strong>
        <span className={`badge ${env}`}>{env === 'prod' ? 'production' : env}</span>
        {target && <span className="badge">{target.mode}</span>}
        <span className="cmp-sub">{p.dialect}{m.applies.schema ? ` · ${m.applies.schema}` : ''}</span>
        <span className="cmp-grow" />
        <span className="chip">{DIRECTION_LABEL[direction]}</span>
      </div>

      {stale && <p className="mode-note ask" role="status">The selection or direction changed after this script was made. Generate the script again before applying.</p>}
      {gate.kind === 'blocked' && <p className="mode-note read-only" role="alert"><strong>Apply is blocked.</strong> {gate.reason}</p>}
      {gate.kind === 'ready' && gate.needsApproval && <p className="mode-note ask"><strong>Needs your confirmation.</strong> {p.approval.reason ?? 'This connection asks before it changes anything.'}</p>}
      {p.destructive && <p className="mode-note read-only"><strong>This plan removes data or objects.</strong> Read the risks below before you apply it.</p>}
      <p className="mode-note">{transactionNote(p.transactional)}</p>
      {(p.warnings ?? []).length > 0 && (
        <ul className="cmp-list" aria-label="Warnings">{(p.warnings ?? []).map((w, i) => <li key={i}><span className="chip risk warning">Warning</span> {w}</li>)}</ul>
      )}
      {m.skipped.length > 0 && (
        <details open className="opts">
          <summary>{m.skipped.length} left out of the script</summary>
          <ul className="cmp-list">{m.skipped.map((s) => <li key={s.key}><code className="mono">{s.key}</code>: {s.reason}</li>)}</ul>
        </details>
      )}

      {gate.kind === 'empty' ? <EmptyState title="Nothing to change" hint="The selected items need no statements." /> : (
        <ol className="plan-steps" aria-label="Statements">{p.steps.map((s, i) => <Step key={i} step={s} n={i + 1} />)}</ol>
      )}

      <div className="row-actions cmp-actions">
        <button className="btn" disabled={gate.kind === 'empty'} onClick={() => download(scriptFileName(target?.name ?? p.connection, new Date().toISOString().slice(0, 10)), script())}><Download size={14} /> Save script</button>
        <CopyButton text={gate.kind === 'empty' ? '' : script()} label="Copy script" />
        <span className="cmp-grow" />
        <button className={`btn ${p.destructive || env === 'prod' ? 'danger' : 'primary'}`} disabled={gate.kind !== 'ready' || stale || busy} onClick={onApply}>
          {busy ? 'Applying…' : applyLabel(p.steps.length, target?.name ?? p.connection)}
        </button>
      </div>
    </div>
  )
}

export type ApplyDialogProps = {
  readonly plan: MigrationPlan
  readonly target: ConnectionSummary | undefined
  readonly gate: Extract<Gate, { kind: 'ready' }>
  readonly onCancel: () => void
  readonly onConfirm: () => void
}

/** The last question before anything runs. A destructive plan or a production connection asks for the connection name. */
export function ApplyDialog({ plan: m, target, gate, onCancel, onConfirm }: ApplyDialogProps) {
  const name = target?.name ?? m.plan.connection
  const [typed, setTyped] = useState('')
  const id = useId()
  const ok = gate.confirmText === null || typed === gate.confirmText
  const risky = m.plan.destructive || target?.environment === 'prod'
  return (
    <Dialog
      title={`Apply to ${name}`} onClose={onCancel}
      footer={<>
        <button className="btn" onClick={onCancel}>Cancel</button>
        <button className={`btn ${risky ? 'danger' : 'primary'}`} disabled={!ok} onClick={onConfirm}>{applyLabel(m.plan.steps.length, name)}</button>
      </>}
    >
      <p>This changes <strong>{name}</strong>{target ? <> (<span className={`badge ${target.environment}`}>{target.environment === 'prod' ? 'production' : target.environment}</span>)</> : null} with {m.plan.steps.length} statement{m.plan.steps.length === 1 ? '' : 's'}.</p>
      <p>{transactionNote(m.plan.transactional)}</p>
      {m.plan.destructive && <p className="mode-note read-only"><strong>Some statements remove data or objects</strong> and cannot be undone from here.</p>}
      {gate.needsApproval && <p className="mode-note ask">{m.plan.approval.reason ?? 'This connection asks before it changes anything. Applying confirms it.'}</p>}
      {gate.confirmText !== null && (
        <div className="field">
          <label htmlFor={id}>Type <strong>{gate.confirmText}</strong> to confirm</label>
          <input id={id} className="input" value={typed} autoComplete="off" spellCheck={false} onChange={(e) => setTyped(e.target.value)} />
        </div>
      )}
    </Dialog>
  )
}

/** What the apply did, step by step, and what the compare afterwards found. */
export function ApplyResult({ response, after, onRetry }: { readonly response: ApplyResponse; readonly after: AfterApply; readonly onRetry: () => void }) {
  const s: ApplySummary = summarizeApply(response)
  return (
    <section className="cmp-applied" aria-label="Apply result">
      <h3>{s.outcome === 'ok' ? `Applied ${s.counts.ok} statement${s.counts.ok === 1 ? '' : 's'}` : 'The apply stopped'}</h3>
      {s.error && (
        <div className="mode-note read-only" role="alert">
          <strong>{s.error.message.replace(/[.\s]*$/, '')}.</strong>{s.error.hint ? <> {s.error.hint}</> : null}
          {s.rolledBack && !/rolled back/i.test(`${s.error.message} ${s.error.hint ?? ''}`) && <> The changes were rolled back.</>}
        </div>
      )}
      <div role="status" className="cmp-after">
        {after.kind === 'comparing' && 'Comparing again…'}
        {after.kind === 'same' && <strong>The schemas are now the same.</strong>}
        {after.kind === 'differs' && <>The schemas still differ in {after.count} item{after.count === 1 ? '' : 's'}.</>}
        {after.kind === 'failed' && <>The compare afterwards failed: {after.message} <button className="btn" onClick={onRetry}>Compare again</button></>}
      </div>
      <ol className="plan-steps" aria-label="Results">
        {s.steps.map((r) => (
          <li key={r.index}>
            <div className="step-head">
              <span className="step-no" aria-hidden="true">{r.index}</span>
              <span className={`chip status ${r.status}`}>{r.status.replace('_', ' ')}</span>
              <span className="cmp-sub">{r.durationMs} ms</span>
            </div>
            <pre className="sql mono">{r.sql}</pre>
            {r.errorMessage && <p className="field-error" role="alert">{r.errorMessage}</p>}
          </li>
        ))}
      </ol>
    </section>
  )
}
