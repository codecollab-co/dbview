import { useEffect, useState } from 'react'
import type { QuitAction, Task } from '../../api/data'
import { errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { progressLabel, isInterrupted } from './model'
import { TaskPanel } from './TaskCenter'
import { useTasks } from './store'

async function quitApp(): Promise<void> {
  if (getApi().name === 'wails') {
    const { Application } = await import('@wailsio/runtime')
    await Application.Quit()
  } else window.close()
}

/** The Quit entry point: asks only when something is still running, then leaves. */
export async function requestQuit(): Promise<void> {
  const active = await getApi().data.activeTasks().catch(() => [] as readonly Task[])
  if (active.length === 0) await quitApp()
  else useTasks.getState().setQuit(true)
}

function QuitDialog() {
  const [active, setActive] = useState<readonly Task[] | null>(null)
  const [busy, setBusy] = useState<QuitAction | null>(null)
  const [error, setError] = useState('')
  useEffect(() => { void getApi().data.activeTasks().then(setActive, (e: unknown) => setError(errorMessage(e))) }, [])
  const close = () => { if (!busy) useTasks.getState().setQuit(false) }
  const quit = (action: QuitAction) => {
    setBusy(action); setError('')
    getApi().data.quitTasks(action).then(() => quitApp(), (e: unknown) => { setBusy(null); setError(errorMessage(e)) })
  }
  return (
    <Dialog title="Tasks are still running" onClose={close} footer={<>
      <button className="btn" autoFocus onClick={close} disabled={busy !== null}>Keep working</button>
      <button className="btn" onClick={() => quit('cancel')} disabled={busy !== null}>Cancel them and quit</button>
      <button className="btn" onClick={() => quit('wait')} disabled={busy !== null}>{busy === 'wait' ? 'Waiting…' : 'Wait for them, then quit'}</button>
      <button className="btn primary" onClick={() => quit('pause')} disabled={busy !== null}>Pause them and quit</button>
    </>}>
      <p>Quitting now would stop these. Paused tasks show up with a Resume button the next time DBView starts.</p>
      {active === null ? <p className="muted">Looking…</p> : (
        <ul className="list" aria-label="Running tasks">{active.map((t) => <li key={t.id} className="list-row"><span style={{ flex: 1 }}>{t.title}</span><span className="muted">{progressLabel(t)}</span></li>)}</ul>
      )}
      {error && <p className="banner danger" role="alert">{error}</p>}
    </Dialog>
  )
}

/** Mounted once in the shell: loads the tasks, tells the person about interrupted ones, guards leaving the page, and draws the panel. */
export function TasksHost() {
  const quitOpen = useTasks((s) => s.quitOpen)
  useEffect(() => {
    void useTasks.getState().load().then(() => {
      const n = Object.values(useTasks.getState().byId).filter(isInterrupted).length
      if (n > 0) useUi.getState().toast(`${n} task${n === 1 ? ' was' : 's were'} interrupted when DBView closed. Open Tasks to resume.`)
    })
  }, [])
  useEffect(() => {
    const h = (e: BeforeUnloadEvent) => {
      if (Object.values(useTasks.getState().byId).some((t) => t.state === 'running' || t.state === 'queued')) e.preventDefault()
    }
    window.addEventListener('beforeunload', h)
    return () => window.removeEventListener('beforeunload', h)
  }, [])
  return <>{quitOpen && <QuitDialog />}<TaskPanel /></>
}
