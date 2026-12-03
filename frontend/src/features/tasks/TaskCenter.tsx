import { useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, CheckCircle2, CircleSlash, Clock, Loader2, Pause, Play, Square, Trash2, ListChecks } from 'lucide-react'
import type { Task } from '../../api/data'
import { Dialog } from '../../components/Dialog'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { revealPath } from '../transfer/files'
import { ImportReport } from './Reports'
import {
  asExportResult, asImportResult, asRunFileResult, durationLabel, formatRate, fraction, isInterrupted, isLive, KIND_LABEL, outputPath, progressLabel, resultSummary, rowsPerSecond, runningCount, STATE_LABEL,
} from './model'
import { orderedTasks, useTasks } from './store'

const STATE_ICON = { queued: Clock, running: Loader2, paused: Pause, succeeded: CheckCircle2, failed: AlertTriangle, cancelled: CircleSlash } as const

function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [active])
  return now
}

/** The count on the rail button: tasks that run or wait. */
export function TaskBadge() {
  const n = useTasks((s) => runningCount(Object.values(s.byId)))
  return n > 0 ? <span className="count" aria-hidden>{n}</span> : null
}

/** The strip in the status bar: how many tasks run, and one click to the panel. */
export function TaskStrip() {
  const byId = useTasks((s) => s.byId)
  const items = useMemo(() => orderedTasks(byId), [byId])
  const running = runningCount(items)
  const interrupted = items.filter(isInterrupted).length
  const label = running > 0 ? `${running} task${running === 1 ? '' : 's'} running` : interrupted > 0 ? `${interrupted} interrupted` : 'Tasks'
  const first = items.find(isLive)
  return (
    <button className="btn ghost task-strip" aria-label={`Tasks: ${label}`} onClick={() => useTasks.getState().setPanel(true)} data-testid="task-strip" data-running={running}>
      {running > 0 ? <Loader2 size={14} className="spin" aria-hidden /> : <ListChecks size={14} aria-hidden />}
      <span>{label}</span>
      {first && running > 0 && fraction(first) !== null && <span className="task-mini" aria-hidden><span style={{ width: `${Math.round((fraction(first) ?? 0) * 100)}%` }} /></span>}
    </button>
  )
}

export function TaskPanel() {
  const open = useTasks((s) => s.panelOpen)
  const status = useTasks((s) => s.status)
  const error = useTasks((s) => s.error)
  const byId = useTasks((s) => s.byId)
  const selectedId = useTasks((s) => s.selectedId)
  const items = useMemo(() => orderedTasks(byId), [byId])
  if (!open) return null
  const close = () => useTasks.getState().setPanel(false)
  const interrupted = items.filter(isInterrupted)
  const active = items.filter((t) => !isInterrupted(t) && (isLive(t) || t.state === 'paused'))
  const history = items.filter((t) => !isInterrupted(t) && !isLive(t) && t.state !== 'paused')
  const selected = selectedId ? byId[selectedId] : undefined
  return (
    <Dialog title="Tasks" onClose={close} className="big tasks" footer={<button className="btn primary" onClick={close}>Close</button>}>
      {status === 'loading' && items.length === 0 && <Skeleton rows={4} />}
      {status === 'error' && <ErrorState error={{ message: 'Could not load the tasks', hint: error }} onRetry={() => { void useTasks.getState().load() }} />}
      {status === 'ready' && items.length === 0 && <EmptyState title="No tasks yet" hint="Exports, imports and SQL files you start run here, in the background." />}
      <div className="task-layout">
        <div className="task-list">
          {interrupted.length > 0 && <Section title="Interrupted when the app closed" hint="These stopped part-way. Resume continues after the last row that was saved." tasks={interrupted} />}
          {active.length > 0 && <Section title="Running and waiting" tasks={active} />}
          {history.length > 0 && <Section title="History" tasks={history} />}
        </div>
        {selected && <Detail task={selected} />}
      </div>
    </Dialog>
  )
}

function Section({ title, hint, tasks }: { title: string; hint?: string; tasks: readonly Task[] }) {
  return (
    <section aria-label={title}>
      <h3>{title}</h3>
      {hint && <p className="muted" style={{ margin: '2px 0 6px' }}>{hint}</p>}
      <ul className="list" role="list">{tasks.map((t) => <TaskRow key={t.id} task={t} />)}</ul>
    </section>
  )
}

function TaskRow({ task }: { task: Task }) {
  const now = useNow(task.state === 'running')
  const selected = useTasks((s) => s.selectedId === task.id)
  const act = useTasks((s) => s.act)
  const Icon = STATE_ICON[task.state]
  const f = fraction(task)
  const rate = formatRate(rowsPerSecond(task, now))
  const out = outputPath(task)
  return (
    <li className={`task-row ${selected ? 'selected' : ''}`} data-testid="task-row" data-state={task.state} data-kind={task.kind}>
      <button className="task-main" aria-pressed={selected} onClick={() => { useTasks.getState().select(selected ? null : task.id); if (!selected) void useTasks.getState().loadLog(task.id) }}>
        <Icon size={16} className={task.state === 'running' ? 'spin' : ''} aria-hidden />
        <span className="task-title"><strong>{task.title}</strong><span className="muted">{KIND_LABEL[task.kind] ?? task.kind} · <span data-testid="task-state">{STATE_LABEL[task.state]}</span></span></span>
      </button>
      <div className="task-progress">
        <div className="bar" role="progressbar" aria-label={`Progress of ${task.title}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={f === null ? undefined : Math.round(f * 100)} aria-valuetext={progressLabel(task)} data-indeterminate={f === null && task.state === 'running'}>
          <span style={{ width: f === null ? (task.state === 'running' ? '30%' : '0%') : `${Math.round(f * 100)}%` }} />
        </div>
        <span className="muted" data-testid="task-progress">{task.state === 'succeeded' ? resultSummary(task) || progressLabel(task) : task.state === 'failed' ? (task.error?.message ?? 'Failed') : progressLabel(task)}{rate && task.state === 'running' ? ` · ${rate}` : ''}</span>
      </div>
      <div className="task-times muted" data-testid="task-times">
        <span>{task.startedAt ? `Started ${new Date(task.startedAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}` : 'Not started'}</span>
        <span data-testid="task-duration">{durationLabel(task, now)}</span>
      </div>
      <div className="task-actions">
        {task.state === 'running' && <button className="btn icon ghost" aria-label={`Pause ${task.title}`} title="Pause" onClick={() => { void act('pause', task.id) }}><Pause size={14} /></button>}
        {(task.state === 'running' || task.state === 'queued') && <button className="btn icon ghost" aria-label={`Cancel ${task.title}`} title="Cancel" onClick={() => { void act('cancel', task.id) }}><Square size={14} /></button>}
        {task.resumable && (task.state === 'paused' || task.state === 'failed' || task.state === 'cancelled') && <button className="btn" aria-label={`Resume ${task.title}`} onClick={() => { void act('resume', task.id) }}><Play size={14} /> Resume</button>}
        {out && task.state === 'succeeded' && <OpenFile path={out} />}
        {!isLive(task) && task.state !== 'paused' && <button className="btn icon ghost" aria-label={`Remove ${task.title} from the list`} title="Remove from the list" onClick={() => { void act('delete', task.id) }}><Trash2 size={14} /></button>}
      </div>
    </li>
  )
}

function OpenFile({ path }: { path: string }) {
  const toast = useUi((s) => s.toast)
  return (
    <button className="btn" onClick={() => { void revealPath(getApi(), path).then((r) => toast(r === 'opened' ? 'Opened the folder' : `Path copied: ${path}`), () => toast(`Could not open it. The file is at ${path}`, 'danger')) }}>
      Show file
    </button>
  )
}

function Detail({ task }: { task: Task }) {
  const log = useTasks((s) => s.logs[task.id])
  const end = useRef<HTMLDivElement>(null)
  useEffect(() => { end.current?.scrollIntoView({ block: 'end' }) }, [log?.length])
  const exp = asExportResult(task.result)
  const imp = asImportResult(task.result)
  const run = asRunFileResult(task.result)
  const warnings = [...(exp?.warnings ?? []), ...(imp?.warnings ?? []), ...(run?.warnings ?? [])]
  return (
    <aside className="task-detail" aria-label={`Details of ${task.title}`}>
      <h3>{task.title}</h3>
      {task.error && <p className="banner danger" role="alert"><span><strong>{task.error.message}</strong>{task.error.hint ? ` ${task.error.hint}` : ''}</span></p>}
      {exp && <dl className="kv"><dt>File</dt><dd className="mono">{exp.path}</dd><dt>Rows</dt><dd>{exp.rows.toLocaleString('en-US')}</dd><dt>SHA-256</dt><dd className="mono">{exp.sha256}</dd></dl>}
      {imp && <ImportReport r={imp} />}
      {run && run.errors.length > 0 && <ul className="list" aria-label="Statements that failed">{run.errors.map((e) => <li key={e.statement} className="list-row"><span>Statement {e.statement}, line {e.line}: {e.message}</span></li>)}</ul>}
      {warnings.map((w) => <p key={w} className="banner warn">{w}</p>)}
      {task.artifacts.filter((a) => a.kind === 'rejects').map((a) => <p key={a.path}>Rejected rows: <span className="mono">{a.path}</span></p>)}
      <h3>Log</h3>
      <div className="task-log mono" role="log" aria-label="Task log" tabIndex={0}>
        {(log ?? []).length === 0 ? <span className="muted">No log lines yet.</span> : (log ?? []).map((l, i) => <div key={`${l.at}${i}`} data-level={l.level}>{l.level === 'info' ? '' : `${l.level.toUpperCase()} `}{l.line}</div>)}
        <div ref={end} />
      </div>
    </aside>
  )
}
