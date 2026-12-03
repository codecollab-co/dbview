// The edit session of one result: what is staged (kept here, the single source of truth), mirrored to the core's
// DataEditService. Every change goes through `run`, so calls to the core never overlap.
import { errorMessage, isCoreError, type ColumnInfo, type ExecutionId, type Row } from '../../api/types'
import type { CommitOutcome, EditChange, EditInfo, EditPreview, WorkApi } from '../../api/work'
import {
  addInsert, deleteRows, diffChanges, insertCount, setCell, setInsertCell, toChange, type NewValue, type Staged,
} from './editLogic'

export type EditPhase =
  | { readonly kind: 'opening' }
  /** Editing is not possible at all (read-only connection, no source table, view, unsupported database). */
  | { readonly kind: 'blocked'; readonly reason: string; readonly hint: string }
  | { readonly kind: 'ready' }

export type EditHost = {
  readonly executionId: ExecutionId
  readonly columns: () => readonly ColumnInfo[]
  /** The row as the core sent it, by absolute row number. */
  readonly rawRow: (abs: number) => Row | undefined
  /** Rows of the result that are loaded (pending inserts come after them). */
  readonly baseCount: () => number
  /** Called after a successful commit, so the result is read again. */
  readonly committed: () => void
}

export class EditModel {
  phase: EditPhase = { kind: 'opening' }
  info: EditInfo | null = null
  staged: readonly Staged[] = []
  undoStack: readonly (readonly Staged[])[] = []
  redoStack: readonly (readonly Staged[])[] = []
  busy = false
  error: string | null = null
  /** What the last failed commit said about each change (change number to message). */
  failed: ReadonlyMap<number, string> = new Map()
  private server: readonly EditChange[] = []
  private queue: Promise<unknown> = Promise.resolve()
  private readonly listeners = new Set<() => void>()
  version = 0

  constructor(private readonly work: WorkApi, private readonly host: EditHost) {}

  subscribe = (fn: () => void): (() => void) => { this.listeners.add(fn); return () => { this.listeners.delete(fn) } }
  private bump(): void { this.version++; this.listeners.forEach((l) => l()) }

  get ready(): boolean { return this.phase.kind === 'ready' }
  get canUpdate(): boolean { return this.info !== null && this.info.keyColumns.length > 0 }
  get dirty(): boolean { return this.staged.length > 0 }
  get inserts(): number { return insertCount(this.staged) }

  async open(connectionName: string): Promise<void> {
    try {
      const info = await this.work.openEdit({ executionId: this.host.executionId })
      this.info = info
      if (info.mode === 'read-only') {
        await this.work.discardEdit(info.id).catch(() => undefined)
        this.phase = { kind: 'blocked', reason: `${connectionName || 'This connection'} is read-only, so rows cannot be changed.`, hint: 'Change the connection to “Ask before writing” or “Full access” in its settings, then open the table again.' }
      } else this.phase = { kind: 'ready' }
    } catch (e) {
      this.phase = { kind: 'blocked', reason: errorMessage(e), hint: isCoreError(e) ? (e.hint ?? '') : '' }
    }
    this.bump()
  }

  /** Runs one change of the staged list: `next` computes the new list from the current one; the core is brought in line, and on failure the old list is restored. */
  private run(label: string, next: (cur: readonly Staged[]) => readonly Staged[] | null, opts: { history?: boolean } = {}): Promise<void> {
    const job = this.queue.then(async () => {
      if (!this.info || !this.ready) return
      const before = this.staged
      const after = next(before)
      if (after === null || after === before) return
      this.busy = true; this.error = null; this.bump()
      try {
        await this.sync(after)
        if (opts.history !== false) { this.undoStack = [...this.undoStack.slice(-99), before]; this.redoStack = [] }
      } catch (e) {
        this.error = `${label}: ${errorMessage(e)}`
        await this.sync(before).catch(() => undefined)
      } finally { this.busy = false; this.failed = new Map(); this.bump() }
    })
    this.queue = job.catch(() => undefined)
    return job
  }

  private async sync(next: readonly Staged[]): Promise<void> {
    const id = this.info?.id ?? ''
    const want: EditChange[] = []
    for (const s of next) {
      const r = toChange(s, { columns: this.host.columns(), keyColumns: this.info?.keyColumns ?? [], rawRow: this.host.rawRow })
      if ('problem' in r) throw new Error(r.problem)
      want.push(r.change)
    }
    const d = diffChanges(this.server, want)
    let info = this.info
    for (let i = this.server.length - 1; i >= d.keep; i--) info = await this.work.unstage(id, i)
    if (d.stage.length > 0) info = await this.work.stage(id, d.stage)
    if (info) { this.info = info; this.server = info.changes }
    this.staged = next
  }

  setCell(row: number, col: number, value: NewValue): Promise<void> {
    return this.run('Could not stage the change', (cur) => (row >= this.host.baseCount() ? setInsertCell(cur, row - this.host.baseCount(), col, value) : setCell(cur, row, col, value, this.host.rawRow(row)?.[col])))
  }
  addRow(values: ReadonlyMap<number, NewValue> = new Map()): Promise<void> { return this.run('Could not add a row', (cur) => addInsert(cur, values)) }
  deleteRows(rows: readonly number[]): Promise<void> { return this.run('Could not delete', (cur) => deleteRows(cur, rows, this.host.baseCount())) }
  /** Copies loaded rows into new pending rows, leaving out the columns the table fills itself. */
  duplicateRows(rows: readonly number[]): Promise<void> {
    const skip = new Set((this.info?.table.columns ?? []).filter((c) => c.identity || c.generated || c.always).map((c) => c.name))
    return this.run('Could not duplicate', (cur) => rows.reduce((acc, r) => {
      const raw = this.host.rawRow(r)
      if (!raw) return acc
      const values = new Map<number, NewValue>()
      this.host.columns().forEach((c, i) => { const cell = raw[i]; if (cell && !skip.has(c.sourceName || c.name)) values.set(i, { kind: 'value', cell }) })
      return addInsert(acc, values)
    }, cur))
  }
  /** Undoes the last step (or all of them with `all`). */
  undo(): Promise<void> {
    return this.run('Could not undo', () => {
      const prev = this.undoStack.at(-1)
      if (!prev) return null
      this.redoStack = [...this.redoStack, this.staged]; this.undoStack = this.undoStack.slice(0, -1)
      return prev
    }, { history: false })
  }
  redo(): Promise<void> {
    return this.run('Could not redo', () => {
      const nxt = this.redoStack.at(-1)
      if (!nxt) return null
      this.undoStack = [...this.undoStack, this.staged]; this.redoStack = this.redoStack.slice(0, -1)
      return nxt
    }, { history: false })
  }
  removeAt(index: number): Promise<void> { return this.run('Could not remove the change', (cur) => cur.filter((_, i) => i !== index)) }
  /** Drops the changes the last commit refused (by change number). */
  dropFailed(): Promise<void> { return this.run('Could not remove the changes', (cur) => cur.filter((_, i) => !this.failed.has(i))) }

  async setKey(columns: readonly string[], acceptRisk: boolean): Promise<void> {
    if (!this.info) return
    try {
      this.info = await this.work.setEditKey(this.info.id, columns, acceptRisk)
      // The core drops updates and deletes (typed for the old key) and keeps pending new rows: so do we.
      this.server = this.info.changes
      this.staged = this.staged.filter((s) => s.kind === 'insert'); this.undoStack = []; this.redoStack = []; this.error = null
    } catch (e) { this.error = errorMessage(e) }
    this.bump()
  }

  preview(): Promise<EditPreview> { return this.queue.then(() => this.work.previewEdit(this.info?.id ?? '')) }

  /** Writes everything in one transaction. On success the result is read again; otherwise `failed` says which changes the core refused. */
  async commit(confirm: boolean): Promise<CommitOutcome> {
    await this.queue
    this.busy = true; this.bump()
    try {
      const out = await this.work.commitEdit(this.info?.id ?? '', confirm)
      if (out.committed) {
        this.staged = []; this.server = []; this.undoStack = []; this.redoStack = []; this.failed = new Map(); this.error = null
        this.host.committed()
      } else {
        this.failed = new Map(out.rows.filter((r) => r.status === 'failed' || r.status === 'missing' || r.status === 'ambiguous').map((r) => [r.change, r.error?.message ?? (r.status === 'missing' ? 'The row is gone or changed by someone else.' : r.status === 'ambiguous' ? 'More than one row matches.' : 'Failed.')]))
        this.error = out.error?.message ?? 'Nothing was written: the first change that failed rolled everything back.'
      }
      return out
    } finally { this.busy = false; this.bump() }
  }

  async discard(): Promise<void> {
    await this.queue
    if (this.info) await this.work.discardEdit(this.info.id).catch(() => undefined)
    this.staged = []; this.server = []; this.undoStack = []; this.redoStack = []
    this.bump()
  }
}
