import { useEffect, useRef, useState } from 'react'
import { FolderOpen, Pause, Play, Square } from 'lucide-react'
import type { Task } from '../../api/data'
import type { AccessMode } from '../../api/types'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { ImportReport } from '../tasks/Reports'
import { asImportResult, formatRate, fraction, KIND_LABEL, outputPath, progressLabel, resultSummary, rowsPerSecond, STATE_LABEL } from '../tasks/model'
import { useTasks } from '../tasks/store'
import { browseOpen, browseSave, canBrowse, revealPath } from './files'

/** A path box. On the desktop it also has a Browse button (native dialog); in the browser adapter the person types the path on the machine that runs DBView. */
export function PathField({ id, label, value, onChange, save, filters, placeholder, error }: {
  id: string; label: string; value: string; onChange: (v: string) => void; save?: { readonly filename: string }
  filters?: readonly { readonly name: string; readonly pattern: string }[]; placeholder?: string; error?: string
}) {
  const api = getApi()
  const toast = useUi((s) => s.toast)
  const pick = () => {
    const p = save ? browseSave(label, save.filename) : browseOpen(label, filters)
    p.then((v) => { if (v) onChange(v) }, (e: unknown) => toast(e instanceof Error ? e.message : 'Could not open the file dialog', 'danger'))
  }
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <div className="row tight">
        <input id={id} className="input mono" value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder ?? '/full/path/to/file'} spellCheck={false} aria-invalid={error ? true : undefined} aria-describedby={`${id}-hint`} />
        {canBrowse(api) && <button type="button" className="btn" onClick={pick}><FolderOpen size={14} aria-hidden /> Browse…</button>}
      </div>
      <span id={`${id}-hint`} className={error ? 'field-error' : 'muted'}>{error ?? (canBrowse(api) ? 'Pick a file, or paste its full path.' : 'Type the full path on the machine that runs DBView.')}</span>
    </div>
  )
}

const MODE_LINE: Readonly<Record<AccessMode, string>> = {
  'read-only': 'This connection is read-only.',
  ask: 'This connection asks before it changes anything: starting this counts as the approval.',
  full: 'This connection allows changes.',
}
export const modeLine = (m: AccessMode | null): string => (m ? MODE_LINE[m] : '')

/** What happens after Start: the task's state, progress, log tail and controls, inside the wizard. */
export function TaskFollower({ taskId, onDone, onOpenTable }: { taskId: string; onDone?: () => void; /** Offered once an import has written rows: opens the table it wrote into. */ onOpenTable?: () => void }) {
  const task = useTasks((s) => s.byId[taskId])
  const log = useTasks((s) => s.logs[taskId]) ?? []
  const act = useTasks((s) => s.act)
  const toast = useUi((s) => s.toast)
  const end = useRef<HTMLDivElement>(null)
  const [now, setNow] = useState(() => Date.now())
  const ended = task ? task.state === 'succeeded' || task.state === 'failed' || task.state === 'cancelled' : false
  useEffect(() => { void useTasks.getState().loadLog(taskId) }, [taskId, ended])
  useEffect(() => {
    if (ended) return
    const id = setInterval(() => { void useTasks.getState().refresh(taskId) }, 1500)
    return () => clearInterval(id)
  }, [taskId, ended])
  useEffect(() => { end.current?.scrollIntoView({ block: 'end' }) }, [log.length])
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(id) }, [])
  if (!task) return <p className="muted">Starting…</p>
  const f = fraction(task)
  const out = outputPath(task)
  const imp = task.kind === 'import' ? asImportResult(task.result) : null
  return (
    <div className="follower" data-testid="follower" data-state={task.state}>
      <p className="follower-head"><strong data-testid="follower-state">{STATE_LABEL[task.state]}</strong><span className="muted"> · {KIND_LABEL[task.kind] ?? task.kind}</span></p>
      <div className="bar" role="progressbar" aria-label="Progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={f === null ? undefined : Math.round(f * 100)} aria-valuetext={progressLabel(task)} data-indeterminate={f === null && task.state === 'running'}>
        <span style={{ width: f === null ? (task.state === 'running' ? '30%' : '0%') : `${Math.round(f * 100)}%` }} />
      </div>
      <p className="muted" data-testid="follower-progress">{progressLabel(task)}{task.state === 'running' && formatRate(rowsPerSecond(task, now)) ? ` · ${formatRate(rowsPerSecond(task, now))}` : ''}</p>
      {task.state === 'succeeded' && <p className="banner" role="status" data-testid="follower-result">{resultSummary(task) || 'Finished.'}</p>}
      {imp && <ImportReport r={imp} />}
      {task.error && <p className="banner danger" role="alert" data-testid="follower-error"><span><strong>{task.error.message}</strong>{task.error.hint ? ` ${task.error.hint}` : ''}</span></p>}
      <div className="task-log mono" role="log" aria-label="Log" tabIndex={0}>
        {log.length === 0 ? <span className="muted">No log lines yet.</span> : log.slice(-60).map((l, i) => <div key={`${l.at}${i}`} data-level={l.level}>{l.level === 'info' ? '' : `${l.level.toUpperCase()} `}{l.line}</div>)}
        <div ref={end} />
      </div>
      <div className="row-actions">
        {task.state === 'running' && <button className="btn" onClick={() => { void act('pause', task.id) }}><Pause size={14} /> Pause</button>}
        {(task.state === 'running' || task.state === 'queued') && <button className="btn" onClick={() => { void act('cancel', task.id) }} data-testid="follower-cancel"><Square size={14} /> Cancel</button>}
        {task.resumable && (task.state === 'paused' || task.state === 'failed' || task.state === 'cancelled') && <button className="btn" onClick={() => { void act('resume', task.id) }} data-testid="follower-resume"><Play size={14} /> Resume</button>}
        {out && task.state === 'succeeded' && <button className="btn" onClick={() => { void revealPath(getApi(), out).then((r) => toast(r === 'opened' ? 'Opened the folder' : `Path copied: ${out}`)) }}>Show file</button>}
        {onOpenTable && task.state === 'succeeded' && imp && !imp.dryRun && <button className="btn" onClick={onOpenTable} data-testid="open-imported">Open table</button>}
        <button className="btn" onClick={() => { useTasks.getState().select(task.id); useTasks.getState().setPanel(true); onDone?.() }}>Open in Tasks</button>
        {ended && onDone && <button className="btn primary" onClick={onDone}>Done</button>}
      </div>
    </div>
  )
}

/** Remembers a started task in the store and returns its id. */
export function track(task: Task): string {
  useTasks.getState().apply(task)
  return task.id
}
