import { ArrowLeft, Download, FileJson, Maximize2, Pencil, Plus, RefreshCw, StickyNote, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { dashboardsApi, type Chart, type ChartDraft, type Dashboard, type ParamValue, type ParamValues, type Refresh, type Tile } from '../../api/dashboards'
import { errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { EmptyState } from '../../components/States'
import { useUi } from '../../state/ui'
import { ExportJsonDialog } from './ExchangeDialogs'
import { Filters } from './Filters'
import { Grid } from './Grid'
import { chartPng, copyImage, dashboardPng, downloadBlob, fileName } from './exportPng'
import { nextSpot } from './layout'
import { asOfText, collectParams, initialValues, missing } from './params'
import { useDash } from './store'
import { TileCard } from './TileCard'
import { resultOf, useRuns } from './useRuns'

type Draft = { readonly name: string; readonly description: string; readonly tiles: readonly Tile[]; readonly refresh: Refresh }
const newId = (): string => crypto.randomUUID()
const draftOf = (d: Dashboard): Draft => ({ name: d.name, description: d.description ?? '', tiles: d.tiles, refresh: d.refresh })
const toDraftChart = (c: Chart): ChartDraft => { const { createdAt: _a, updatedAt: _b, connectionName: _c, ...rest } = c; return rest }

export function DashboardScreen({ id, edit, addChartId }: { id: string; edit?: boolean; addChartId?: string }) {
  const dash = useDash((s) => s.dashboards.find((d) => d.id === id))
  const charts = useDash((s) => s.charts)
  const go = useDash((s) => s.go)
  const putDashboard = useDash((s) => s.putDashboard)
  const toast = useUi((s) => s.toast)
  const { runs, runOne, runAll, cancelAll, busy } = useRuns()
  // A chart saved in the builder for this dashboard arrives as `addChartId`: the dashboard opens in edit mode with its tile added.
  const [draft, setDraft] = useState<Draft | null>(() => {
    const d = useDash.getState().dashboards.find((x) => x.id === id)
    if (!d) return null
    if (addChartId) return { ...draftOf(d), tiles: [...d.tiles, { id: newId(), kind: 'chart', chartId: addChartId, ...nextSpot(d.tiles, 6, 5) }] }
    return edit ? draftOf(d) : null
  })
  const [edits, setEdits] = useState<ParamValues>({})
  const [now, setNow] = useState(() => Date.now())
  const [present, setPresent] = useState(false)
  const [paused, setPaused] = useState(false)
  const [spot, setSpot] = useState<number | null>(null)
  const [adding, setAdding] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [saving, setSaving] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const started = useRef(false)
  const editing = draft !== null

  const tiles = useMemo(() => (draft ? draft.tiles : (dash?.tiles ?? [])), [draft, dash])
  const chartTiles = useMemo(() => tiles.flatMap((t) => (t.kind === 'chart' ? [t] : [])), [tiles])
  const used = useMemo(() => chartTiles.flatMap((t) => charts.find((c) => c.id === t.chartId) ?? []), [chartTiles, charts])
  const { defs, clashes } = useMemo(() => collectParams(used), [used])
  const usedKey = used.map((c) => c.id).join(',')

  // The filters: each variable's default, overridden by what the person typed.
  const values = useMemo<ParamValues>(() => ({ ...initialValues(defs), ...edits }), [defs, edits])

  const runnable = useCallback((ids: readonly string[], v: ParamValues): string[] => ids.filter((cid) => {
    const c = charts.find((x) => x.id === cid)
    return c !== undefined && missing(c.params, v).length === 0
  }), [charts])

  // Open: load every chart once (the rule says whether the database is asked again or the kept result is shown).
  const loadedFor = useRef('')
  useEffect(() => {
    if (!dash) return
    const key = `${dash.id}|${usedKey}`
    if (loadedFor.current === key) return
    loadedFor.current = key
    const fresh = dash.refresh.rule !== 'manual' && !started.current
    started.current = true
    void runAll(runnable(used.map((c) => c.id), values), values, fresh)
  }, [dash, runAll, runnable, usedKey, used, values])

  // Filters changed: run the charts again after a short pause (the kept result of the same values is reused).
  const valuesKey = JSON.stringify(values)
  const lastValues = useRef(valuesKey)
  useEffect(() => {
    if (lastValues.current === valuesKey) return
    lastValues.current = valuesKey
    const t = setTimeout(() => { void runAll(runnable(used.map((c) => c.id), values), values, false) }, 450)
    return () => clearTimeout(t)
  }, [valuesKey, runAll, runnable, used, values])

  const refreshAll = useCallback(() => { void runAll(runnable(used.map((c) => c.id), values), values, true) }, [runAll, runnable, used, values])

  // Interval rule (and the presentation's own cadence). Hidden windows and running refreshes are skipped.
  const every = present ? Math.max(10, dash?.refresh.rule === 'interval' ? (dash.refresh.everySeconds ?? 60) : 60) : dash?.refresh.rule === 'interval' ? (dash.refresh.everySeconds ?? 60) : 0
  useEffect(() => {
    if (every <= 0 || paused || editing) return
    const t = setInterval(() => { if (document.visibilityState === 'visible') refreshAll() }, every * 1000)
    return () => clearInterval(t)
  }, [every, paused, editing, refreshAll])

  useEffect(() => { const t = setInterval(() => setNow(Date.now()), 15_000); return () => clearInterval(t) }, [])
  useEffect(() => () => cancelAll(), [cancelAll])

  // The screen keeps `addChartId` only until the tile is in the draft, so a later mount does not add it twice.
  useEffect(() => { if (addChartId) go({ kind: 'dashboard', id, edit: true }) }, [addChartId, id, go])

  // Presentation: full screen when the window allows it, keys for the room.
  const fs = useRef(false)
  useEffect(() => {
    if (!present) return
    const el = root.current
    if (el && document.fullscreenEnabled) void el.requestFullscreen().then(() => { fs.current = true }).catch(() => { fs.current = false })
    const onFs = () => { if (!document.fullscreenElement && fs.current) { fs.current = false; setPresent(false); setSpot(null) } }
    const onKey = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement).closest('input, textarea, select')) return
      if (e.key === 'Escape') { setPresent(false); setSpot(null) }
      else if (e.key === 'r' || e.key === 'R') refreshAll()
      else if (e.key === 'p' || e.key === 'P' || e.key === ' ') { e.preventDefault(); setPaused((v) => !v) }
      else if (e.key === 'ArrowRight') { e.preventDefault(); setSpot((s) => (s === null ? 0 : (s + 1) % Math.max(1, chartTiles.length))) }
      else if (e.key === 'ArrowLeft') { e.preventDefault(); setSpot((s) => (s === null ? chartTiles.length - 1 : (s - 1 + chartTiles.length) % Math.max(1, chartTiles.length))) }
      else if (e.key === 'ArrowUp' || e.key === 'a' || e.key === 'A') setSpot(null)
    }
    document.addEventListener('fullscreenchange', onFs)
    window.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('fullscreenchange', onFs)
      window.removeEventListener('keydown', onKey)
      if (document.fullscreenElement) void document.exitFullscreen().catch(() => undefined)
      fs.current = false
    }
  }, [present, refreshAll, chartTiles.length])

  const results = useMemo(() => Object.fromEntries(used.map((c) => [c.id, resultOf(runs[c.id])])), [used, runs])
  const oldest = useMemo(() => Object.values(results).flatMap((r) => (r ? [r] : [])).sort((a, b) => a.asOf.localeCompare(b.asOf))[0], [results])

  if (!dash) return <div className="dash"><EmptyState title="This dashboard does not exist." hint="It may have been deleted." action={{ label: 'Back to dashboards', onClick: () => go({ kind: 'list' }) }} /></div>

  const saveDraft = async (): Promise<boolean> => {
    if (!draft) return true
    setSaving(true)
    try {
      const api = await dashboardsApi()
      const saved = await api.saveDashboard({ ...dash, name: draft.name.trim() || dash.name, description: draft.description, tiles: draft.tiles, refresh: draft.refresh })
      putDashboard(saved)
      return true
    } catch (e) { toast(errorMessage(e), 'danger'); return false } finally { setSaving(false) }
  }
  const save = async () => { if (await saveDraft()) { setDraft(null); toast('Dashboard saved.') } }
  const png = async (blob: Blob, name: string) => {
    downloadBlob(blob, fileName(name, 'png'))
    const copied = await copyImage(blob).then(() => true, () => false)
    toast(copied ? `Saved ${fileName(name, 'png')} and copied the image.` : `Saved ${fileName(name, 'png')}.`)
  }
  const chartImage = async (chartId: string) => {
    const c = charts.find((x) => x.id === chartId)
    if (!c) return
    try { await png(await chartPng(c, results[chartId] ?? null), c.name) } catch (e) { toast(errorMessage(e), 'danger') }
  }
  const dashImage = async () => {
    try { await png(await dashboardPng({ ...dash, tiles }, charts, results), dash.name) } catch (e) { toast(errorMessage(e), 'danger') }
  }
  const openChart = (chartId: string) => {
    const c = charts.find((x) => x.id === chartId)
    if (c) go({ kind: 'builder', draft: toDraftChart(c), then: { kind: 'dashboard', id: dash.id } })
  }
  const setTiles = (next: readonly Tile[]) => setDraft((d) => (d ? { ...d, tiles: next } : d))
  const spotTile = spot === null ? undefined : chartTiles[spot]
  const rule = draft?.refresh ?? dash.refresh

  return (
    <div className={`dash ${present ? 'present' : ''}`} ref={root} data-testid="dashboard" aria-label={`Dashboard ${dash.name}`}>
      <div className="dash-bar" role="toolbar" aria-label="Dashboard tools">
        {!present && <button className="btn ghost" onClick={() => go({ kind: 'list' })}><ArrowLeft size={14} aria-hidden /> Dashboards</button>}
        {editing
          ? <input className="input" aria-label="Dashboard name" style={{ width: 240 }} value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
          : <h2>{dash.name}</h2>}
        <span className="muted" role="status" data-testid="as-of">{oldest ? asOfText(oldest, now) : busy ? 'Loading…' : ''}</span>
        <span className="grow" />
        {editing ? (
          <>
            <label className="sr-only" htmlFor="rule">Refresh rule</label>
            <select id="rule" className="input" style={{ width: 150 }} value={rule.rule} onChange={(e) => setDraft({ ...draft, refresh: e.target.value === 'interval' ? { rule: 'interval', everySeconds: draft.refresh.everySeconds ?? 60 } : { rule: e.target.value === 'on_open' ? 'on_open' : 'manual' } })}>
              <option value="manual">Refresh by hand</option><option value="on_open">Refresh on open</option><option value="interval">Refresh every…</option>
            </select>
            {rule.rule === 'interval' && (
              <>
                <label className="sr-only" htmlFor="every">Seconds between refreshes</label>
                <input id="every" className="input" type="number" min={10} max={86400} style={{ width: 90 }} value={rule.everySeconds ?? 60} onChange={(e) => setDraft({ ...draft, refresh: { rule: 'interval', everySeconds: Number(e.target.value) } })} />
                <span className="muted">seconds</span>
              </>
            )}
            <button className="btn" onClick={() => setAdding(true)}><Plus size={14} aria-hidden /> Add chart</button>
            <button className="btn" onClick={() => setTiles([...draft.tiles, { id: newId(), kind: 'text', text: '', ...nextSpot(draft.tiles, 4, 2) }])}><StickyNote size={14} aria-hidden /> Add note</button>
            <button className="btn primary" disabled={saving} onClick={() => void save()}>Save</button>
            <button className="btn ghost" onClick={() => setDraft(null)}><X size={14} aria-hidden /> Cancel</button>
          </>
        ) : (
          <>
            {dash.refresh.rule !== 'manual' && <span className="badge">{dash.refresh.rule === 'on_open' ? 'Refreshes on open' : `Every ${dash.refresh.everySeconds ?? 60} s`}</span>}
            <button className="btn" disabled={busy} onClick={refreshAll}><RefreshCw size={14} aria-hidden /> Refresh</button>
            {present && <button className="btn" aria-pressed={paused} onClick={() => setPaused((v) => !v)}>{paused ? 'Resume auto refresh' : 'Pause auto refresh'}</button>}
            {!present && <button className="btn" onClick={() => setDraft(draftOf(dash))}><Pencil size={14} aria-hidden /> Edit</button>}
            {!present && <button className="btn" onClick={() => void dashImage()}><Download size={14} aria-hidden /> PNG</button>}
            {!present && <button className="btn" onClick={() => setExporting(true)}><FileJson size={14} aria-hidden /> Export</button>}
            <button className="btn" onClick={() => { setSpot(null); setPresent((v) => !v) }}><Maximize2 size={14} aria-hidden /> {present ? 'Exit (Esc)' : 'Present'}</button>
          </>
        )}
      </div>
      {clashes.length > 0 && <div className="callout warn" role="alert" style={{ margin: 8 }}>Two charts declare the same filter with different types: {clashes.join('; ')}. The first one is used.</div>}
      {!editing && <Filters defs={defs} values={values} onChange={(n: string, v: ParamValue) => setEdits((c) => ({ ...c, [n]: v }))} />}
      <div className="dash-body">
        {tiles.length === 0 && (
          editing
            ? <EmptyState title="This dashboard is empty." hint="Add a chart or a note, then Save." />
            : <EmptyState title="This dashboard is empty." hint="Edit it to add charts and notes." action={{ label: 'Edit dashboard', onClick: () => setDraft(draftOf(dash)) }} />
        )}
        {spotTile && present
          ? <div className="dash-tile" style={{ position: 'relative', height: 'calc(100vh - 110px)' }}><TileCard tile={spotTile} chart={charts.find((c) => c.id === spotTile.chartId)} run={runs[spotTile.chartId]} now={now} editing={false} chrome={false} onRefresh={() => undefined} onOpenChart={() => undefined} onPng={() => undefined} onRemove={() => undefined} onText={() => undefined} onHeadDown={() => undefined} /></div>
          : tiles.length > 0 && (
            <Grid tiles={tiles} charts={charts} runs={runs} now={now} editing={editing} chrome={!present} onTiles={setTiles}
              onRefresh={(cid) => void runOne(cid, values, true)} onOpenChart={openChart} onPng={(cid) => void chartImage(cid)} />
          )}
      </div>
      {adding && draft && (
        <Dialog title="Add a chart" onClose={() => setAdding(false)} footer={<button className="btn ghost" onClick={() => setAdding(false)}>Close</button>}>
          {charts.length === 0 && <p className="muted">There are no saved charts yet.</p>}
          <ul style={{ listStyle: 'none', margin: 0, padding: 0 }}>
            {charts.map((c) => (
              <li key={c.id} className="list-row">
                <span style={{ flex: 1 }}><strong>{c.name}</strong> <span className="muted">{c.type} on {c.connectionName ?? c.connectionId}</span></span>
                <button className="btn" onClick={() => { setTiles([...draft.tiles, { id: newId(), kind: 'chart', chartId: c.id, ...nextSpot(draft.tiles, 6, 5) }]); setAdding(false) }}>Add</button>
              </li>
            ))}
          </ul>
          <button className="btn primary" style={{ marginTop: 12 }} onClick={() => { setAdding(false); void saveDraft().then((ok) => { if (ok) go({ kind: 'builder', draft: { name: '', connectionId: charts[0]?.connectionId ?? '', sql: '', type: 'bar', mapping: {}, options: { legend: 'bottom', palette: 'default' }, params: [] }, then: { kind: 'dashboard', id: dash.id } }) }) }}>Create a new chart</button>
        </Dialog>
      )}
      {exporting && <ExportJsonDialog id={dash.id} name={dash.name} onClose={() => setExporting(false)} />}
    </div>
  )
}

