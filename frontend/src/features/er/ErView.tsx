import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronsDownUp, ChevronsUpDown, Download, ExternalLink, FolderOpen, LayoutDashboard, Lock, Maximize, MessageSquareText, RefreshCw, Save, Table2, ZoomIn, ZoomOut } from 'lucide-react'
import { erDiffApi, type ErModel, type SavedDiagram } from '../../api/erdiff'
import { errorMessage, isCoreError, type ConnectionId } from '../../api/types'
import type { ViewProps } from '../../app/registry'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { Canvas } from './Canvas'
import { OpenDiagramDialog, SaveDiagramDialog } from './DiagramDialogs'
import { parseState, restrictTo, type DiagramState } from './diagramState'
import { download, exportSvgText, fileNameFor, svgToPng } from './exportImage'
import { autoLayout, boundsOf, boxOf, centerOn, fitView, firstSelection, matchTables, placeBelow, visibleRelations, zoomAt, type Pos, type Positions, type View } from './model'
import { TablePicker } from './TablePicker'
import './er.css'

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: unknown } | { readonly kind: 'ready'; readonly model: ErModel }
type Dialog = { readonly kind: 'save'; readonly asNew: boolean } | { readonly kind: 'open' } | null
type Saved = { readonly id: string; readonly name: string; readonly updatedAt: string }

/** The ER diagram tab (view `er`). The connection is the tab's; the schema is in `params.schema`, the database in `params.catalog`. */
export function ErView({ tab }: ViewProps) {
  if (tab.connectionId === null) return <ErrorState error={{ message: 'This diagram has no connection.', hint: 'Open it again from the explorer.' }} />
  return <Er connectionId={tab.connectionId} schemaParam={tab.params['schema'] ?? ''} catalog={tab.params['catalog'] ?? ''} />
}

const ZOOM_STEP = 1.25

function Er({ connectionId, schemaParam, catalog }: { connectionId: ConnectionId; schemaParam: string; catalog: string }) {
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const [schemas, setSchemas] = useState<readonly string[]>([])
  const [schema, setSchema] = useState(schemaParam)
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [reload, setReload] = useState(0)
  const [included, setIncluded] = useState<readonly string[]>([])
  const [positions, setPositions] = useState<Positions>({})
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set())
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 })
  const [size, setSize] = useState({ w: 0, h: 0 })
  const [selected, setSelected] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [picker, setPicker] = useState(true)
  const [comments, setComments] = useState(false)
  const [locked, setLocked] = useState(false)
  const [dialog, setDialog] = useState<Dialog>(null)
  const [current, setCurrent] = useState<Saved | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const worldRef = useRef<SVGGElement>(null)
  const wantFit = useRef(true)
  const keep = useRef(false) // a refresh keeps what the person arranged
  const pending = useRef<DiagramState | null>(null)
  const toast = useUi((s) => s.toast)
  const openTable = useWorkspace((s) => s.openTable)

  // The schemas of the connection for the select; the diagram itself does not need a session.
  useEffect(() => {
    let live = true
    void (async () => {
      const s = await useConnections.getState().open(connectionId)
      if (!s) return
      const list = await getApi().listSchemas(s.sessionId)
      if (!live) return
      setSchemas(list)
      setSchema((cur) => cur || s.schema)
    })().catch(() => undefined) // the select just stays empty; loading the model reports the connection problem itself
    return () => { live = false }
  }, [connectionId])

  useEffect(() => {
    const ctl = new AbortController()
    setLoad({ kind: 'loading' })
    void (async () => {
      const api = await erDiffApi()
      return api.getModel({ connectionId, ...(schema ? { schema } : {}), ...(catalog ? { database: catalog } : {}) }, ctl.signal)
    })().then((model) => {
      if (ctl.signal.aborted) return
      const names = new Set(model.tables.map((t) => t.name))
      const saved = pending.current
      pending.current = null
      if (saved) {
        const s = restrictTo(saved, names)
        const inc = s.tables.length > 0 ? s.tables : firstSelection(model)
        const col = new Set(s.collapsed)
        const base = { ...s.positions }
        const need = model.tables.filter((t) => inc.includes(t.name) && !base[t.name])
        const placed = model.tables.filter((t) => base[t.name] && inc.includes(t.name)).map((t) => boxOf(t, base[t.name] ?? { x: 0, y: 0 }, col.has(t.name)))
        setIncluded(inc); setCollapsed(col); setPositions({ ...base, ...placeBelow(need, model.relations, placed, col) })
        if (s.view) { setView(s.view); wantFit.current = false } else wantFit.current = true
      } else if (keep.current) {
        const inc = included.filter((n) => names.has(n))
        setIncluded(inc); setCollapsed((c) => new Set([...c].filter((n) => names.has(n))))
        const fresh = model.tables.filter((t) => inc.includes(t.name) && !positions[t.name])
        setPositions((p) => ({ ...p, ...placeBelow(fresh, model.relations, model.tables.filter((t) => p[t.name] && inc.includes(t.name)).map((t) => boxOf(t, p[t.name] ?? { x: 0, y: 0 }, false)), new Set()) }))
      } else {
        const inc = firstSelection(model)
        const shown = model.tables.filter((t) => inc.includes(t.name))
        setIncluded(inc); setCollapsed(new Set()); setPositions(autoLayout(shown, model.relations, new Set())); setSelected(null); setCurrent(null)
        wantFit.current = true
      }
      keep.current = false
      setLoad({ kind: 'ready', model })
    }, (error: unknown) => { if (!ctl.signal.aborted) setLoad({ kind: 'error', error }) })
    return () => ctl.abort()
    // `included` and `positions` are read only for a refresh; they must not restart the load.
  }, [connectionId, schema, catalog, reload]) // eslint-disable-line react-hooks/exhaustive-deps

  const model = load.kind === 'ready' ? load.model : null
  const includedSet = useMemo(() => new Set(included), [included])
  const shown = useMemo(() => (model ? model.tables.filter((t) => includedSet.has(t.name)) : []), [model, includedSet])
  const rel = useMemo(() => (model ? visibleRelations(model.relations, includedSet) : { drawn: [], hidden: 0 }), [model, includedSet])
  const matchList = useMemo(() => matchTables(shown, query), [shown, query])
  const matches = useMemo(() => (query.trim() === '' ? null : new Set(matchList)), [query, matchList])
  const matchAt = useRef(0)

  const boxes = useMemo(() => shown.flatMap((t) => { const p = positions[t.name]; return p ? [boxOf(t, p, collapsed.has(t.name))] : [] }), [shown, positions, collapsed])
  const fit = useCallback((): void => { setView(fitView(boundsOf(boxes), size.w, size.h)) }, [boxes, size])
  useEffect(() => { if (wantFit.current && load.kind === 'ready' && size.w > 0 && boxes.length > 0) { wantFit.current = false; fit() } }, [load.kind, size, boxes, fit])

  const onSize = useCallback((w: number, h: number) => setSize((s) => (s.w === w && s.h === h ? s : { w, h })), [])
  const onMove = useCallback((name: string, p: Pos) => setPositions((all) => ({ ...all, [name]: p })), [])
  const onToggle = useCallback((name: string) => setCollapsed((c) => { const n = new Set(c); if (n.has(name)) n.delete(name); else n.add(name); return n }), [])
  const onOpen = useCallback((name: string) => {
    openTable(connectionId, { schema: model?.schema ?? schema, name, kind: 'table', ...(catalog ? { catalog } : {}) }, true)
  }, [openTable, connectionId, model, schema, catalog])

  const setIncludedNames = useCallback((names: readonly string[]): void => {
    if (!model) return
    const want = new Set(names)
    const added = model.tables.filter((t) => want.has(t.name) && !positions[t.name])
    setPositions((p) => ({ ...p, ...placeBelow(added, model.relations, model.tables.filter((t) => p[t.name] && want.has(t.name)).map((t) => boxOf(t, p[t.name] ?? { x: 0, y: 0 }, collapsed.has(t.name))), collapsed) }))
    setIncluded(model.tables.map((t) => t.name).filter((n) => want.has(n)))
    setSelected((s) => (s !== null && want.has(s) ? s : null))
  }, [model, positions, collapsed])
  const toggleIncluded = useCallback((name: string) => setIncludedNames(includedSet.has(name) ? included.filter((n) => n !== name) : [...included, name]), [setIncludedNames, includedSet, included])

  const relayout = (): void => { setPositions((p) => ({ ...p, ...autoLayout(shown, rel.drawn, collapsed) })); wantFit.current = true }
  const zoomBy = (f: number): void => setView((v) => zoomAt(v, f, size.w / 2, size.h / 2))
  const jump = (): void => {
    if (matchList.length === 0) return
    const name = matchList[matchAt.current % matchList.length]
    matchAt.current++
    const b = boxes.find((x, i) => shown[i]?.name === name)
    if (name && b) { setSelected(name); setView((v) => centerOn(v, b.x + b.w / 2, b.y + b.h / 2, size.w, size.h)) }
  }

  const stateNow = (): DiagramState => ({ version: 1, tables: included, positions: Object.fromEntries(included.flatMap((n) => { const p = positions[n]; return p ? [[n, p]] : [] })), collapsed: [...collapsed].filter((n) => includedSet.has(n)), view })
  const save = async (name: string, asNew: boolean): Promise<void> => {
    const api = await erDiffApi()
    const base = { connectionId, name, ...(catalog ? { database: catalog } : {}), schema: model?.schema ?? schema, state: stateNow() }
    const saved = !asNew && current ? await api.saveDiagram({ ...base, id: current.id }, current.updatedAt) : await api.saveDiagram(base)
    setCurrent({ id: saved.id, name: saved.name, updatedAt: saved.updatedAt })
    toast(`Saved diagram ${saved.name}.`)
  }
  const openSaved = (d: SavedDiagram): void => {
    const s = parseState(d.state)
    if (!s) { toast(`The diagram ${d.name} could not be read.`, 'danger'); return }
    const sameSchema = (d.schema ?? '') === (model?.schema ?? schema) || (d.schema ?? '') === ''
    setCurrent({ id: d.id, name: d.name, updatedAt: d.updatedAt })
    if (sameSchema && model) {
      // same schema: apply it to the model on screen
      const names = new Set(model.tables.map((t) => t.name))
      const r = restrictTo(s, names)
      const inc = r.tables.length > 0 ? r.tables : firstSelection(model)
      const col = new Set(r.collapsed)
      const need = model.tables.filter((t) => inc.includes(t.name) && !r.positions[t.name])
      const placed = model.tables.filter((t) => r.positions[t.name] && inc.includes(t.name)).map((t) => boxOf(t, r.positions[t.name] ?? { x: 0, y: 0 }, col.has(t.name)))
      setIncluded(inc); setCollapsed(col); setPositions({ ...r.positions, ...placeBelow(need, model.relations, placed, col) }); setSelected(null)
      if (r.view) setView(r.view); else { wantFit.current = true }
    } else { pending.current = s; setSchema(d.schema ?? '') }
  }

  const exportAs = async (kind: 'png' | 'svg'): Promise<void> => {
    const world = worldRef.current
    if (!world || boxes.length === 0) return
    setBusy(kind)
    try {
      const out = exportSvgText(world, boundsOf(boxes))
      const base = current?.name ?? `er-${model?.schema ?? schema}`
      if (kind === 'svg') download(new Blob([out.text], { type: 'image/svg+xml' }), fileNameFor(base, 'svg'))
      else download(await svgToPng(out.text, out.width, out.height), fileNameFor(base, 'png'))
    } catch (e) { toast(`Export failed: ${errorMessage(e)}`, 'danger') } finally { setBusy(null) }
  }

  const header = (
    <div className="er-bar" role="toolbar" aria-label="ER diagram">
      <button className="btn" aria-pressed={picker} onClick={() => setPicker((v) => !v)} title="Choose the tables in the diagram"><Table2 size={14} /> Tables</button>
      <label className="er-field">Schema
        <select className="input" aria-label="Schema" value={schema || model?.schema || ''} onChange={(e) => { keep.current = false; setSchema(e.target.value) }} disabled={schemas.length === 0}>
          {schemas.length === 0 && <option value={schema || model?.schema || ''}>{schema || model?.schema || 'default'}</option>}
          {schemas.map((s) => <option key={s} value={s}>{s}</option>)}
        </select>
      </label>
      <input className="input er-search" type="search" aria-label="Search tables and columns" placeholder="Search tables and columns"
        value={query} onChange={(e) => { matchAt.current = 0; setQuery(e.target.value) }} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); jump() } }} />
      <span className="muted er-count" role="status" aria-live="polite">{matches ? `${matchList.length} match${matchList.length === 1 ? '' : 'es'}` : ''}</span>
      <span className="spacer" />
      <button className="btn icon" aria-label="Zoom out" title="Zoom out (-)" onClick={() => zoomBy(1 / ZOOM_STEP)}><ZoomOut size={14} /></button>
      <span className="muted er-zoom" data-testid="er-zoom">{Math.round(view.k * 100)}%</span>
      <button className="btn icon" aria-label="Zoom in" title="Zoom in (+)" onClick={() => zoomBy(ZOOM_STEP)}><ZoomIn size={14} /></button>
      <button className="btn" aria-pressed={comments} onClick={() => setComments((v) => !v)} title="Show table and column comments on the cards"><MessageSquareText size={14} /> Comments</button>
      <button className="btn" aria-pressed={locked} onClick={() => setLocked((v) => !v)} title="Lock the layout: tables cannot be dragged or moved with the keys"><Lock size={14} /> Lock</button>
      <button className="btn" onClick={fit} disabled={boxes.length === 0} title="Fit the diagram to the window"><Maximize size={14} /> Fit</button>
      <button className="btn" onClick={relayout} disabled={boxes.length === 0} title="Arrange the tables again"><LayoutDashboard size={14} /> Auto layout</button>
      <button className="btn icon" aria-label="Collapse all tables" title="Collapse all tables" disabled={boxes.length === 0} onClick={() => setCollapsed(new Set(included))}><ChevronsDownUp size={14} /></button>
      <button className="btn icon" aria-label="Expand all tables" title="Expand all tables" disabled={boxes.length === 0} onClick={() => setCollapsed(new Set())}><ChevronsUpDown size={14} /></button>
      <button className="btn" disabled={selected === null} onClick={() => selected && onOpen(selected)} title="Open the selected table"><ExternalLink size={14} /> Open table</button>
      <button className="btn icon" aria-label="Refresh from the database" title="Read the schema again" onClick={() => { keep.current = true; setReload((n) => n + 1) }}><RefreshCw size={14} /></button>
      <span className="er-sep" aria-hidden />
      <button className="btn" disabled={model === null} onClick={() => (current ? void save(current.name, false).catch((e: unknown) => toast(errorMessage(e), 'danger')) : setDialog({ kind: 'save', asNew: true }))}><Save size={14} /> {current ? 'Save' : 'Save…'}</button>
      {current && <button className="btn" onClick={() => setDialog({ kind: 'save', asNew: true })}>Save as…</button>}
      <button className="btn" onClick={() => setDialog({ kind: 'open' })}><FolderOpen size={14} /> Open…</button>
      <button className="btn" disabled={boxes.length === 0 || busy !== null} onClick={() => void exportAs('png')}><Download size={14} /> PNG</button>
      <button className="btn" disabled={boxes.length === 0 || busy !== null} onClick={() => void exportAs('svg')}><Download size={14} /> SVG</button>
    </div>
  )

  let body: React.ReactNode
  if (load.kind === 'loading') body = <div data-testid="er-loading"><Skeleton rows={6} /></div>
  else if (load.kind === 'error') {
    const e = load.error
    body = <ErrorState error={isCoreError(e) ? e : { message: errorMessage(e) }} onRetry={() => setReload((n) => n + 1)} />
  } else if (load.model.tables.length === 0) body = <EmptyState title={`No tables in ${load.model.schema || 'this schema'}`} hint="Pick another schema above, or create a table first." />
  else body = (
    <div className="er-main">
      {picker && <TablePicker tables={load.model.tables} included={includedSet} onToggle={toggleIncluded} onSet={setIncludedNames} />}
      <div className="er-stage">
        {shown.length === 0
          ? <EmptyState title="No tables selected" hint="Choose tables in the list to draw them." action={{ label: 'Show all tables', onClick: () => setIncludedNames(load.model.tables.map((t) => t.name)) }} />
          : <Canvas tables={shown} relations={rel.drawn} positions={positions} collapsed={collapsed} comments={comments} locked={locked} selected={selected} matches={matches} view={view} onView={setView} onMove={onMove}
              onSelect={setSelected} onOpen={onOpen} onToggle={onToggle} worldRef={worldRef} onSize={onSize} />}
      </div>
    </div>
  )

  return (
    <section className="er" data-testid="er-view" aria-label={`ER diagram of ${conn?.name ?? 'the connection'}`}>
      {header}
      {body}
      {model && (
        <footer className="er-foot muted" data-testid="er-foot">
          <span>{shown.length} of {model.tables.length} tables · {rel.drawn.length} relationships</span>
          {rel.hidden > 0 && <span>{rel.hidden} more link to tables that are not shown</span>}
          {model.tables.length > included.length && model.tables.length > 150 && included.length <= 40 && <span>Started with the 40 most connected of {model.tables.length} tables.</span>}
          {current && <span>Diagram: {current.name}</span>}
        </footer>
      )}
      {dialog?.kind === 'save' && <SaveDiagramDialog initial={dialog.asNew ? '' : (current?.name ?? '')} save={(n) => save(n, dialog.asNew)} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'open' && <OpenDiagramDialog connectionId={connectionId} open={openSaved} onClose={() => setDialog(null)} />}
    </section>
  )
}
