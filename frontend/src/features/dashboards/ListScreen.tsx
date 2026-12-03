import { FileUp, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { dashboardsApi, type Chart, type Dashboard, type Refresh } from '../../api/dashboards'
import { CoreError, ErrorCode, errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { ImportDialog } from './ExchangeDialogs'
import { blankChart, useDash } from './store'

const toDraft = (c: Chart) => { const { createdAt: _a, updatedAt: _b, connectionName: _c, ...rest } = c; return rest }

export function ListScreen() {
  const { dashboards, charts, load, go, reload, dropChart, dropDashboard, putDashboard } = useDash()
  const connections = useConnections((s) => s.items)
  const ui = useUi.getState()
  const [importing, setImporting] = useState(false)
  const [creating, setCreating] = useState(false)

  const create = () => setCreating(true)
  const confirmDelete = (what: 'dashboard' | 'chart', id: string, name: string) => ui.openDialog({
    kind: 'confirm', title: `Delete ${what} "${name}"?`, action: 'Delete',
    body: what === 'chart' ? 'The chart is also removed from every dashboard that shows it.' : 'The charts stay; only the dashboard goes.',
    onConfirm: () => {
      void dashboardsApi().then((api) => (what === 'chart' ? api.deleteChart(id) : api.deleteDashboard(id))).then(() => { if (what === 'chart') { dropChart(id); void reload() } else dropDashboard(id) }).catch((e: unknown) => ui.toast(errorMessage(e), 'danger'))
    },
  })

  if (load.kind === 'loading' || load.kind === 'idle') return <div className="dash"><Skeleton rows={5} /></div>
  if (load.kind === 'error') {
    const unsupported = load.error instanceof CoreError && (load.error.code === ErrorCode.NotSupported || load.error.code === ErrorCode.NotFound)
    return <div className="dash"><ErrorState error={unsupported ? { message: 'Dashboards are not available here.', hint: load.error.message } : load.error} onRetry={() => void reload()} /></div>
  }
  const firstConn = connections[0]?.id ?? ''
  return (
    <div className="dash" data-testid="dashboard-list">
      <div className="dash-bar">
        <h2>Dashboards</h2>
        <span className="grow" />
        <button className="btn" onClick={() => setImporting(true)}><FileUp size={14} aria-hidden /> Import</button>
        <button className="btn" onClick={() => go({ kind: 'builder', draft: blankChart(firstConn), then: { kind: 'list' } })}><Plus size={14} aria-hidden /> New chart</button>
        <button className="btn primary" onClick={create}><Plus size={14} aria-hidden /> New dashboard</button>
      </div>
      <div className="dash-body">
        {dashboards.length === 0 && charts.length === 0 && (
          <EmptyState title="No dashboards yet" hint="Write a query, turn it into a chart, and put charts on a dashboard. You can also start from a result with Chart in the results toolbar." action={{ label: 'New dashboard', onClick: create }} />
        )}
        {dashboards.length > 0 && (
          <section aria-label="Dashboards">
            <div className="dash-list">
              {dashboards.map((d) => (
                <div key={d.id} className="dash-card">
                  <button className="btn ghost" style={{ height: 'auto', flexDirection: 'column', alignItems: 'flex-start', padding: 0 }} onClick={() => go({ kind: 'dashboard', id: d.id })}>
                    <h3>{d.name}</h3>
                    <span className="muted">{d.tiles.length} tile{d.tiles.length === 1 ? '' : 's'}{d.refresh.rule === 'manual' ? '' : d.refresh.rule === 'on_open' ? ', refreshes on open' : `, every ${d.refresh.everySeconds ?? 60} s`}</span>
                  </button>
                  <button className="btn ghost icon" aria-label={`Delete dashboard ${d.name}`} onClick={() => confirmDelete('dashboard', d.id, d.name)}><Trash2 size={14} aria-hidden /></button>
                </div>
              ))}
            </div>
          </section>
        )}
        {charts.length > 0 && (
          <section aria-label="Charts" style={{ marginTop: 24 }}>
            <h3 style={{ marginBottom: 8 }}>Charts</h3>
            {charts.map((c) => (
              <div key={c.id} className="list-row">
                <button className="btn ghost" style={{ flex: 1, justifyContent: 'flex-start' }} onClick={() => go({ kind: 'builder', draft: toDraft(c), then: { kind: 'list' } })}>{c.name}</button>
                <span className="muted">{c.type} on {c.connectionName ?? c.connectionId}</span>
                <button className="btn ghost icon" aria-label={`Delete chart ${c.name}`} onClick={() => confirmDelete('chart', c.id, c.name)}><Trash2 size={14} aria-hidden /></button>
              </div>
            ))}
          </section>
        )}
      </div>
      {creating && <NewDashboardDialog onClose={() => setCreating(false)} onCreated={(d) => { putDashboard(d); setCreating(false); go({ kind: 'dashboard', id: d.id, edit: true }) }} />}
      {importing && <ImportDialog onClose={() => setImporting(false)} onDone={(id) => { setImporting(false); go({ kind: 'dashboard', id }) }} />}
    </div>
  )
}

const REFRESH_RULES = { manual: 'Refresh by hand', on_open: 'Refresh on open', interval: 'Refresh every minute' } as const satisfies Readonly<Record<Refresh['rule'], string>>

/** The first step of a dashboard: its name, a note and how it refreshes. The charts are added on the dashboard itself. */
function NewDashboardDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (d: Dashboard) => void }) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [rule, setRule] = useState<Refresh['rule']>('manual')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const submit = async (): Promise<void> => {
    if (name.trim() === '') { setError('Give the dashboard a name.'); return }
    setBusy(true)
    try {
      const api = await dashboardsApi()
      const refresh: Refresh = rule === 'interval' ? { rule, everySeconds: 60 } : { rule }
      onCreated(await api.saveDashboard({ name: name.trim(), description: description.trim(), tiles: [], refresh }))
    } catch (e) { setError(errorMessage(e)); setBusy(false) }
  }
  return (
    <Dialog title="New dashboard" onClose={onClose} footer={<><button className="btn ghost" onClick={onClose}>Cancel</button><button className="btn primary" disabled={busy} onClick={() => void submit()}>Create</button></>}>
      <form className="form-grid" onSubmit={(e) => { e.preventDefault(); void submit() }}>
        <label className="wide">Name<input className="input" autoFocus value={name} onChange={(e) => { setName(e.target.value); setError(null) }} /></label>
        <label className="wide">Description<input className="input" value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Optional" /></label>
        <label className="wide">Refresh
          <select className="input" value={rule} onChange={(e) => setRule(e.target.value === 'on_open' ? 'on_open' : e.target.value === 'interval' ? 'interval' : 'manual')}>
            {Object.entries(REFRESH_RULES).map(([v, label]) => <option key={v} value={v}>{label}</option>)}
          </select>
        </label>
        <p className="muted wide">Next you add charts to it, or make a new one.</p>
        {error && <p role="alert" className="field-error wide">{error}</p>}
      </form>
    </Dialog>
  )
}
