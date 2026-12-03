import { useCallback, useMemo, useRef, useState } from 'react'
import { ArrowLeftRight, Play } from 'lucide-react'
import '../../styles/compare.css'
import type { ViewProps } from '../../app/registry'
import { erDiffApi, type ApplyResponse, type DiffItem, type DiffKind, type DiffResult, type DiffSide, type Direction, type MigrationPlan } from '../../api/erdiff'
import { errorMessage, ErrorCode, isCoreError, type CoreError } from '../../api/types'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { useConnections } from '../../state/connections'
import { Detail } from './Detail'
import { ApplyDialog, ApplyResult, PlanPanel, type AfterApply } from './PlanPanel'
import { ResultList } from './ResultList'
import { SidePicker } from './SidePicker'
import { defaultsOf, useSideMeta } from './useSideMeta'
import {
  applyGate, describeSide, DIRECTION_LABEL, draftsOf, filterItems, groupItems, isFiltered, KIND_LABEL, KIND_ORDER, listRows, NO_FILTER, planSignature, pruneSelection,
  selectAll, selectedKeys, selectNone, STATUS_LABEL, STATUS_MARK, toggleGroup, toggleItem, toSide,
  type Filters, type Gate, type Selection, type SideDraft,
} from './model'

type ErrorLike = CoreError | { readonly message: string }
const asError = (e: unknown): ErrorLike => (isCoreError(e) ? e : { message: errorMessage(e) })

type Run =
  | { readonly kind: 'idle' }
  | { readonly kind: 'running' }
  | { readonly kind: 'error'; readonly error: ErrorLike }
  | { readonly kind: 'done'; readonly result: DiffResult; readonly source: DiffSide; readonly target: DiffSide }

type PlanState =
  | { readonly kind: 'none' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'error'; readonly error: ErrorLike }
  | { readonly kind: 'ready'; readonly plan: MigrationPlan; readonly keys: readonly string[]; readonly signature: string; readonly source: DiffSide; readonly target: DiffSide }

type ApplyState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'confirming' }
  | { readonly kind: 'applying' }
  | { readonly kind: 'done'; readonly response: ApplyResponse; readonly after: AfterApply }
  | { readonly kind: 'conflict' }
  | { readonly kind: 'error'; readonly error: ErrorLike }

type Pane = 'details' | 'script'

export function CompareView({ tab }: ViewProps) {
  const initial = useMemo(() => draftsOf(tab.params), [tab.params])
  const [source, setSource] = useState<SideDraft>(initial.source)
  const [target, setTarget] = useState<SideDraft>(initial.target)
  const connections = useConnections((s) => s.items)
  const sourceMeta = useSideMeta(source)
  const targetMeta = useSideMeta(target)

  const [run, setRun] = useState<Run>({ kind: 'idle' })
  const [filters, setFilters] = useState<Filters>(NO_FILTER)
  const [collapsed, setCollapsed] = useState<ReadonlySet<DiffKind>>(new Set())
  const [selection, setSelection] = useState<Selection>(new Set())
  const [currentKey, setCurrentKey] = useState<string | null>(null)
  const [direction, setDirection] = useState<Direction>('to_target')
  const [plan, setPlan] = useState<PlanState>({ kind: 'none' })
  const [apply, setApply] = useState<ApplyState>({ kind: 'idle' })
  const [pane, setPane] = useState<Pane>('details')
  const aborter = useRef<AbortController | null>(null)

  const items = useMemo(() => (run.kind === 'done' ? run.result.items : []), [run])
  const visible = useMemo(() => filterItems(items, filters), [items, filters])
  const rows = useMemo(() => listRows(groupItems(visible), collapsed), [visible, collapsed])
  const keys = selectedKeys(selection, items)
  const hidden = keys.length - visible.filter((i) => selection.has(i.key)).length
  const currentItem = items.find((i) => i.key === currentKey) ?? null

  /** Compares two sides and shows the result. Returns the result, or the message when it failed. */
  const compareSides = useCallback(async (s: DiffSide, t: DiffSide): Promise<{ ok: true; result: DiffResult } | { ok: false; message: string }> => {
    aborter.current?.abort()
    const ctl = new AbortController()
    aborter.current = ctl
    setRun({ kind: 'running' })
    setPlan({ kind: 'none' })
    try {
      const result = await (await erDiffApi()).compare(s, t, ctl.signal)
      if (ctl.signal.aborted) return { ok: false, message: 'Cancelled' }
      setRun({ kind: 'done', result, source: s, target: t })
      setSelection((sel) => pruneSelection(sel, result.items))
      setCurrentKey((k) => (result.items.some((i) => i.key === k) ? k : null))
      return { ok: true, result }
    } catch (e) {
      if (ctl.signal.aborted) return { ok: false, message: 'Cancelled' }
      setRun({ kind: 'error', error: asError(e) })
      return { ok: false, message: errorMessage(e) }
    }
  }, [])

  const sourceSide = toSide(source, defaultsOf(sourceMeta))
  const targetSide = toSide(target, defaultsOf(targetMeta))
  const canRun = sourceMeta.kind === 'ready' && targetMeta.kind === 'ready' && sourceSide !== null && targetSide !== null

  const runCompare = (): void => {
    if (!sourceSide || !targetSide) return
    setApply({ kind: 'idle' })
    setPane('details')
    void compareSides(sourceSide, targetSide)
  }

  const swap = (): void => {
    aborter.current?.abort()
    setSource(target); setTarget(source)
    setRun({ kind: 'idle' }); setPlan({ kind: 'none' }); setApply({ kind: 'idle' }); setSelection(new Set()); setCurrentKey(null); setPane('details')
  }

  const generate = async (): Promise<void> => {
    if (run.kind !== 'done') return
    const planKeys = selectedKeys(selection, run.result.items)
    setPlan({ kind: 'loading' })
    setApply({ kind: 'idle' })
    setPane('script')
    try {
      const m = await (await erDiffApi()).planMigration({ source: run.source, target: run.target, direction, keys: planKeys })
      setPlan({ kind: 'ready', plan: m, keys: planKeys, signature: planSignature(planKeys, direction), source: run.source, target: run.target })
    } catch (e) {
      setPlan({ kind: 'error', error: asError(e) })
    }
  }

  const appliedConnection = (p: Extract<PlanState, { kind: 'ready' }>) => {
    const side = p.plan.direction === 'to_target' ? p.target : p.source
    return connections.find((c) => c.id === side.connectionId)
  }

  const doApply = async (p: Extract<PlanState, { kind: 'ready' }>, gate: Extract<Gate, { kind: 'ready' }>): Promise<void> => {
    setApply({ kind: 'applying' })
    try {
      const response = await (await erDiffApi()).applyMigration({
        source: p.source, target: p.target, direction: p.plan.direction, keys: p.keys, fingerprint: p.plan.plan.fingerprint,
        ...(gate.needsApproval ? { approved: true } : {}),
      })
      setApply({ kind: 'done', response, after: { kind: 'comparing' } })
      const again = await compareSides(p.source, p.target)
      const after: AfterApply = !again.ok ? { kind: 'failed', message: again.message } : again.result.identical ? { kind: 'same' } : { kind: 'differs', count: again.result.items.length }
      setApply({ kind: 'done', response, after })
    } catch (e) {
      setApply(isCoreError(e) && e.code === ErrorCode.Conflict ? { kind: 'conflict' } : { kind: 'error', error: asError(e) })
    }
  }

  const compareAgain = (): void => {
    if (run.kind !== 'done') return
    setApply({ kind: 'idle' })
    setPane('details')
    void compareSides(run.source, run.target)
  }

  const onToggleItem = useCallback((item: DiffItem) => setSelection((s) => toggleItem(s, item)), [])
  const onToggleGroup = useCallback((group: readonly DiffItem[]) => setSelection((s) => toggleGroup(s, group)), [])
  const onToggleExpand = useCallback((kind: DiffKind) => setCollapsed((c) => { const n = new Set(c); if (!n.delete(kind)) n.add(kind); return n }), [])
  const onOpen = useCallback((item: DiffItem) => { setCurrentKey(item.key); setPane('details') }, [])

  const planReady = plan.kind === 'ready' ? plan : null
  const planTarget = planReady ? appliedConnection(planReady) : undefined
  const gate: Gate | null = planReady ? (planTarget ? applyGate(planReady.plan, { name: planTarget.name, environment: planTarget.environment, mode: planTarget.mode }) : { kind: 'blocked', reason: 'The connection this script would change no longer exists.' }) : null
  const stale = planReady ? planReady.signature !== planSignature(keys, direction) : false
  const sourceName = run.kind === 'done' ? describeSide(run.result.source) : ''
  const targetName = run.kind === 'done' ? describeSide(run.result.target) : ''

  return (
    <div className="cmp">
      <form className="cmp-head" aria-label="Schemas to compare" onSubmit={(e) => { e.preventDefault(); if (canRun) runCompare() }}>
        <div className="cmp-sides">
          <SidePicker label="Source" draft={source} meta={sourceMeta} connections={connections} onChange={setSource} />
          <SidePicker label="Target" draft={target} meta={targetMeta} connections={connections} onChange={setTarget} />
        </div>
        <button type="button" className="btn icon" aria-label="Swap source and target" title="Swap source and target" onClick={swap}><ArrowLeftRight size={16} /></button>
        <button type="submit" className="btn primary cmp-run" disabled={!canRun || run.kind === 'running'}><Play size={14} /> Run compare</button>
      </form>

      <div className="cmp-body">
        <div className="cmp-list-col">
          {run.kind === 'idle' && <EmptyState title="Choose two schemas" hint="Pick a source and a target above, then run the compare. Nothing is changed by comparing." />}
          {run.kind === 'running' && <Skeleton rows={8} />}
          {run.kind === 'error' && <ErrorState error={run.error} onRetry={canRun ? runCompare : undefined} />}
          {run.kind === 'done' && (
            <>
              <div className="cmp-summary" role="status" aria-label="Summary">
                <span className="chip cmp-chip added">{STATUS_MARK.added} {run.result.counts.added} {STATUS_LABEL.added.toLowerCase()}</span>
                <span className="chip cmp-chip removed">{STATUS_MARK.removed} {run.result.counts.removed} {STATUS_LABEL.removed.toLowerCase()}</span>
                <span className="chip cmp-chip changed">{STATUS_MARK.changed} {run.result.counts.changed} changed</span>
                <span className="chip">{run.result.counts.same} same</span>
              </div>
              {run.result.notes.length > 0 && <ul className="cmp-notes" aria-label="Notes">{run.result.notes.map((n, i) => <li key={i}>{n}</li>)}</ul>}
              {run.result.identical || items.length === 0 ? (
                <EmptyState title="The schemas are the same" hint="There is nothing to change." />
              ) : (
                <>
                  <div className="cmp-filters">
                    <select className="input" aria-label="Filter by kind" value={filters.kind} onChange={(e) => setFilters({ ...filters, kind: e.target.value === 'all' ? 'all' : (KIND_ORDER.find((k) => k === e.target.value) ?? 'all') })}>
                      <option value="all">All kinds</option>
                      {KIND_ORDER.map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}
                    </select>
                    <select className="input" aria-label="Filter by status" value={filters.status} onChange={(e) => setFilters({ ...filters, status: e.target.value === 'added' || e.target.value === 'removed' || e.target.value === 'changed' ? e.target.value : 'all' })}>
                      <option value="all">Any status</option>
                      <option value="added">{STATUS_LABEL.added}</option>
                      <option value="removed">{STATUS_LABEL.removed}</option>
                      <option value="changed">{STATUS_LABEL.changed}</option>
                    </select>
                    <input className="input" type="search" aria-label="Search differences" placeholder="Search by name" value={filters.text} onChange={(e) => setFilters({ ...filters, text: e.target.value })} />
                  </div>
                  <div className="cmp-select">
                    <button className="btn" onClick={() => setSelection((s) => selectAll(s, visible))} disabled={visible.every((i) => !i.plannable)}>Select all</button>
                    <button className="btn" onClick={() => setSelection(selectNone())} disabled={keys.length === 0}>Select none</button>
                    <span className="cmp-sub" role="status" aria-label="Selection">{keys.length} selected{hidden > 0 ? `, ${hidden} hidden by filters` : ''}</span>
                  </div>
                  {visible.length === 0
                    ? <EmptyState title="Nothing matches" hint="Change the filters to see more." action={isFiltered(filters) ? { label: 'Clear filters', onClick: () => setFilters(NO_FILTER) } : undefined} />
                    : <ResultList rows={rows} selection={selection} current={currentKey} onToggleItem={onToggleItem} onToggleGroup={onToggleGroup} onToggleExpand={onToggleExpand} onOpen={onOpen} />}
                  <div className="cmp-plan-bar">
                    <fieldset className="cmp-dir">
                      <legend>Direction</legend>
                      {(['to_target', 'to_source'] as const).map((d) => (
                        <label key={d} className="check"><input type="radio" name={`dir-${tab.id}`} checked={direction === d} onChange={() => setDirection(d)} /> {DIRECTION_LABEL[d]}</label>
                      ))}
                    </fieldset>
                    <button className="btn primary" disabled={keys.length === 0 || plan.kind === 'loading'} onClick={() => void generate()}>Generate script</button>
                  </div>
                </>
              )}
            </>
          )}
        </div>

        <div className="cmp-main">
          <div className="subtabs" role="tablist" aria-label="View">
            <button role="tab" className="subtab" id={`${tab.id}-t-details`} aria-selected={pane === 'details'} aria-controls={`${tab.id}-p-details`} tabIndex={pane === 'details' ? 0 : -1} onClick={() => setPane('details')}>Details</button>
            <button role="tab" className="subtab" id={`${tab.id}-t-script`} aria-selected={pane === 'script'} aria-controls={`${tab.id}-p-script`} tabIndex={pane === 'script' ? 0 : -1} onClick={() => setPane('script')}>Script</button>
          </div>
          {pane === 'details' && (
            <div role="tabpanel" id={`${tab.id}-p-details`} aria-labelledby={`${tab.id}-t-details`} className="cmp-pane" tabIndex={0}>
              {run.kind === 'done' ? <Detail item={currentItem} sourceName={sourceName} targetName={targetName} /> : <EmptyState title="No result yet" hint="Run a compare to see both sides here." />}
            </div>
          )}
          {pane === 'script' && (
            <div role="tabpanel" id={`${tab.id}-p-script`} aria-labelledby={`${tab.id}-t-script`} className="cmp-pane" tabIndex={0}>
              {apply.kind === 'done' && <ApplyResult response={apply.response} after={apply.after} onRetry={compareAgain} />}
              {apply.kind === 'conflict' && <ErrorState error={{ message: 'The schemas changed since you reviewed the plan', hint: 'Nothing was applied. Compare again, then generate a new script.', code: ErrorCode.Conflict }} extra={<button className="btn primary" onClick={compareAgain}>Compare again</button>} />}
              {apply.kind === 'error' && <ErrorState error={apply.error} extra={<button className="btn" onClick={compareAgain}>Compare again</button>} />}
              {apply.kind !== 'done' && apply.kind !== 'conflict' && apply.kind !== 'error' && (
                <>
                  {plan.kind === 'none' && <EmptyState title="No script yet" hint="Select the differences to change, choose a direction and press Generate script." />}
                  {plan.kind === 'loading' && <Skeleton rows={6} />}
                  {plan.kind === 'error' && <ErrorState error={plan.error} onRetry={() => void generate()} />}
                  {planReady && gate && (
                    <PlanPanel plan={planReady.plan} target={planTarget} gate={gate} direction={planReady.plan.direction} stale={stale} sourceName={sourceName} targetName={targetName} busy={apply.kind === 'applying'} onApply={() => setApply({ kind: 'confirming' })} />
                  )}
                </>
              )}
            </div>
          )}
        </div>
      </div>

      {apply.kind === 'confirming' && planReady && gate?.kind === 'ready' && (
        <ApplyDialog plan={planReady.plan} target={planTarget} gate={gate} onCancel={() => setApply({ kind: 'idle' })} onConfirm={() => void doApply(planReady, gate)} />
      )}
    </div>
  )
}
