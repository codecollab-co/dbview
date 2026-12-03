import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, ChevronUp, Sparkles, Square, X } from 'lucide-react'
import type { Cell, ConnectionId, Row } from '../../api/types'
import { COPY_AS_FORMATS, type CopyAsFormat } from '../../api/work'
import { formatCopy, type CopyFormat } from '../../lib/copyAs'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { EmptyState, ErrorState } from '../../components/States'
import { chartFromResult, exportResult, type ExportFormatId } from '../../app/registry'
import { cellText, formatDuration } from '../../lib/format'
import { filterClause, nextSort, orderByOf, sortOfOrderBy, type ColumnFilter } from '../../lib/columnFilter'
import { composeView, NO_VIEW, rowWindowSql, type ViewSpec } from '../../lib/sqlView'
import { askAi } from '../../state/ai'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useConsoles } from '../../state/consoles'
import { useUi } from '../../state/ui'
import { DataGrid } from '../grid/DataGrid'
import type { Pos, Rect } from '../grid/gridModel'
import { aggregate } from './aggregate'
import { CellViewerPanel } from './CellViewerPanel'
import { ColumnFilterPopover, type Picked } from './ColumnFilterPopover'
import { identityLayout, isIdentity, moveColumn, pinnedCount, showAll, toggleHidden, togglePinned, visibleColumns, type ColumnLayout } from './columnLayout'
import { DEFAULT_VALUE, inputToCell, NULL_VALUE } from './editLogic'
import { EditBar } from './EditBar'
import { findCells, localView, type SortSpec } from './localView'
import { PreviewDialog } from './PreviewDialog'
import { ViewBars } from './ResultBars'
import { ResultToolbar } from './ResultToolbar'
import './work.css'
import type { ResultModel } from './resultModel'
import { RowDetail } from './RowDetail'
import { useResult } from './useResult'

const nf = new Intl.NumberFormat('en-US')
/** The formats offered in the Export menu; the wizard that opens can change it. */
const EXPORT_FORMATS: readonly { readonly id: ExportFormatId; readonly label: string }[] = [{ id: 'csv', label: 'CSV' }, { id: 'json', label: 'JSON' }, { id: 'sql', label: 'SQL INSERTs' }, { id: 'xlsx', label: 'Excel' }]
const LOCAL_ROWS = 20_000 // = the grid cache (40 pages of 500)
/** A table opens with a count that stops here (exact below it, the database's estimate above); a click counts everything. */
const OPEN_COUNT_CAP = 10_000
const COPY_LABEL: Readonly<Record<CopyAsFormat, string>> = { insert: 'INSERT statements', update: 'UPDATE statements', delete: 'DELETE statements', in: 'IN list', csv: 'CSV', tsv: 'TSV', json: 'JSON', markdown: 'Markdown table', values: 'VALUES list' }

/** Where the result runs: the console or table tab that holds it, and the connection. */
/** `table` is set for a table tab: the WHERE and ORDER BY bar belongs to it, and filters are written by the core for that table. */
export type ResultContext = { readonly tabId: string; readonly connectionId: ConnectionId | null; readonly catalog?: string; readonly schema?: string; readonly table?: { readonly schema: string; readonly name: string; readonly catalog?: string } }

/** One result: toolbar, WHERE and ORDER BY (table tabs), search bar, grid, edit notes and row detail, and the status line. */
export function ResultView({ model, label, ctx }: { model: ResultModel; label: string; ctx: ResultContext }) {
  const version = useResult(model)
  const toast = useUi((s) => s.toast)
  const defaultSize = useUi((s) => s.settings.defaultPageSize)
  const openDialog = useUi((s) => s.openDialog)
  const conn = useConnections((s) => s.items.find((c) => c.id === ctx.connectionId))
  const run = useConsoles((s) => s.run)
  const typeId = conn?.typeId ?? 'postgres'
  const [asTable, setAsTable] = useState(false)
  const [elapsed, setElapsed] = useState(0)
  const [filter, setFilter] = useState('')
  const [search, setSearch] = useState({ text: '', at: 0 })
  const [sort, setSort] = useState<SortSpec | null>(null) // local sort: only for streamed results, which the core cannot re-order
  const [layout, setLayout] = useState<ColumnLayout>(() => identityLayout(model.columns.length))
  const [layoutKey, setLayoutKey] = useState(model.columns.map((c) => c.name).join('\u0000'))
  const [rect, setRect] = useState<Rect | null>(null)
  const [focus, setFocus] = useState<Pos | null>(null)
  const [detail, setDetail] = useState(false)
  const [menu, setMenu] = useState<{ x: number; y: number; items: readonly MenuItem[]; label: string } | null>(null)
  const [viewer, setViewer] = useState<{ row: number; col: number; cell: Cell } | null>(null)
  const [previewing, setPreviewing] = useState(false)
  const [filterBox, setFilterBox] = useState<{ col: number; x: number; y: number } | null>(null)
  const wantRef = useRef(false) // read by the effect below: the state may still be the old one when the model changes in the same click
  const setWant = (on: boolean) => { wantRef.current = on; if (on) setEditTick((n) => n + 1) }
  const [, setEditTick] = useState(0) // the effect that opens the edit session runs on the next render
  const queued = useRef<(() => void)[]>([]) // what the person did before the edit session was open: done as soon as it is
  const [jump, setJump] = useState<{ row: number; col: number; nonce: number } | null>(null)
  const nonce = useRef(0)
  const running = model.state.status === 'queued' || model.state.status === 'running'
  const edit = model.edit
  const dirty = edit?.dirty === true
  const connectionName = conn?.name ?? ''

  const colKey = model.columns.map((c) => c.name).join('\u0000')
  if (layoutKey !== colKey) { setLayoutKey(colKey); setLayout(identityLayout(model.columns.length)); setSort(null); setSearch({ text: '', at: 0 }) }
  const visible = useMemo(() => visibleColumns(layout), [layout])
  const identity = isIdentity(layout)
  const gridColumns = useMemo(() => (identity ? model.columns : visible.flatMap((c) => { const col = model.columns[c]; return col ? [col] : [] })), [identity, visible, model.columns])

  useEffect(() => {
    if (!running) return
    const t0 = Date.now()
    const id = setInterval(() => setElapsed(Date.now() - t0), 250)
    return () => clearInterval(id)
  }, [running])

  const ready = model.finished && model.hasRows && model.state.status === 'done'
  /** Runs the statement again in place of `m`. A total already counted stays when the rows are the same (`fresh` says they may not be). */
  const rerun = (m: ResultModel, over: { view?: ViewSpec; pageSize?: number; fresh?: boolean } = {}) => {
    const view = over.view ?? m.view
    const count = !over.fresh && over.view === undefined && m.count.kind === 'done' ? m.count.result : undefined
    void run(ctx.tabId, ctx.connectionId, composeView(m.baseSql, view), { mode: m.mode, pageSize: over.pageSize ?? m.pageSize, replace: { id: m.id, baseSql: m.baseSql, view, count } })
  }
  // After a refresh or a commit the result is a new model: edit mode carries over to it.
  useEffect(() => { if (wantRef.current && ready && !model.edit) void model.startEdit(connectionName, () => rerun(model, { fresh: true })) }) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (edit?.ready && queued.current.length > 0) { const todo = queued.current; queued.current = []; todo.forEach((f) => f()) } })
  const closeEdit = () => { setWant(false); queued.current = []; void model.stopEdit() }
  /** Runs `f` now when the edit session is open; otherwise opens it first (the toolbar and a cell edit need no separate Edit button). */
  const withEdit = (f: (e: NonNullable<typeof edit>) => void) => {
    if (edit?.ready) { f(edit); return }
    queued.current.push(() => { const e = model.edit; if (e?.ready) f(e) })
    if (!edit) setWant(true)
  }

  // A table opens with its total: counted up to a cap, then the database's estimate. A click counts everything.
  useEffect(() => { if (model.mode === 'paged' && ready && model.count.kind === 'none' && model.exactTotal === null) void model.countRows('auto', OPEN_COUNT_CAP) }, [model, ready, model.count.kind]) // eslint-disable-line react-hooks/exhaustive-deps

  // shortcut: only the first LOCAL_ROWS rows take part in filter, sort and search, because they work on rows already in the cache.
  const filtering = filter.trim() !== '' || sort !== null
  const order = !filtering ? null : localView(model.columns, Array.from({ length: Math.min(model.rowCount, LOCAL_ROWS) }, (_, i) => model.getRow(i)), filter, sort)
  useEffect(() => { if (order !== null) model.ensureRange(0, LOCAL_ROWS) }, [model, order])
  const srcRow = (i: number): number | undefined => (order ? order[i] : i)

  const hits = useMemo(() => {
    if (!search.text.trim()) return []
    const n = Math.min(order ? order.length : model.shownCount, LOCAL_ROWS)
    const rows = Array.from({ length: n }, (_, i) => { const s = order ? order[i] : i; return s === undefined ? undefined : model.displayRow(s) })
    return findCells(rows, identity ? model.columns.map((_, i) => i) : visible, search.text)
  }, [search.text, order, version, identity, visible]) // eslint-disable-line react-hooks/exhaustive-deps
  const goHit = (at: number) => {
    const h = hits[(at + hits.length) % Math.max(1, hits.length)]
    setSearch({ ...search, at: (at + hits.length) % Math.max(1, hits.length) })
    if (h) setJump({ ...h, nonce: ++nonce.current })
  }

  const srcCol = (c: number): number => visible[c] ?? c
  const filterScope = ctx.table ? { database: ctx.table.catalog, schema: ctx.table.schema } : { database: useConsoles.getState().byTab[ctx.tabId]?.session?.catalog, schema: useConsoles.getState().byTab[ctx.tabId]?.session?.schema }
  const filterRequest = useMemo(() => {
    if (!filterBox || !ctx.connectionId) return null
    // The list is made from the statement without this column's own filter, so its other values stay on offer.
    const others = (model.view.filters ?? []).filter((f) => f.column !== model.columns[filterBox.col]?.name)
    return { connectionId: ctx.connectionId, ...(filterScope.database ? { database: filterScope.database } : {}), ...(filterScope.schema ? { schema: filterScope.schema } : {}), sql: composeView(model.baseSql, { where: model.view.where, orderBy: '', filters: others }) }
  }, [filterBox?.col]) // eslint-disable-line react-hooks/exhaustive-deps
  const total = model.rowCount
  const shown = order ? order.length : model.shownCount
  const getRow = (i: number): Row | undefined => {
    const s = srcRow(i)
    const row = s === undefined ? undefined : model.displayRow(s)
    return !row || identity ? row : visible.map((c) => row[c] ?? { kind: 'null' as const })
  }
  const absRows = (r: Rect): number[] => {
    const out: number[] = []
    for (let i = r.r0; i <= r.r1 && out.length < 5000; i++) { const s = srcRow(i); if (s !== undefined && s < model.rowCount) out.push(model.offset + s) }
    return out
  }
  const selectionCols = (r: Rect): string[] => gridColumns.slice(r.c0, r.c1 + 1).map((c) => c.name)

  // What the selected cells add up to: the status bar shows it (set only for two cells or more).
  const agg = rect && (rect.r1 > rect.r0 || rect.c1 > rect.c0) ? aggregate((function* () { for (let i = rect.r0; i <= Math.min(rect.r1, rect.r0 + 50_000); i++) { const row = getRow(i); for (let c = rect.c0; c <= rect.c1; c++) yield row?.[c] } })()) : null
  const statsKey = agg ? `${agg.count}|${agg.numeric?.sum ?? ''}|${agg.numeric?.avg ?? ''}` : ''
  useEffect(() => {
    useUi.setState({ selectionStats: agg ? { count: agg.count, ...(agg.numeric ? { sum: agg.numeric.sum, avg: agg.numeric.avg } : {}) } : null })
  }, [statsKey]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => useUi.setState({ selectionStats: null }), [])

  const st = model.state
  if (st.status === 'failed') {
    const sql = model.info?.sql ?? ''
    const cleared = model.view.where !== '' || model.view.orderBy !== '' || (model.view.filters?.length ?? 0) > 0
    return (
      <ErrorState error={st.error} extra={<>
        {cleared && <button className="btn" onClick={() => rerun(model, { view: NO_VIEW })}>Remove the filters and ordering</button>}
        {sql && <button className="btn" onClick={() => void askAi('fix_error', { sql, lastError: [`${st.error.code}: ${st.error.message}`, 'detail' in st.error ? (st.error as { detail?: string }).detail : undefined].filter(Boolean).join('\n') })}><Sparkles size={14} aria-hidden /> Fix with AI</button>}
      </>} />
    )
  }
  if (st.status === 'cancelled') return <EmptyState title="Cancelled" hint="The statement was stopped. The connection is ready for the next one." />
  if (!model.hasRows) {
    if (st.status === 'done') {
      return <div className="msg" role="status">{st.rowsAffected !== null ? `${nf.format(st.rowsAffected)} row${st.rowsAffected === 1 ? '' : 's'} affected` : 'Statement finished'} in {formatDuration(st.durationMs)}</div>
    }
    return (
      <div className="state" role="status" aria-live="polite">
        <strong>Running… {elapsed >= 1000 ? formatDuration(elapsed) : ''}</strong>
        <button className="btn" onClick={() => void model.cancel()}><Square size={14} aria-hidden /> Stop</button>
      </div>
    )
  }

  const plus = st.status === 'done' ? st.rowCount === null && model.hasMore : model.hasMore
  const countText = order
    ? `${nf.format(order.length)} of ${nf.format(Math.min(total, LOCAL_ROWS))} loaded row${total === 1 ? '' : 's'}`
    : model.mode === 'paged'
    ? `${nf.format(total)} row${total === 1 ? '' : 's'}`
    : `${nf.format(total)}${plus ? '+' : ''} row${total === 1 ? '' : 's'}${st.status === 'done' ? '' : ' · loading…'}`
  const editing = edit?.ready === true
  const readOnly = conn?.mode === 'read-only'
  /** Rows can be changed when the result is one table's rows (a table tab, or a SELECT whose columns say their table) on a connection that is not read-only. */
  const editable = !readOnly && (ctx.table !== undefined || model.columns.some((c) => c.table !== undefined && c.table !== ''))
  const pageBlock = dirty ? 'Commit or discard the changes first.' : null
  const goPage = (p: number) => { void model.gotoPage(p) }
  // The last page needs the exact total: an estimate or a lower bound would land on the wrong page.
  const goLast = async () => {
    if (model.count.kind !== 'done' || model.count.result.precision !== 'exact') await model.countRows('exact')
    const last = model.lastPage
    if (last !== null && model.count.kind === 'done' && model.count.result.precision === 'exact') goPage(last)
    else if (last !== null && model.exactTotal !== null) goPage(last)
    else toast('The last page is not known: the count did not finish.')
  }

  const copyAs = async (format: CopyAsFormat, r: Rect) => {
    const rows = absRows(r)
    if (rows.length === 0) { toast('Select rows that are already in the result first.'); return }
    try {
      const text = await getApi().work.copyAs({ executionId: model.id, format, rows, columns: selectionCols(r) })
      await navigator.clipboard.writeText(text)
      toast(`Copied ${rows.length} row${rows.length === 1 ? '' : 's'} as ${COPY_LABEL[format]}`)
    } catch (e) { toast(e instanceof Error ? e.message : 'Could not copy', 'danger') }
  }
  // The core copies from a result it holds whole; it refuses a paged one (NOT_SUPPORTED). Plain text formats then come from the page on screen.
  const LOCAL: Readonly<Partial<Record<CopyAsFormat, CopyFormat>>> = { csv: 'csv', tsv: 'tsv-headers', json: 'json', markdown: 'markdown', in: 'in-list' }
  const copyLocal = (format: CopyAsFormat, r: Rect) => {
    const f = LOCAL[format]
    if (!f) return
    const rows: Row[] = []
    for (let i = r.r0; i <= Math.min(r.r1, r.r0 + 9999); i++) { const row = getRow(i); if (row) rows.push(row.slice(r.c0, r.c1 + 1)) }
    void navigator.clipboard.writeText(formatCopy(f, gridColumns.slice(r.c0, r.c1 + 1), rows)).then(() => toast(`Copied ${rows.length} row${rows.length === 1 ? '' : 's'} as ${COPY_LABEL[format]}`), () => toast('Could not copy', 'danger'))
  }
  const copyItems = (r: Rect): MenuItem[] => COPY_AS_FORMATS.map((f): MenuItem => (model.mode === 'paged'
    ? { kind: 'item', label: `Copy as ${COPY_LABEL[f]}`, disabled: LOCAL[f] ? undefined : 'The core writes these from a streamed result. Run the statement in a console in Streamed mode.', onSelect: () => copyLocal(f, r) }
    : { kind: 'item', label: `Copy as ${COPY_LABEL[f]}`, onSelect: () => { void copyAs(f, r) } }))
  const openCell = (r: number, c: number) => {
    const s = srcRow(r)
    const cell = s === undefined ? undefined : model.displayRow(s)?.[srcCol(c)]
    if (s !== undefined && cell) setViewer({ row: s, col: srcCol(c), cell })
  }
  const eachCell = (r: Rect, fn: (row: number, col: number) => void) => { for (let i = r.r0; i <= r.r1; i++) { const s = srcRow(i); if (s !== undefined) for (let c = r.c0; c <= r.c1; c++) fn(s, srcCol(c)) } }
  const selRows = (r: Rect): number[] => { const out: number[] = []; for (let i = r.r0; i <= r.r1; i++) { const s = srcRow(i); if (s !== undefined) out.push(s) } return out }

  const addRow = () => withEdit((e) => { void e.addRow().then(() => setJump({ row: model.shownCount - 1, col: 0, nonce: ++nonce.current })) })
  const deleteSelected = () => { if (rect) { const rows = selRows(rect); withEdit((e) => { void e.deleteRows(rows) }) } }
  const editItems = (r: Rect): MenuItem[] => {
    if (!edit || !editing) return []
    const noKey = !edit.canUpdate ? 'This table has no key: choose the key columns above first.' : undefined
    return [
      { kind: 'separator' },
      { kind: 'item', label: 'Set to NULL', disabled: noKey && r.r0 < model.rowCount ? noKey : undefined, onSelect: () => eachCell(r, (row, col) => { void edit.setCell(row, col, NULL_VALUE) }) },
      { kind: 'item', label: 'Set to default', disabled: noKey && r.r0 < model.rowCount ? noKey : undefined, onSelect: () => eachCell(r, (row, col) => { void edit.setCell(row, col, DEFAULT_VALUE) }) },
      { kind: 'item', label: 'Add row', onSelect: addRow },
      { kind: 'item', label: 'Duplicate row', onSelect: () => { void edit.duplicateRows(selRows(r)) } },
      { kind: 'item', label: 'Delete row', danger: true, disabled: noKey, onSelect: () => { void edit.deleteRows(selRows(r)) } },
    ]
  }
  const cellMenu = ({ rect: r, focus: f }: { rect: Rect; focus: Pos }): MenuItem[] => [
    { kind: 'item', label: 'Open value', shortcut: 'Space', onSelect: () => openCell(f.row, f.col) },
    { kind: 'separator' },
    ...copyItems(r),
    ...editItems(r),
  ]

  // ---- sorting and filtering by column: on the server for a paged result, so the next page and the total follow it ----
  const paged = model.mode === 'paged'
  const serverSort = paged ? sortOfOrderBy(typeId, model.view.orderBy, model.columns) : null
  const filters = model.view.filters ?? []
  const sortColumn = (srcIndex: number) => {
    const name = model.columns[srcIndex]?.name
    if (name === undefined || editing && !paged) return
    if (paged) {
      if (dirty) { toast(pageBlock ?? ''); return }
      const next = nextSort(serverSort?.col === srcIndex ? serverSort.dir : null)
      rerun(model, { view: { ...model.view, orderBy: next ? orderByOf(typeId, name, next) : '' } })
    } else setSort(sort?.col !== srcIndex ? { col: srcIndex, dir: 'asc' } : sort.dir === 'asc' ? { col: srcIndex, dir: 'desc' } : null)
  }
  const applyFilter = async (srcIndex: number, picked: readonly Picked[]) => {
    const column = model.columns[srcIndex]
    if (!column) return
    setFilterBox(null)
    const rest = (model.view.filters ?? []).filter((f) => f.column !== column.name)
    let next: ColumnFilter | null
    try {
      next = filterClause(typeId, column, picked)
      // A table's filter is written by the core (it knows the column types and escapes values for the server); other statements are quoted here.
      if (next && ctx.table && ctx.connectionId) {
        const where = await getApi().work.buildTableWhere({ connectionId: ctx.connectionId, ...(ctx.table.catalog ? { database: ctx.table.catalog } : {}), schema: ctx.table.schema, table: ctx.table.name, filters: [{ column: column.name, values: picked.filter((v): v is Exclude<Picked, null> => v !== null), includeNull: picked.includes(null) }] })
        next = { ...next, sql: where }
      }
    } catch (e) { toast(e instanceof Error ? e.message : 'Could not build the filter', 'danger'); return }
    rerun(model, { view: { ...model.view, filters: next ? [...rest, next] : rest } })
  }

  const headerMenu = (c: number, x: number, y: number) => {
    const s = srcCol(c)
    const name = model.columns[s]?.name ?? 'column'
    const pinned = layout.pinned.has(s)
    const dir = paged ? (serverSort?.col === s ? serverSort.dir : null) : (sort?.col === s ? sort.dir : null)
    const setDir = (d: 'asc' | 'desc' | null) => {
      if (paged) { if (dirty) { toast(pageBlock ?? ''); return } rerun(model, { view: { ...model.view, orderBy: d ? orderByOf(typeId, name, d) : '' } }) } else setSort(d ? { col: s, dir: d } : null)
    }
    setMenu({ x, y, label: `Column ${name}`, items: [
      { kind: 'item', label: 'Filter by values…', disabled: dirty ? (pageBlock ?? undefined) : !ctx.connectionId ? 'Needs a connection.' : undefined, onSelect: () => setFilterBox({ col: s, x, y }) },
      { kind: 'item', label: paged ? 'Sort ascending' : 'Sort the loaded rows ascending', checked: dir === 'asc', onSelect: () => setDir('asc') },
      { kind: 'item', label: paged ? 'Sort descending' : 'Sort the loaded rows descending', checked: dir === 'desc', onSelect: () => setDir('desc') },
      { kind: 'item', label: 'Clear the sort', disabled: dir === null ? 'This column is not sorted.' : undefined, onSelect: () => setDir(null) },
      { kind: 'separator' },
      { kind: 'item', label: pinned ? 'Unpin column' : 'Pin column', onSelect: () => setLayout((l) => togglePinned(l, s)) },
      { kind: 'item', label: 'Hide column', onSelect: () => setLayout((l) => toggleHidden(l, s)) },
      { kind: 'item', label: 'Move left', onSelect: () => setLayout((l) => moveColumn(l, s, -1)) },
      { kind: 'item', label: 'Move right', onSelect: () => setLayout((l) => moveColumn(l, s, 1)) },
    ] })
  }

  // ---- menus of the toolbar ----
  const sqlNow = composeView(model.baseSql, model.view)
  const copyRect = (): Rect => rect ?? { r0: 0, r1: Math.min(model.rowCount, 1000) - 1, c0: 0, c1: gridColumns.length - 1 }
  const moreItems = (): MenuItem[] => [
    ...model.columns.map((c, i): MenuItem => ({ kind: 'item', label: `Column ${c.name}`, checked: !layout.hidden.has(i), onSelect: () => setLayout((l) => toggleHidden(l, i)) })),
    { kind: 'item', label: 'Show all columns', disabled: layout.hidden.size === 0 ? 'No column is hidden.' : undefined, onSelect: () => setLayout(showAll) },
    { kind: 'item', label: 'Reset column order and pins', disabled: identity ? 'Columns are in their original order.' : undefined, onSelect: () => setLayout(identityLayout(model.columns.length)) },
    { kind: 'separator' },
    { kind: 'item', label: 'Filter the loaded rows…', disabled: editing ? 'Finish editing to filter.' : undefined, onSelect: () => openDialog({ kind: 'prompt', title: 'Filter the loaded rows', label: 'Keep rows with a cell containing', initial: filter, action: 'Filter', optional: true, onSubmit: (v) => { setFilter(v.trim()); return null } }) },
    ...(paged ? [] : [{ kind: 'item' as const, label: 'Clear the local sort', disabled: sort === null ? 'The loaded rows are not sorted.' : undefined, onSelect: () => setSort(null) }]),
    { kind: 'separator' },
    ...copyItems(copyRect()).map((i): MenuItem => i),
    { kind: 'separator' },
    { kind: 'item', label: detail ? 'Hide the row detail' : 'Show the row detail', onSelect: () => setDetail(!detail) },
    { kind: 'item', label: asTable ? 'View as grid' : 'View as table', onSelect: () => setAsTable(!asTable) },
  ]

  const exportOff = !ctx.connectionId ? 'Needs a connection.' : undefined
  const exportWith = (format: ExportFormatId, scope: 'all' | 'page' | 'selection') => {
    if (!ctx.connectionId) return
    const typeFor = typeId
    const plainTable = ctx.table !== undefined && model.view.where === '' && (model.view.filters?.length ?? 0) === 0 && model.view.orderBy === ''
    const target = ctx.table ? `table ${ctx.table.name}` : 'query result'
    const where = { ...(ctx.table?.catalog ?? ctx.catalog ? { catalog: ctx.table?.catalog ?? ctx.catalog } : {}), ...(ctx.table?.schema ?? ctx.schema ? { schema: ctx.table?.schema ?? ctx.schema } : {}) }
    if (scope === 'all') {
      exportResult({ connectionId: ctx.connectionId, ...where, sql: sqlNow, label: target, format, ...(plainTable && ctx.table ? { table: { schema: ctx.table.schema, name: ctx.table.name, kind: 'table' as const } } : {}) })
      return
    }
    const from = scope === 'page' ? model.offset : model.offset + (rect ? Math.min(...selRows(rect)) : 0)
    const size = scope === 'page' ? Math.max(1, model.rowCount) : rect ? selRows(rect).length : 1
    const sql = rowWindowSql(typeFor, sqlNow, from, size)
    if (!sql) { toast('This database type cannot export a page or a selection from here. Export all rows instead.'); return }
    exportResult({ connectionId: ctx.connectionId, ...where, sql, label: `${target} (${scope === 'page' ? `page ${model.page}` : 'selection'})`, format })
  }
  const exportItems = (): MenuItem[] => {
    const hasSel = rect !== null && order === null
    const group = (title: string, scope: 'all' | 'page' | 'selection', off?: string): MenuItem[] => EXPORT_FORMATS.map((f): MenuItem => ({ kind: 'item', label: `${title} as ${f.label}`, disabled: off, onSelect: () => exportWith(f.id, scope) }))
    const windowOff = paged ? undefined : 'Pages exist for table data and paged results.'
    return [
      ...group('All rows', 'all'), { kind: 'separator' },
      ...group('This page', 'page', dirty ? (pageBlock ?? undefined) : windowOff), { kind: 'separator' },
      ...group('Selected rows', 'selection', hasSel ? undefined : 'Select cells in the grid first.'),
    ]
  }

  const bumped = version + (edit?.version ?? 0)
  const serverSortGrid = serverSort ? (identity ? serverSort : (() => { const at = visible.indexOf(serverSort.col); return at < 0 ? null : { col: at, dir: serverSort.dir } })()) : null
  const gridSort = paged ? serverSortGrid : (sort && identity ? sort : null)
  const filteredCols = new Set(filters.flatMap((f) => { const i = gridColumns.findIndex((c) => c.name === f.column); return i < 0 ? [] : [i] }))
  const focusSrc = focus ? srcRow(focus.row) : undefined
  const pinned = pinnedCount(layout)
  const durationText = st.status === 'done' ? formatDuration(st.durationMs) : `${formatDuration(elapsed)} so far`

  return (
    <>
      <ResultToolbar
        model={model} blocked={pageBlock} defaultSize={defaultSize}
        onPage={goPage} onLast={() => { void goLast() }} onSize={(n) => rerun(model, { pageSize: n })}
        onSetDefault={(n) => { void getApi().updateSettings({ defaultPageSize: n }).then((s) => { useUi.getState().setSettings(s); toast(`New tables open with ${n.toLocaleString('en-US')} rows a page.`) }, (e: unknown) => toast(e instanceof Error ? e.message : 'Could not save the setting', 'danger')) }}
        onRefresh={() => rerun(model, { fresh: true })} refreshOff={dirty || !model.finished}
        edit={{ available: editable && (ready || editing), unavailable: readOnly ? 'This connection is read-only: writes are blocked.' : !editable ? 'This result does not come from a single table.' : undefined, busy: edit?.busy === true, pending: edit?.staged.length ?? 0, canDelete: rect !== null, onAdd: addRow, onDelete: deleteSelected, onRevert: closeEdit, onPreview: () => setPreviewing(true), onSubmit: () => setPreviewing(true) }}
        chartOff={!ctx.connectionId} onChart={() => { if (ctx.connectionId) chartFromResult({ connectionId: ctx.connectionId, ...(ctx.catalog ? { catalog: ctx.catalog } : {}), ...(ctx.schema ? { schema: ctx.schema } : {}), sql: sqlNow }) }}
        exportOff={exportOff} exportItems={exportItems} moreItems={moreItems}
      />
      {ctx.table && <ViewBars view={model.view} busy={dirty} onApply={(view) => rerun(model, { view })} />}
      <div className="rbar rsearch" role="search" aria-label="Search the result">
        <input className="input" type="search" aria-label="Search result data" placeholder="Search result data" value={search.text}
          onChange={(e) => setSearch({ text: e.target.value, at: 0 })}
          onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); goHit(search.at + (e.shiftKey ? -1 : search.text === '' ? 0 : search.at === 0 && !jump ? 0 : 1)) } else if (e.key === 'Escape') setSearch({ text: '', at: 0 }) }} />
        {search.text.trim() !== '' && <span className="muted" role="status" data-testid="find-count">{hits.length === 0 ? 'No match' : `${search.at + 1} of ${hits.length}${hits.length >= 5000 ? '+' : ''}`}</span>}
        <button className="btn ghost icon" aria-label="Previous match" disabled={hits.length === 0} onClick={() => goHit(search.at - 1)}><ChevronUp size={14} aria-hidden /></button>
        <button className="btn ghost icon" aria-label="Next match" disabled={hits.length === 0} onClick={() => goHit(search.at + 1)}><ChevronDown size={14} aria-hidden /></button>
        <button className="btn ghost icon" aria-label="Clear the search" disabled={search.text === ''} onClick={() => setSearch({ text: '', at: 0 })}><X size={14} aria-hidden /></button>
        <span className="rsearch-chips">
          {filters.map((f) => <span key={f.column} className="chip" data-testid="filter-chip">{f.label}<button type="button" className="btn ghost icon" aria-label={`Remove the filter on ${f.column}`} disabled={dirty} onClick={() => rerun(model, { view: { ...model.view, filters: filters.filter((x) => x !== f) } })}><X size={12} aria-hidden /></button></span>)}
          {filter.trim() !== '' && <span className="chip" data-testid="local-filter">Loaded rows with “{filter.trim()}”<button type="button" className="btn ghost icon" aria-label="Remove the loaded-rows filter" onClick={() => setFilter('')}><X size={12} aria-hidden /></button></span>}
          {sort !== null && !paged && <span className="chip" data-testid="local-sort">Loaded rows sorted by {model.columns[sort.col]?.name} {sort.dir}<button type="button" className="btn ghost icon" aria-label="Remove the local sort" onClick={() => setSort(null)}><X size={12} aria-hidden /></button></span>}
        </span>
      </div>
      {edit && <EditBar model={model} edit={edit} sessionId={useConsoles.getState().byTab[ctx.tabId]?.session?.sessionId ?? null} onClose={closeEdit} onReload={() => rerun(model, { fresh: true })} />}
      <div className="result-main">
        {!asTable && (
          <DataGrid
            label={label} columns={gridColumns} rowCount={shown} rowOffset={order ? 0 : model.offset} version={bumped} sort={gridSort}
            pinned={pinned}
            onSortColumn={(c) => sortColumn(srcCol(c))}
            onFilterColumn={(c, x, y) => { if (dirty) toast(pageBlock ?? ''); else setFilterBox({ col: srcCol(c), x, y }) }}
            filtered={filteredCols}
            getRow={getRow}
            ensureRange={(f, c) => { if (!order) model.ensureRange(f, c) }}
            isEdited={(r, c) => { const s = srcRow(r); return s !== undefined && model.isEdited(s, srcCol(c)) }}
            rowTone={(r) => { const s = srcRow(r); return s === undefined ? undefined : model.tone(s) }}
            onEditCell={order || !editable ? undefined : (r, c, text) => {
              const col = model.columns[srcCol(c)]
              if (col) withEdit((e) => { void e.setCell(r, srcCol(c), { kind: 'value', cell: inputToCell(col, text) }) })
            }}
            onOpenCell={(r, c) => openCell(r, c)}
            onSelect={(rc, f) => { setRect(rc); setFocus(f) }}
            contextItems={cellMenu}
            onHeaderMenu={headerMenu}
            jumpTo={jump}
          />
        )}
        {asTable && <FallbackTable model={model} version={version} shown={identity ? model.columns.map((_, i) => i) : visible} />}
        {viewer && <CellViewerPanel model={model} row={viewer.row} col={viewer.col} cell={viewer.cell} onClose={() => setViewer(null)} />}
        {detail && !viewer && <RowDetail columns={model.columns} row={focusSrc === undefined ? undefined : model.displayRow(focusSrc)} rowNumber={focusSrc === undefined ? null : model.offset + focusSrc + 1} onOpen={(c) => { if (focusSrc !== undefined) { const cell = model.displayRow(focusSrc)?.[c]; if (cell) setViewer({ row: focusSrc, col: c, cell }) } }} onClose={() => setDetail(false)} />}
      </div>
      {model.loadError && <div className="banner danger" role="alert">{model.loadError}</div>}
      <div className="rfoot" role="status" aria-label="Run status">
        <span><strong>Result</strong> {st.status === 'done' ? 'success' : st.status}</span>
        <span><strong>Time consumed</strong> {durationText}</span>
        <span><strong>Rows</strong> <span data-testid="row-count">{countText}</span></span>
        {!paged && model.count.kind === 'running' && <span>Counting…</span>}
        <span style={{ flex: 1 }} />
        {!model.finished && <button className="btn ghost" onClick={() => void model.cancel()}><Square size={12} aria-hidden /> Stop</button>}
      </div>
      {menu && <ContextMenu x={menu.x} y={menu.y} label={menu.label} items={menu.items} onClose={() => setMenu(null)} />}
      {filterBox && filterRequest && model.columns[filterBox.col] && (
        <ColumnFilterPopover column={model.columns[filterBox.col]?.name ?? ''} request={filterRequest} initial={filters.find((f) => f.column === model.columns[filterBox.col]?.name)?.picked ?? []} x={filterBox.x} y={filterBox.y} onApply={(p) => { void applyFilter(filterBox.col, p) }} onClose={() => setFilterBox(null)} />
      )}
      {previewing && edit && <PreviewDialog edit={edit} onClose={() => setPreviewing(false)} />}
    </>
  )
}

/** Screen-reader friendly view of the first rows (the canvas grid has no DOM cells). */
function FallbackTable({ model, version, shown }: { model: ResultModel; version: number; shown: readonly number[] }) {
  useEffect(() => { model.ensureRange(0, 100) }, [model])
  const rows = Array.from({ length: Math.min(model.rowCount, 100) }, (_, i) => model.getRow(i))
  return (
    <div className="rbody" data-v={version}>
      <table className="fallback" aria-label="Result rows">
        <caption className="sr-only">First {rows.length} rows</caption>
        <thead><tr>{shown.map((c) => <th key={c} scope="col">{model.columns[c]?.name}</th>)}</tr></thead>
        <tbody>{rows.map((r, i) => <tr key={i}>{shown.map((j) => <td key={j}>{r?.[j] ? cellText(r[j]) : ''}</td>)}</tr>)}</tbody>
      </table>
    </div>
  )
}
