// One result of one statement: columns, state, a bounded row cache and the edit overlay.
// Lives outside React state so a 1M-row result never re-renders per row; React reads it
// through useSyncExternalStore (see useResult).
import {
  CoreError, ErrorCode, errorMessage,
  type Api, type ColumnInfo, type QueryEvent, type ExecuteMode, type ExecutionId, type ExecutionInfo, type ExecutionState, type Row,
} from '../../api/types'
import type { CountMode, CountResult } from '../../api/work'
import { NO_VIEW, type ViewSpec } from '../../lib/sqlView'
import { EditModel } from './editModel'
import { isCellEdited, rowTone, shownRow, type RowTone } from './editLogic'

export const CACHE_PAGE = 500
export const MAX_CACHED_PAGES = 40

/** The total of a result: not asked yet, being counted, known (exact, an estimate or "at least"), or failed. */
export type CountState =
  | { readonly kind: 'none' }
  | { readonly kind: 'running'; readonly id: string }
  | { readonly kind: 'done'; readonly result: CountResult }
  | { readonly kind: 'failed'; readonly message: string }

export class ResultModel {
  readonly id: ExecutionId
  info: ExecutionInfo | null = null
  columns: readonly ColumnInfo[] = []
  state: ExecutionState = { status: 'queued' }
  /** Highest row count known so far (streamed) or rows on the current page (paged). */
  known = 0
  hasMore = false
  /** Paged mode: 1-based current page. */
  page = 1
  loadError: string | null = null
  edit: EditModel | null = null
  count: CountState = { kind: 'none' }
  /** The statement as the user wrote it, and the WHERE and ORDER BY of the result toolbar that were added to it. */
  baseSql = ''
  view: ViewSpec = NO_VIEW
  version = 0

  private readonly cache = new Map<number, readonly Row[]>() // cache page index -> rows (streamed) or page rows (paged: key 0)
  private readonly inflight = new Set<number>()
  private readonly partial = new Set<number>()
  private readonly listeners = new Set<() => void>()
  private lastWanted = 0

  private readonly api: Api
  constructor(api: Api, id: ExecutionId) { this.api = api; this.id = id }

  /** Events can arrive before Execute returns the info; the caller says which mode it asked for. */
  assumedMode: ExecuteMode = 'streamed'
  get mode(): ExecuteMode { return this.info?.mode ?? this.assumedMode }
  get pageSize(): number { return this.info?.pageSize ?? CACHE_PAGE }
  /** Rows the grid shows: all known rows, or the current page. */
  get rowCount(): number { return this.known }
  /** Absolute index of the first shown row (paged mode shows one page). */
  get offset(): number { return this.mode === 'paged' ? (this.page - 1) * this.pageSize : 0 }
  get finished(): boolean { return this.state.status === 'done' || this.state.status === 'failed' || this.state.status === 'cancelled' }
  get hasRows(): boolean { return this.columns.length > 0 }

  subscribe = (fn: () => void): (() => void) => { this.listeners.add(fn); return () => { this.listeners.delete(fn) } }
  getVersion = (): number => this.version
  private bump(): void { this.version++; this.listeners.forEach((l) => l()) }

  apply(e: QueryEvent): void {
    switch (e.type) {
      case 'query.started': if (this.state.status === 'queued') this.state = { status: 'running' }; break
      case 'query.columns': this.columns = e.columns; break
      case 'query.rows': this.store(e.firstRow, e.rows, e.hasMore); break
      case 'query.progress': if (this.mode === 'streamed') this.known = Math.max(this.known, e.rowsBuffered); this.hasMore = e.hasMore; break
      case 'query.done':
        this.state = { status: 'done', rowCount: e.rowCount, rowsAffected: e.rowsAffected, durationMs: e.durationMs }
        if (this.mode === 'streamed') this.hasMore = e.hasMore
        if (e.rowCount !== null && this.mode === 'streamed') this.known = e.rowCount
        break
      case 'query.failed':
        this.state = e.error.code === ErrorCode.Cancelled ? { status: 'cancelled' } : { status: 'failed', error: e.error }
        break
    }
    this.bump()
  }

  private store(firstRow: number, rows: readonly Row[], hasMore: boolean): void {
    this.hasMore = hasMore
    if (this.mode === 'paged') {
      this.cache.set(0, rows)
      this.known = rows.length
      return
    }
    // A first page may start anywhere; split into aligned cache pages.
    for (let i = 0; i < rows.length;) {
      const abs = firstRow + i
      const pageIdx = Math.floor(abs / CACHE_PAGE)
      const inPage = abs - pageIdx * CACHE_PAGE
      const take = Math.min(rows.length - i, CACHE_PAGE - inPage)
      if (inPage === 0) {
        this.cache.set(pageIdx, rows.slice(i, i + take))
        // A short page that is not the end of the result is served but refetched when asked for.
        if (take < CACHE_PAGE && hasMore) this.partial.add(pageIdx)
        else this.partial.delete(pageIdx)
      }
      i += take
    }
    this.known = Math.max(this.known, firstRow + rows.length)
    this.evict()
  }

  private evict(): void {
    if (this.cache.size <= MAX_CACHED_PAGES) return
    const center = Math.floor(this.lastWanted / CACHE_PAGE)
    const far = [...this.cache.keys()].sort((a, b) => Math.abs(b - center) - Math.abs(a - center))
    for (const k of far.slice(0, this.cache.size - MAX_CACHED_PAGES)) { this.cache.delete(k); this.partial.delete(k) }
  }

  /** Row `i` of the rows as the core sent them. Undefined = not loaded yet. */
  getRow(i: number): Row | undefined {
    const abs = this.offset + i
    return this.mode === 'paged' ? this.cache.get(0)?.[i] : this.cache.get(Math.floor(abs / CACHE_PAGE))?.[abs % CACHE_PAGE]
  }

  // ---- what the grid shows while rows are being edited: pending values, rows marked for deletion, pending new rows ----
  private get staged() { return this.edit?.ready ? this.edit.staged : null }
  /** Rows the grid has: the loaded rows and the pending new rows. */
  get shownCount(): number { return this.known + (this.staged ? this.edit?.inserts ?? 0 : 0) }
  displayRow(i: number): Row | undefined { const st = this.staged; return st && st.length > 0 ? shownRow(st, this.columns, i, this.known, (r) => this.getRow(r)) : this.getRow(i) }
  isEdited(i: number, col: number): boolean { const st = this.staged; return st !== null && isCellEdited(st, i, col, this.known) }
  tone(i: number): RowTone | undefined { const st = this.staged; return st ? rowTone(st, i, this.known) : undefined }

  /** Asks for the cache pages that cover [from, from+count) (grid calls this on scroll). */
  ensureRange(from: number, count: number): void {
    if (this.mode === 'paged' || this.state.status === 'failed' || this.state.status === 'cancelled') return
    this.lastWanted = from
    const last = Math.floor((from + count - 1) / CACHE_PAGE)
    for (let p = Math.floor(from / CACHE_PAGE); p <= last; p++) {
      const start = p * CACHE_PAGE
      if ((this.cache.has(p) && !this.partial.has(p)) || this.inflight.has(p)) continue
      if (this.finished && this.state.status === 'done' && start >= this.known) continue
      this.inflight.add(p)
      this.api.fetchPage(this.id, start, CACHE_PAGE).then(
        (page) => { this.inflight.delete(p); this.store(page.firstRow, page.rows, page.hasMore); this.bump() },
        (e: unknown) => { this.inflight.delete(p); this.loadError = errorMessage(e); this.bump() },
      )
    }
  }

  private pageChain: Promise<void> = Promise.resolve()
  /** One page request at a time: the core answers SESSION_BUSY to a second GetPage while the first runs. */
  gotoPage(page: number): Promise<void> {
    if (page < 1) return Promise.resolve()
    this.pageChain = this.pageChain.then(() => this.loadPage(page))
    return this.pageChain
  }

  private async loadPage(page: number): Promise<void> {
    try {
      const p = await this.api.getPage(this.id, page)
      this.page = page
      this.loadError = null
      this.store(p.firstRow, p.rows, p.hasMore)
    } catch (e) {
      this.loadError = errorMessage(e)
    }
    this.bump()
  }

  async cancel(): Promise<void> { await this.api.cancel(this.id) }

  // ---- total number of rows ----
  /** The total when it is known without asking: the whole result is loaded. */
  get exactTotal(): number | null {
    if (this.mode === 'paged') return this.state.status === 'done' && !this.hasMore ? this.offset + this.known : null
    return this.state.status === 'done' && !this.hasMore ? this.known : null
  }
  private countSeq = 0
  /** Counts the rows on the core's own session, so paging is never held up. Stop it with cancelCount. */
  async countRows(mode: CountMode = 'auto', capRows?: number): Promise<void> {
    if (this.count.kind === 'running') return
    const id = `${this.id}-${++this.countSeq}`
    this.count = { kind: 'running', id }
    this.bump()
    try {
      const result = await this.api.work.countRows(this.id, { mode, countId: id, ...(capRows ? { capRows } : {}) })
      this.count = { kind: 'done', result }
    } catch (e) {
      this.count = e instanceof CoreError && e.code === ErrorCode.Cancelled ? { kind: 'none' } : { kind: 'failed', message: errorMessage(e) }
    }
    this.bump()
  }
  async cancelCount(): Promise<void> { if (this.count.kind === 'running') await this.api.work.cancelCount(this.count.id).catch(() => undefined) }
  /** Last page to jump to, when the total is known. */
  get lastPage(): number | null {
    if (this.count.kind === 'done') return this.count.result.lastPage
    const t = this.exactTotal
    return t === null ? null : Math.max(1, Math.ceil(t / this.pageSize))
  }

  // ---- editing (DataEditService; the staged list lives in EditModel) ----
  async startEdit(connectionName: string, onCommitted: () => void): Promise<void> {
    const m = new EditModel(this.api.work, { executionId: this.id, columns: () => this.columns, rawRow: (i) => this.getRow(i), baseCount: () => this.known, committed: onCommitted })
    this.edit = m
    m.subscribe(() => this.bump())
    this.bump()
    await m.open(connectionName)
  }
  async stopEdit(): Promise<void> {
    const m = this.edit
    this.edit = null
    this.bump()
    await m?.discard()
  }

  fail(e: unknown): void {
    this.state = { status: 'failed', error: e instanceof CoreError ? e : new CoreError({ code: ErrorCode.Internal, message: errorMessage(e) }) }
    this.bump()
  }
  // Best effort: the core also releases executions when the session closes.
  dispose(): void { void this.cancelCount(); void this.edit?.discard(); void this.api.closeExecution(this.id).catch(() => undefined) }
}
