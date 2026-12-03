import { useState } from 'react'
import { Pin } from 'lucide-react'
import type { ExecutionId } from '../../api/types'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { ErrorState } from '../../components/States'
import { formatDuration, rowsLabel } from '../../lib/format'
import { useConsoles, type ConsoleRun } from '../../state/consoles'
import { useUi } from '../../state/ui'
import { HistoryPanel } from './HistoryPanel'
import { OutputLog } from './OutputLog'
import { PlanView } from './PlanView'
import type { ResultModel } from './resultModel'
import { ResultView, type ResultContext } from './ResultView'
import { useResults } from './useResult'

type Active = { readonly kind: 'result'; readonly id: string } | { readonly kind: 'plan' } | { readonly kind: 'output' } | { readonly kind: 'messages' } | { readonly kind: 'history' }

const shortSql = (s: string): string => { const one = s.replace(/\s+/g, ' ').trim(); return one.length > 28 ? `${one.slice(0, 28)}…` : one }

function tabTitle(m: ResultModel, name: string | undefined): string {
  const st = m.state
  const stat = st.status === 'done' ? (m.hasRows ? rowsLabel(m.rowCount) : 'done') + ` · ${formatDuration(st.durationMs)}` : st.status === 'failed' ? 'failed' : st.status === 'cancelled' ? 'cancelled' : 'running'
  return `${name ?? `${m.info?.statementIndex ?? ''} ${shortSql(m.info?.sql ?? '')}`} · ${stat}`
}

export type ResultsPanelProps = { run: ConsoleRun; onPin: (id: ExecutionId) => void; onUseSql: (sql: string) => void; tabId: string; ctx: ResultContext }

export function ResultsPanel({ run, onPin, onUseSql, tabId, ctx }: ResultsPanelProps) {
  useResults(run.models)
  const [menu, setMenu] = useState<{ x: number; y: number; id: string } | null>(null)
  const rename = useConsoles((s) => s.rename)
  const closeResults = useConsoles((s) => s.closeResults)
  const openDialog = useUi((s) => s.openDialog)
  const [active, setActive] = useState<Active>({ kind: 'result', id: run.models[0]?.id ?? '' })
  const [histKey, setHistKey] = useState(0)
  const firstId = run.models.find((m) => !run.pinned.includes(m.id))?.id ?? run.models[0]?.id
  const sig = run.models.map((m) => m.id).join(',')
  const allDone = run.models.every((m) => m.finished)
  // Adjust state while rendering when the inputs change (no effect needed): a new run shows its
  // first result, a failed call shows Messages, and the history list refreshes when statements finish.
  const [seen, setSeen] = useState({ sig, error: run.error, allDone, plan: run.plan })
  if (seen.sig !== sig || seen.error !== run.error || seen.allDone !== allDone || seen.plan !== run.plan) {
    setSeen({ sig, error: run.error, allDone, plan: run.plan })
    if (run.plan && seen.plan?.sql !== run.plan.sql || (run.plan?.kind === 'running' && seen.plan?.kind !== 'running')) setActive({ kind: 'plan' })
    if (seen.sig !== sig && firstId) setActive({ kind: 'result', id: firstId })
    else if (seen.error !== run.error && run.error) setActive({ kind: 'messages' })
    if (seen.sig !== sig || (allDone && !seen.allDone)) setHistKey((k) => k + 1)
  }

  const tabs: { key: string; label: React.ReactNode; active: Active }[] = [
    ...run.models.map((m) => ({ key: `r:${m.id}`, label: <>{run.pinned.includes(m.id) && <Pin size={12} aria-label="pinned" />} {tabTitle(m, run.names[m.id])}</>, active: { kind: 'result', id: m.id } as Active })),
    ...(run.models.length > 1 ? [{ key: 'output', label: 'Output', active: { kind: 'output' } as Active }] : []),
    ...(run.plan ? [{ key: 'plan', label: 'Plan', active: { kind: 'plan' } as Active }] : []),
    { key: 'messages', label: 'Messages', active: { kind: 'messages' } },
    { key: 'history', label: 'History', active: { kind: 'history' } },
  ]
  const activeKey = active.kind === 'result' ? `r:${active.id}` : active.kind
  const current = active.kind === 'result' ? run.models.find((m) => m.id === active.id) : undefined

  const onKey = (e: React.KeyboardEvent) => {
    const i = tabs.findIndex((t) => t.key === activeKey)
    const next = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : -1
    if (next >= 0 && tabs[next]) { e.preventDefault(); setActive(tabs[next].active); document.getElementById(`rt-${tabId}-${tabs[next].key}`)?.focus() }
  }

  const menuItems = (mid: string): readonly MenuItem[] => {
    const id = run.models.find((m) => m.id === mid)?.id
    return id === undefined ? [] : [
    { kind: 'item', label: run.pinned.includes(id) ? 'Unpin' : 'Pin', onSelect: () => onPin(id) },
    { kind: 'item', label: 'Rename…', onSelect: () => openDialog({ kind: 'prompt', title: 'Rename result', label: 'Name', initial: run.names[id] ?? '', action: 'Rename', optional: true, onSubmit: (v) => { rename(tabId, id, v) } }) },
    { kind: 'separator' },
    { kind: 'item', label: 'Close', onSelect: () => closeResults(tabId, (x) => x !== id) },
    { kind: 'item', label: 'Close others', disabled: run.models.length < 2 ? 'This is the only result.' : undefined, onSelect: () => closeResults(tabId, (x) => x === id || run.pinned.includes(x)) },
    { kind: 'item', label: 'Close all', onSelect: () => closeResults(tabId, () => false) },
  ]
  }

  return (
    <div className="results" style={{ flex: 1, minHeight: 0 }} data-testid="results">
      <div className="rtabs">
        <div role="tablist" aria-label="Results" onKeyDown={onKey} style={{ display: 'flex' }}>
        {tabs.map((t) => (
          <button key={t.key} id={`rt-${tabId}-${t.key}`} role="tab" className="rtab" aria-selected={activeKey === t.key} tabIndex={activeKey === t.key ? 0 : -1} onClick={() => setActive(t.active)}
            onContextMenu={t.active.kind === 'result' ? (e) => { e.preventDefault(); if (t.active.kind === 'result') setMenu({ x: e.clientX, y: e.clientY, id: t.active.id }) } : undefined}
            onKeyUp={t.active.kind === 'result' ? (e) => { if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) { const b = e.currentTarget.getBoundingClientRect(); if (t.active.kind === 'result') setMenu({ x: b.left, y: b.bottom, id: t.active.id }) } } : undefined}>{t.label}</button>
        ))}
        </div>
        {current && <button className="btn ghost" aria-pressed={run.pinned.includes(current.id)} onClick={() => onPin(current.id)} title="Keep this result when you run again">Pin</button>}
      </div>
      <div className="rbody" role="tabpanel" aria-label="Result content" style={{ overflow: 'hidden' }}>
        {current && <ResultView model={current} label={`Result of statement ${current.info?.statementIndex ?? ''}`} ctx={ctx} />}
        {active.kind === 'plan' && run.plan && <PlanView plan={run.plan} />}
        {active.kind === 'output' && <OutputLog models={run.models} onOpen={(id) => setActive({ kind: 'result', id })} />}
        {active.kind === 'messages' && <Messages run={run} />}
        {active.kind === 'history' && <HistoryPanel refreshKey={histKey} onUse={onUseSql} />}
        {active.kind === 'result' && !current && <div className="state">Run a statement to see results here.</div>}
      </div>
      {menu && <ContextMenu x={menu.x} y={menu.y} label="Result tab actions" items={menuItems(menu.id)} onClose={() => setMenu(null)} />}
    </div>
  )
}

function Messages({ run }: { run: ConsoleRun }) {
  if (!run.error && run.models.length === 0) return <div className="state">No messages yet.</div>
  return (
    <div style={{ overflow: 'auto' }}>
      {run.error && <ErrorState error={run.error} />}
      {run.models.map((m) => (
        <div key={m.id} className={`msg ${m.state.status === 'failed' ? 'err' : ''}`}>
          <strong>{m.info?.statementIndex}.</strong> {m.info?.sql}
          {'\n'}{m.state.status === 'failed' ? `${m.state.error.code}: ${m.state.error.message}${m.state.error.hint ? `\n${m.state.error.hint}` : ''}` : m.state.status === 'done' ? `done in ${formatDuration(m.state.durationMs)}${m.state.rowsAffected !== null ? `, ${m.state.rowsAffected} rows affected` : ''}` : m.state.status}
        </div>
      ))}
    </div>
  )
}
