import { useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, CheckCircle2, CircleSlash, Copy, Info, Loader2, ShieldAlert, XCircle } from 'lucide-react'
import type { ddl } from '../../api/data'
import { CoreError, ErrorCode, errorMessage, type ConnectionId } from '../../api/types'
import { ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { applyGate, MODE_TEXT, outcome, planRisks, planScript, riskLabel, riskLevel, statusLabel, type RiskLevel } from './planModel'
import { refreshAfterDdl } from './refresh'

type PlanState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'error'; readonly error: unknown }
  | { readonly kind: 'ready'; readonly plan: ddl.Plan }

/** Asks the core for the plan of `spec` (after a short pause while typing). Nothing runs. */
export function usePlan(connectionId: ConnectionId, spec: ddl.Spec | null, nonce = 0): { readonly state: PlanState; readonly replan: () => void } {
  const [state, setState] = useState<PlanState>({ kind: 'idle' })
  const [again, setAgain] = useState(0)
  const key = spec ? JSON.stringify(spec) : ''
  const latest = useRef(0)
  useEffect(() => {
    if (!spec) { setState({ kind: 'idle' }); return }
    const mine = ++latest.current
    setState((s) => (s.kind === 'ready' ? s : { kind: 'loading' }))
    const id = setTimeout(() => {
      getApi().data.ddlPlan(connectionId, spec).then(
        (plan) => { if (mine === latest.current) setState({ kind: 'ready', plan }) },
        (error: unknown) => { if (mine === latest.current) setState({ kind: 'error', error }) },
      )
    }, 300)
    return () => clearTimeout(id)
    // `key` stands for `spec`: the same content must not plan twice.
  }, [connectionId, key, nonce, again]) // eslint-disable-line react-hooks/exhaustive-deps
  return { state, replan: () => setAgain((n) => n + 1) }
}

const RISK_ICON: Record<RiskLevel, typeof Info> = { info: Info, warning: AlertTriangle, destructive: ShieldAlert }

export function RiskChip({ level, code, text }: { level: RiskLevel; code: string; text?: string }) {
  const Icon = RISK_ICON[level]
  return <span className={`chip risk ${level}`} title={text} data-risk={code}><Icon size={12} aria-hidden /> {riskLabel(code)}<span className="sr-only"> ({level})</span></span>
}

type ApplyState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'running'; readonly startedAt: number }
  | { readonly kind: 'cancelled' }
  | { readonly kind: 'done'; readonly applied: ddl.Applied }
  | { readonly kind: 'refused'; readonly error: unknown }

export type PlanPanelProps = {
  readonly connectionId: ConnectionId
  /** null: nothing to plan yet (the form is not valid). */
  readonly spec: ddl.Spec | null
  readonly onApplied?: (a: ddl.Applied) => void
  /** Shown when `spec` is null. */
  readonly idleText?: string
}

export function PlanPanel({ connectionId, spec, onApplied, idleText = 'Fill in the form to see the SQL.' }: PlanPanelProps) {
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const toast = useUi((s) => s.toast)
  const { state, replan } = usePlan(connectionId, spec)
  const [apply, setApply] = useState<ApplyState>({ kind: 'idle' })
  const [reviewed, setReviewed] = useState(false)
  const key = spec ? JSON.stringify(spec) : ''
  // A changed spec is a new plan: the confirmation and the old result no longer apply.
  useEffect(() => { setReviewed(false); setApply((a) => (a.kind === 'running' ? a : { kind: 'idle' })) }, [key])
  const plan = state.kind === 'ready' ? state.plan : null
  const gate = useMemo(() => (plan ? applyGate(plan, conn?.mode ?? null) : null), [plan, conn?.mode])

  const abort = useRef<AbortController | null>(null)
  const run = async () => {
    if (!spec || !plan || gate?.kind !== 'confirm') return
    const ctl = new AbortController()
    abort.current = ctl
    setApply({ kind: 'running', startedAt: Date.now() })
    try {
      const r = await getApi().data.ddlApply(connectionId, spec, plan.fingerprint, gate.approve, ctl.signal)
      setApply({ kind: 'done', applied: r.result })
      if (r.result.completed > 0) { refreshAfterDdl(connectionId); onApplied?.(r.result) }
      if (r.error && r.result.failed === 0) toast(r.error.message, 'danger')
    } catch (e) {
      if (ctl.signal.aborted) {
        // The answer was never read: show what the database has now (a plan only holds what is still missing).
        setApply({ kind: 'cancelled' }); refreshAfterDdl(connectionId); replan(); return
      }
      setApply({ kind: 'refused', error: e })
      if (e instanceof CoreError && e.code === ErrorCode.Conflict) replan() // the database moved on: show the new plan
    }
  }

  if (!spec) return <p className="muted plan-idle">{idleText}</p>
  if (state.kind === 'idle' || state.kind === 'loading') return <Skeleton rows={4} />
  if (state.kind === 'error') return <ErrorState error={state.error instanceof CoreError ? state.error : { message: errorMessage(state.error) }} onRetry={replan} />
  const p = state.plan
  const risks = planRisks(p)
  const steps = p.steps ?? []
  const running = apply.kind === 'running'
  return (
    <div className="plan" data-testid="plan" data-empty={p.empty}>
      <p className={`mode-note ${conn?.mode ?? ''}`} data-testid="mode-note">{conn ? MODE_TEXT[conn.mode] : ''}</p>
      {p.empty ? (
        <p className="banner" data-testid="plan-empty"><CheckCircle2 size={16} aria-hidden /> Nothing to change: the database already matches.</p>
      ) : (
        <>
          <div className="plan-head">
            <span>{p.server.product} {p.server.version.split(' ')[0]}</span>
            <span className="chip">{p.transactional ? 'One transaction: a failure undoes everything' : 'Each statement commits on its own'}</span>
            {p.destructive && <span className="chip risk destructive" data-testid="destructive"><ShieldAlert size={12} aria-hidden /> Destructive</span>}
            {risks.map((r) => <RiskChip key={r.code} level={r.level} code={r.code} text={r.text} />)}
          </div>
          {(p.warnings ?? []).map((w) => <p key={w} className="banner warn" role="note"><AlertTriangle size={14} aria-hidden /> {w}</p>)}
          {(p.dependencies ?? []).length > 0 && (
            <div className="deps" data-testid="dependencies">
              <h3>Depends on this</h3>
              <ul className="list">{(p.dependencies ?? []).map((d) => <li key={`${d.kind}:${d.name}`} className="list-row"><span className="chip">{d.kind.replace('_', ' ')}</span><strong>{d.name}</strong><span className="muted">{d.detail}</span></li>)}</ul>
            </div>
          )}
          <ol className="plan-steps" aria-label="Statements">
            {steps.map((s, i) => {
              const res = apply.kind === 'done' ? apply.applied.steps?.find((r) => r.index === i + 1) : undefined
              return (
                <li key={i} data-testid="step" data-status={res?.status}>
                  <div className="step-head"><span className="step-no">{i + 1}</span><span>{s.purpose}</span>
                    {(s.risks ?? []).filter((r) => r.level !== 'info').map((r) => <RiskChip key={r.code} level={riskLevel(r.level)} code={r.code} text={r.text} />)}
                    {res && <span className={`chip status ${res.status}`} data-testid="step-status">{statusIcon(res.status)} {statusLabel(res.status)}</span>}
                  </div>
                  <pre className="mono sql" tabIndex={0} aria-label={`Statement ${i + 1}`}>{s.sql}</pre>
                  {res?.errorMessage && <p className="field-error" role="alert">{res.errorMessage}{res.errorCode ? ` (${res.errorCode})` : ''}</p>}
                </li>
              )
            })}
          </ol>
          <div className="fingerprint">
            <span className="muted">Plan fingerprint</span> <code className="mono" data-testid="fingerprint">{p.fingerprint}</code>
            <button className="btn ghost icon" aria-label="Copy the SQL" title="Copy the SQL" onClick={() => { void navigator.clipboard.writeText(planScript(p)).then(() => toast('SQL copied')) }}><Copy size={14} /></button>
          </div>
        </>
      )}
      {gate?.kind === 'blocked' && <p className="banner danger" role="alert" data-testid="blocked"><CircleSlash size={16} aria-hidden /> {gate.why}</p>}
      {gate?.kind === 'confirm' && apply.kind !== 'done' && (
        <div className="confirm">
          <label className="check"><input type="checkbox" checked={reviewed} onChange={(e) => setReviewed(e.target.checked)} data-testid="reviewed" />
            {gate.approve ? 'I have read the statements and approve running them on this connection.' : 'I have read the statements and want to run them.'}</label>
          <button className={`btn ${gate.destructive ? 'danger' : 'primary'}`} disabled={!reviewed || running} onClick={() => { void run() }} data-testid="apply">
            {running ? 'Running...' : gate.approve ? 'Approve and run' : gate.destructive ? 'Run destructive changes' : `Run ${steps.length} statement${steps.length === 1 ? '' : 's'}`}
          </button>
        </div>
      )}
      {apply.kind === 'running' && <ApplyProgress startedAt={apply.startedAt} steps={steps.length} transactional={p.transactional} onCancel={() => abort.current?.abort()} />}
      {apply.kind === 'cancelled' && (
        <p className="banner warn" role="status" data-testid="apply-cancelled"><AlertTriangle size={14} aria-hidden /> <span><strong>Cancelled.</strong> {p.transactional ? 'This database runs the plan in one transaction, so a cancel leaves nothing behind.' : 'This database commits each statement on its own: the ones that had finished stay applied.'} The plan above was read again from the database.</span></p>
      )}
      {apply.kind === 'refused' && <ErrorState error={apply.error instanceof CoreError ? apply.error : { message: errorMessage(apply.error) }} />}
      {apply.kind === 'done' && <Outcome applied={apply.applied} />}
    </div>
  )
}

/** Shown while Apply runs: the core reports no per-statement progress, so this says what is running and for how long, and offers Cancel. */
function ApplyProgress({ startedAt, steps, transactional, onCancel }: { startedAt: number; steps: number; transactional: boolean; onCancel: () => void }) {
  const [secs, setSecs] = useState(0)
  useEffect(() => {
    const id = setInterval(() => setSecs(Math.floor((Date.now() - startedAt) / 1000)), 500)
    return () => clearInterval(id)
  }, [startedAt])
  return (
    <div className="apply-progress" role="status" aria-live="polite" data-testid="apply-progress">
      <Loader2 size={16} className="spin" aria-hidden />
      <span><strong>Running {steps} statement{steps === 1 ? '' : 's'}</strong> <span className="muted">{secs} s{transactional ? ' · in one transaction' : ''}</span></span>
      <span className="bar" data-indeterminate="true" aria-hidden><span style={{ width: '30%' }} /></span>
      <button className="btn" onClick={onCancel} data-testid="apply-cancel">Cancel</button>
    </div>
  )
}

const statusIcon = (s: string) => (s === 'ok' ? <CheckCircle2 size={12} aria-hidden /> : s === 'failed' ? <XCircle size={12} aria-hidden /> : <CircleSlash size={12} aria-hidden />)

/** The result of an apply with each step: kept by a screen that reloads its plan after the apply, so the result stays visible. */
export function AppliedSummary({ applied }: { applied: ddl.Applied }) {
  return (
    <div className="plan" data-testid="applied-summary">
      <Outcome applied={applied} />
      <ol className="plan-steps" aria-label="Steps that ran">
        {(applied.steps ?? []).map((r) => (
          <li key={r.index} data-testid="applied-step" data-status={r.status}>
            <div className="step-head"><span className="step-no">{r.index}</span><span className={`chip status ${r.status}`}>{statusIcon(r.status)} {statusLabel(r.status)}</span></div>
            {r.errorMessage && <p className="field-error" role="alert">{r.errorMessage}{r.errorCode ? ` (${r.errorCode})` : ''}</p>}
          </li>
        ))}
      </ol>
    </div>
  )
}

function Outcome({ applied }: { applied: ddl.Applied }) {
  const o = outcome(applied)
  return (
    <p className={`banner ${o.tone === 'ok' ? '' : 'danger'}`} role="status" data-testid="apply-result" data-tone={o.tone}>
      {o.tone === 'ok' ? <CheckCircle2 size={16} aria-hidden /> : <XCircle size={16} aria-hidden />}<span><strong>{o.headline}</strong> {o.detail}</span>
    </p>
  )
}
