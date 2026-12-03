import { useEffect, useState } from 'react'
import { dashboardsApi, type ImportResult } from '../../api/dashboards'
import { errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { downloadBlob, fileName } from './exportPng'
import { useDash } from './store'

/** The exported file of a dashboard, to copy or save. It names connections, never credentials. */
export function ExportJsonDialog({ id, name, onClose }: { id: string; name: string; onClose: () => void }) {
  const [text, setText] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    void dashboardsApi().then((a) => a.exportDashboard(id)).then((t) => { if (live) setText(t) }).catch((e: unknown) => { if (live) setError(errorMessage(e)) })
    return () => { live = false }
  }, [id])
  const toast = useUi((s) => s.toast)
  return (
    <Dialog title={`Export "${name}"`} onClose={onClose} footer={(
      <>
        <button className="btn" disabled={text === null} onClick={() => { if (text !== null) void navigator.clipboard.writeText(text).then(() => toast('Copied the dashboard file.')).catch(() => toast('Could not copy. Select the text and copy it by hand.', 'danger')) }}>Copy</button>
        <button className="btn primary" disabled={text === null} onClick={() => { if (text !== null) downloadBlob(new Blob([text], { type: 'application/json' }), fileName(name, 'dbview-dashboard.json')) }}>Save file</button>
        <button className="btn ghost" onClick={onClose}>Close</button>
      </>
    )}>
      <p className="muted">The file holds the dashboard, its charts and their SQL. Connections are named, so the person who imports it picks theirs. No passwords are in it.</p>
      {error ? <p className="field-error" role="alert">{error}</p> : <textarea className="input mono" aria-label="Dashboard file" readOnly rows={14} style={{ height: 'auto', width: '100%' }} value={text ?? 'Preparing…'} />}
    </Dialog>
  )
}

/** Paste or pick an exported file, check it, map its connections to local ones, then import. */
export function ImportDialog({ onClose, onDone }: { onClose: () => void; onDone: (id: string) => void }) {
  const connections = useConnections((s) => s.items)
  const [json, setJson] = useState('')
  const [check, setCheck] = useState<ImportResult | null>(null)
  const [map, setMap] = useState<Readonly<Record<string, string>>>({})
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const reload = useDash((s) => s.reload)

  const run = async (dryRun: boolean): Promise<ImportResult | null> => {
    setBusy(true)
    setError(null)
    try {
      const api = await dashboardsApi()
      return await api.importDashboard({ json, connections: map, dryRun })
    } catch (e) {
      setError(errorMessage(e))
      return null
    } finally { setBusy(false) }
  }
  const verify = async () => { const r = await run(true); if (r) { setCheck(r); setMap((m) => Object.fromEntries(r.needsConnections.map((n) => [n, m[n] ?? connections.find((c) => c.name === n)?.id ?? '']))) } }
  const doImport = async () => {
    const r = await run(false)
    if (!r) return
    await reload()
    useUi.getState().toast(`Imported "${r.dashboardName}" with ${r.chartCount} chart${r.chartCount === 1 ? '' : 's'}.`)
    onDone(r.dashboard.id)
  }
  const unmapped = check ? check.needsConnections.filter((n) => !map[n]) : []

  return (
    <Dialog title="Import a dashboard" onClose={onClose} footer={(
      <>
        {check === null
          ? <button className="btn primary" disabled={busy || json.trim() === ''} onClick={() => void verify()}>Check the file</button>
          : <button className="btn primary" disabled={busy || unmapped.length > 0} onClick={() => void doImport()}>Import</button>}
        <button className="btn ghost" onClick={onClose}>Cancel</button>
      </>
    )}>
      <div className="field">
        <label htmlFor="imp-file">Open a file</label>
        <input id="imp-file" type="file" accept=".json,application/json" onChange={(e) => { const f = e.target.files?.[0]; if (f) void f.text().then((t) => { setJson(t); setCheck(null) }) }} />
      </div>
      <div className="field" style={{ marginTop: 8 }}>
        <label htmlFor="imp-text">or paste it here</label>
        <textarea id="imp-text" className="input mono" rows={9} style={{ height: 'auto' }} value={json} onChange={(e) => { setJson(e.target.value); setCheck(null) }} />
      </div>
      {error && <p className="field-error" role="alert">{error}</p>}
      {check && (
        <div className="callout" style={{ marginTop: 8 }} role="status">
          <strong>{check.dashboardName}</strong>: {check.chartCount} chart{check.chartCount === 1 ? '' : 's'}, {check.tileCount} tile{check.tileCount === 1 ? '' : 's'}.
          {check.needsConnections.length > 0 && <p>Pick a connection for each name in the file.</p>}
          {check.needsConnections.map((n) => (
            <div key={n} className="field" style={{ marginTop: 6 }}>
              <label htmlFor={`imp-${n}`}>{n}</label>
              <select id={`imp-${n}`} className="input" value={map[n] ?? ''} onChange={(e) => { const v = e.target.value; setMap((m) => ({ ...m, [n]: v })) }}>
                <option value="">Choose…</option>
                {connections.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </div>
          ))}
        </div>
      )}
    </Dialog>
  )
}
