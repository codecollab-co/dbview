import { useState } from 'react'
import { AlertTriangle } from 'lucide-react'
import { CoreError, errorMessage, type ConnectionId } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { modeLine, PathField, TaskFollower, track } from './parts'
import { useTransfer } from './store'

export function RunFileDialog({ connectionId, schema }: { connectionId: ConnectionId; schema?: string }) {
  const close = useTransfer((s) => s.close)
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const [path, setPath] = useState('')
  const [onError, setOnError] = useState<'stop' | 'continue'>('stop')
  const [transaction, setTransaction] = useState(false)
  const [approved, setApproved] = useState(false)
  const [error, setError] = useState<{ message: string; hint?: string } | null>(null)
  const [taskId, setTaskId] = useState<string | null>(null)
  const [starting, setStarting] = useState(false)
  const readOnly = conn?.mode === 'read-only'
  const start = async () => {
    setError(null); setStarting(true)
    try {
      const task = await getApi().data.startRunFile({ connectionId, ...(schema ? { schema } : {}), path: path.trim(), onError, ...(transaction ? { transaction: true } : {}), ...(conn?.mode === 'ask' ? { approved: true } : {}) })
      setTaskId(track(task))
    } catch (e) { setError(e instanceof CoreError ? { message: e.message, ...(e.hint ? { hint: e.hint } : {}) } : { message: errorMessage(e) }) } finally { setStarting(false) }
  }
  return (
    <Dialog title="Run a SQL file" onClose={close} className="big wizard" footer={taskId ? undefined : <>
      <button className="btn" onClick={close}>Cancel</button>
      <button className="btn primary" disabled={path.trim() === '' || readOnly || starting || (conn?.mode === 'ask' && !approved)} onClick={() => { void start() }} data-testid="start-run-file">{starting ? 'Starting…' : 'Run the file'}</button>
    </>}>
      {taskId ? <TaskFollower taskId={taskId} onDone={close} /> : (
        <>
          <p className="muted">Runs every statement of the file on <strong>{conn?.name ?? 'the connection'}</strong>, one after the other. Each statement is checked by the safety guard when it is reached.</p>
          {readOnly && <p className="banner danger" role="alert" data-testid="runfile-readonly"><AlertTriangle size={16} aria-hidden /> This connection is read-only, so DBView will not run a script on it. Edit the connection and set its mode to Ask or Full.</p>}
          <PathField id="rf-path" label="SQL file" value={path} onChange={setPath} placeholder="/full/path/script.sql" filters={[{ name: 'SQL files', pattern: '*.sql' }]} />
          <fieldset className="card"><legend>If a statement fails</legend>
            <label className="check"><input type="radio" name="rf-err" checked={onError === 'stop'} onChange={() => setOnError('stop')} /> Stop at that statement</label>
            <label className="check"><input type="radio" name="rf-err" checked={onError === 'continue'} onChange={() => { setOnError('continue'); setTransaction(false) }} data-testid="rf-continue" /> Carry on with the next one and list the failures at the end</label>
          </fieldset>
          <label className="check"><input type="checkbox" checked={transaction} disabled={onError === 'continue'} onChange={(e) => setTransaction(e.target.checked)} data-testid="rf-transaction" /> Run everything in one transaction (all or nothing){onError === 'continue' ? ' (needs "stop at that statement")' : ''}</label>
          <p className={`mode-note ${conn?.mode ?? ''}`}>{modeLine(conn?.mode ?? null)}</p>
          {conn?.mode === 'ask' && <label className="check"><input type="checkbox" checked={approved} onChange={(e) => setApproved(e.target.checked)} /> I approve running this file on {conn.name}.</label>}
          {error && <p className="banner danger" role="alert" data-testid="runfile-error"><span><strong>{error.message}</strong>{error.hint ? ` ${error.hint}` : ''}</span></p>}
        </>
      )}
    </Dialog>
  )
}
