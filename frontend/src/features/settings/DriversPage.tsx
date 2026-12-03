import { useCallback, useEffect, useState } from 'react'
import type { DriverEntry, DriverList } from '../../api/ext'
import { errorMessage } from '../../api/types'
import { EmptyState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { DRIVER_COMMAND } from '../connections/typeCatalog'
import { browseOpen, canBrowse } from '../transfer/files'

type Load = { readonly kind: 'loading' } | { readonly kind: 'missing'; readonly message: string } | { readonly kind: 'ready'; readonly list: DriverList }
type Ask = { readonly title: string; readonly body: string; readonly action: string; readonly onConfirm: () => void }
type Download = { readonly taskId: string; readonly percent: number | null }

/** A driver file is a .jar given by its full path; returns the reason it is not, or null. */
export function driverPathProblem(path: string): string | null {
  const p = path.trim()
  if (p === '') return 'Enter the full path of the driver file.'
  if (!/\.jar$/i.test(p)) return 'A driver is a .jar file.'
  return null
}

export const driverSize = (b: number | undefined): string => (b === undefined ? '' : b >= 1048576 ? `${(b / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(b / 1024))} KB`)

export const STATE_TEXT: Readonly<Record<DriverEntry['state'], string>> = { ready: 'Ready', driver_missing: 'Needs driver', not_supported: 'Not supported' }

/** What a row can do. Built-in drivers have nothing to download, upload or delete; a ready jar driver can be removed. */
export function driverActions(d: DriverEntry): { readonly download: boolean; readonly upload: boolean; readonly remove: boolean } {
  return { download: d.state === 'driver_missing' && d.canDownload, upload: d.canUpload, remove: d.kind === 'jdbc' && d.files.length > 0 }
}

/** JDBC drivers: which are ready, which are missing, download (from Maven Central, after a confirm), add a file, delete. */
export function DriversPage() {
  const ext = getApi().ext
  const [load, setLoad] = useState<Load>(ext ? { kind: 'loading' } : { kind: 'missing', message: 'This adapter has no driver service.' })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [downloads, setDownloads] = useState<Readonly<Record<string, Download>>>({})
  const [uploadFor, setUploadFor] = useState<string | null>(null)
  const [path, setPath] = useState('')
  // The core asks for approval of every change; Settings is itself a dialog, so the question is asked inline.
  const [ask, setAsk] = useState<Ask | null>(null)
  const refresh = useCallback(() => {
    if (!ext) return Promise.resolve()
    return ext.listDrivers().then((list) => setLoad({ kind: 'ready', list }), (e: unknown) => setLoad({ kind: 'missing', message: errorMessage(e) }))
  }, [ext])
  useEffect(() => { void refresh() }, [refresh])
  const running = Object.keys(downloads).join(',')
  useEffect(() => {
    if (running === '') return
    const t = window.setInterval(() => {
      for (const [id, d] of Object.entries(downloads)) {
        void getApi().data.getTask(d.taskId).then((task) => {
          if (task.state === 'succeeded' || task.state === 'failed' || task.state === 'cancelled') {
            setDownloads((all) => Object.fromEntries(Object.entries(all).filter(([k]) => k !== id)))
            if (task.state !== 'succeeded') setError(task.error?.message ?? `The download of ${id} ${task.state === 'failed' ? 'failed' : 'was cancelled'}.`)
            void refresh()
          } else setDownloads((all) => (all[id] ? { ...all, [id]: { taskId: d.taskId, percent: task.progress.percent ?? null } } : all))
        }, () => undefined) // a poll that fails is tried again a second later
      }
    }, 1000)
    return () => window.clearInterval(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- `downloads` is read at tick time through the id list in `running`
  }, [running, refresh])
  if (load.kind === 'loading') return <Skeleton rows={4} />
  if (load.kind === 'missing' || !ext) {
    return (
      <div role="status">
        <p className="muted">Driver management is not available ({load.kind === 'missing' ? load.message : 'no service'}).</p>
        <p>Use the command line instead: <code>{DRIVER_COMMAND} &lt;driver&gt;</code> (for example <code>mssql</code> or <code>oracle</code>).</p>
      </div>
    )
  }
  const { folder, items } = load.list
  const act = async (id: string, fn: () => Promise<void>) => {
    setBusy(id); setError('')
    try { await fn(); await refresh() } catch (e) { setError(errorMessage(e)) } finally { setBusy(null) }
  }
  const confirm = (title: string, body: string, action: string, onConfirm: () => void) => { setError(''); setAsk({ title, body, action, onConfirm }) }
  const download = (d: DriverEntry) => confirm(`Download the ${d.name} driver?`, `DBView downloads the JDBC driver from Maven Central and checks it against a checksum built into DBView. It is kept in ${folder}, and the download uses the proxy from Settings > Network.`, 'Download', () => {
    void act(d.id, async () => { const { taskId } = await ext.downloadDriver(d.id); setDownloads((all) => ({ ...all, [d.id]: { taskId, percent: null } })) })
  })
  const remove = (d: DriverEntry) => confirm(`Delete the ${d.name} driver?`, `The driver file is removed from ${folder}. Connections of this type stop working until a driver is added again.`, 'Delete', () => { void act(d.id, () => ext.deleteDriver(d.id)) })
  if (items.length === 0) return <EmptyState title="No drivers listed" hint="The core lists the drivers it can use here." />
  return (
    <div>
      <p className="muted" style={{ fontSize: 12 }}>Some databases (SQL Server, Oracle) need a JDBC driver file. Download it here once, or add a file you already have. Folder: <code>{folder}</code></p>
      <ul className="list" aria-label="Drivers">
        {items.map((d) => {
          const a = driverActions(d)
          const dl = downloads[d.id]
          return (
            <li key={d.id} className="list-row" style={{ gap: 12 }} data-testid="driver-row" data-id={d.id}>
              <span style={{ flex: 1 }}>
                <strong>{d.name}</strong> <span className="muted">{d.category}{d.files.length > 0 ? ` · ${d.files.map((f) => `${f.name} ${driverSize(f.size)}`).join(', ')}` : ''}</span>
                {d.state !== 'ready' && d.reason !== '' && <span className="muted" style={{ display: 'block', fontSize: 12 }}>{d.reason}</span>}
              </span>
              <span className="chip-note" data-testid={`driver-state-${d.id}`}>{dl ? `Downloading${dl.percent === null ? '…' : ` ${Math.round(dl.percent)}%`}` : STATE_TEXT[d.state]}</span>
              {a.download && !dl && <button className="btn" disabled={busy === d.id} aria-label={`Download ${d.name}`} onClick={() => download(d)}>Download</button>}
              {a.upload && !dl && <button className="btn" aria-expanded={uploadFor === d.id} aria-label={`Add a file for ${d.name}`} onClick={() => { setUploadFor(uploadFor === d.id ? null : d.id); setPath(''); setError('') }}>Add file…</button>}
              {a.remove && !dl && <button className="btn" disabled={busy === d.id} aria-label={`Delete ${d.name}`} onClick={() => remove(d)}>Delete</button>}
            </li>
          )
        })}
      </ul>
      {ask && (
        <div className="banner warn" role="group" aria-label="Confirm" style={{ marginTop: 8, flexWrap: 'wrap' }}>
          <span style={{ flex: 1 }}><strong>{ask.title}</strong> {ask.body}</span>
          <button className="btn primary" onClick={() => { const go = ask.onConfirm; setAsk(null); go() }}>{ask.action}</button>
          <button className="btn" onClick={() => setAsk(null)}>Cancel</button>
        </div>
      )}
      {uploadFor !== null && (
        <div className="field" style={{ marginTop: 8 }}>
          <label htmlFor="drv-path">Driver file for {items.find((d) => d.id === uploadFor)?.name ?? uploadFor}</label>
          <span style={{ display: 'flex', gap: 8 }}>
            <input id="drv-path" className="input" style={{ flex: 1 }} value={path} placeholder="/path/to/driver.jar" onChange={(e) => setPath(e.target.value)} />
            {canBrowse(getApi()) && <button className="btn" onClick={() => void browseOpen('Choose the driver file', [{ name: 'Java archive', pattern: '*.jar' }]).then((p) => { if (p) setPath(p) })}>Browse…</button>}
            <button className="btn primary" disabled={busy === uploadFor} onClick={() => { const bad = driverPathProblem(path); if (bad) { setError(bad); return } void act(uploadFor, async () => { await ext.uploadDriver(uploadFor, path.trim()); setUploadFor(null) }) }}>Add</button>
          </span>
        </div>
      )}
      {error && <p role="alert" className="field-error">{error}</p>}
    </div>
  )
}
