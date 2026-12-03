// DDL, transfer and task calls (contract 3.10, 3.12, 3.13). Request and plan shapes are the generated
// types of the core; only the task is mapped, because its `result` is free-form JSON.
import type * as ddl from '../bindings/github.com/codecollab-co/dbview/core/ddl/models'
import type * as tr from '../bindings/github.com/codecollab-co/dbview/core/transfer/models'
import type * as wire from '../bindings/github.com/codecollab-co/dbview/internal/app/api/models'
import type { Transport } from './core'
import { toCoreError } from './core'
import { CoreError } from './types'

export type { ddl, tr }

export type TaskState = 'queued' | 'running' | 'paused' | 'succeeded' | 'failed' | 'cancelled'
export type TaskKind = 'export' | 'import' | 'run-file' | 'testdata'
export type TaskProgress = { readonly rows: number; readonly bytes: number; readonly totalRows?: number; readonly totalBytes?: number; readonly percent?: number }
export type TaskArtifact = { readonly kind: 'output' | 'rejects'; readonly path: string }
export type Task = {
  readonly id: string
  readonly kind: TaskKind
  readonly title: string
  readonly connectionId?: string
  readonly state: TaskState
  readonly progress: TaskProgress
  readonly error?: { readonly code: string; readonly message: string; readonly hint?: string }
  readonly artifacts: readonly TaskArtifact[]
  /** ExportResult, ImportResult or RunFileResult once the task ended; read it with the guards in features/tasks/model.ts. */
  readonly result?: unknown
  readonly createdAt: string
  readonly startedAt?: string
  readonly finishedAt?: string
  readonly resumable: boolean
}
export type TaskLogLine = { readonly seq: number; readonly at: string; readonly level: 'info' | 'warn' | 'error'; readonly line: string }
export type QuitAction = 'wait' | 'pause' | 'cancel'

type WireTask = {
  id: string; kind: string; title: string; connectionId?: string; state: TaskState
  progress: { rows: number; bytes: number; totalRows?: number | null; totalBytes?: number | null; percent?: number | null }
  error?: { code: string; message: string; hint?: string } | null; artifacts?: TaskArtifact[] | null; result?: unknown
  createdAt: string; startedAt?: string | null; finishedAt?: string | null; resumable: boolean
}

export function toProgress(p: WireTask['progress']): TaskProgress {
  return { rows: p.rows, bytes: p.bytes, ...(p.totalRows ? { totalRows: p.totalRows } : {}), ...(p.totalBytes ? { totalBytes: p.totalBytes } : {}), ...(p.percent != null ? { percent: p.percent } : {}) }
}

export function toTask(w: WireTask): Task {
  return {
    id: w.id, kind: w.kind as TaskKind, title: w.title, ...(w.connectionId ? { connectionId: w.connectionId } : {}), state: w.state, progress: toProgress(w.progress),
    ...(w.error ? { error: w.error } : {}), artifacts: w.artifacts ?? [], ...(w.result !== undefined && w.result !== null ? { result: w.result } : {}),
    createdAt: w.createdAt, ...(w.startedAt ? { startedAt: w.startedAt } : {}), ...(w.finishedAt ? { finishedAt: w.finishedAt } : {}), resumable: w.resumable,
  }
}

export type DdlTarget = { readonly connectionId: string; readonly database?: string; readonly schema?: string }
export type Applied = { readonly result: ddl.Applied; readonly error?: CoreError }

export type DataApi = {
  readonly ddlTypes: (connectionId: string, database?: string) => Promise<readonly ddl.TypeOption[]>
  readonly ddlTable: (t: DdlTarget & { readonly name: string }) => Promise<ddl.Table>
  readonly ddlObjects: (t: DdlTarget & { readonly kind: string }) => Promise<readonly ddl.ObjectInfo[]>
  readonly ddlDefinition: (t: DdlTarget & { readonly kind: string; readonly name: string; readonly arguments?: string; readonly onTable?: string }) => Promise<ddl.Definition>
  readonly ddlPlan: (connectionId: string, spec: ddl.Spec) => Promise<ddl.Plan>
  /** `signal` cancels the call: the core stops at the statement it is running and a transaction is rolled back. */
  readonly ddlApply: (connectionId: string, spec: ddl.Spec, fingerprint: string, approved: boolean, signal?: AbortSignal) => Promise<Applied>
  readonly startExport: (req: wire.ExportRequest) => Promise<Task>
  readonly startImport: (req: wire.ImportRequest) => Promise<Task>
  readonly startRunFile: (req: wire.RunFileRequest) => Promise<Task>
  readonly previewImport: (req: wire.PreviewImportRequest) => Promise<tr.Preview>
  readonly listTasks: (limit?: number) => Promise<readonly Task[]>
  readonly activeTasks: () => Promise<readonly Task[]>
  readonly getTask: (id: string) => Promise<Task>
  readonly taskLog: (id: string, after?: number) => Promise<readonly TaskLogLine[]>
  readonly cancelTask: (id: string) => Promise<Task>
  readonly pauseTask: (id: string) => Promise<Task>
  readonly resumeTask: (id: string) => Promise<Task>
  readonly deleteTask: (id: string) => Promise<void>
  readonly quitTasks: (action: QuitAction) => Promise<void>
}

export function createDataApi(t: Transport): DataApi {
  const call = <T>(method: string, req: object): Promise<T> => t.call(method, req) as Promise<T>
  const task = async (method: string, req: object): Promise<Task> => toTask(await call<WireTask>(method, req))
  return {
    ddlTypes: async (connectionId, database) => (await call<{ items: ddl.TypeOption[] }>('DDLService.ListTypes', { connectionId, ...(database ? { database } : {}) })).items,
    ddlTable: (r) => call('DDLService.GetTable', r),
    ddlObjects: async (r) => (await call<{ items: ddl.ObjectInfo[] }>('DDLService.ListObjects', r)).items,
    ddlDefinition: (r) => call('DDLService.GetDefinition', r),
    ddlPlan: (connectionId, spec) => call('DDLService.Plan', { connectionId, spec }),
    ddlApply: async (connectionId, spec, fingerprint, approved, signal) => {
      const r = (await t.call('DDLService.Apply', { connectionId, spec, fingerprint, ...(approved ? { approved } : {}) }, signal)) as { result: ddl.Applied; error?: { code: string; message: string; detail?: string; hint?: string } | null }
      return { result: r.result, ...(r.error ? { error: toCoreError(r.error) } : {}) }
    },
    startExport: (req) => task('TransferService.StartExport', req),
    startImport: (req) => task('TransferService.StartImport', req),
    startRunFile: (req) => task('TransferService.StartRunFile', req),
    previewImport: (req) => call('TransferService.PreviewImport', req),
    listTasks: async (limit = 100) => (await call<{ items: WireTask[] }>('TaskService.List', { limit })).items.map(toTask),
    activeTasks: async () => (await call<{ items: WireTask[] }>('TaskService.Active', {})).items.map(toTask),
    getTask: (id) => task('TaskService.Get', { id }),
    taskLog: async (id, after) => (await call<{ items: TaskLogLine[] }>('TaskService.Log', { id, ...(after ? { after } : {}), limit: 200 })).items,
    cancelTask: (id) => task('TaskService.Cancel', { id }),
    pauseTask: (id) => task('TaskService.Pause', { id }),
    resumeTask: (id) => task('TaskService.Resume', { id }),
    deleteTask: async (id) => { await call('TaskService.Delete', { id }) },
    quitTasks: async (action) => { await call('TaskService.Quit', { action }) },
  }
}

const unsupported = (): Promise<never> => Promise.reject(new CoreError({ code: 'NOT_SUPPORTED', message: 'This needs the real core.', hint: 'The in-memory test core has no schema changes, imports or tasks.' }))
/** The fake core has no DDL, transfer or tasks: every call says so instead of pretending. */
export const noDataApi: DataApi = {
  ddlTypes: unsupported, ddlTable: unsupported, ddlObjects: unsupported, ddlDefinition: unsupported, ddlPlan: unsupported, ddlApply: unsupported,
  startExport: unsupported, startImport: unsupported, startRunFile: unsupported, previewImport: unsupported,
  listTasks: () => Promise.resolve([]), activeTasks: () => Promise.resolve([]), getTask: unsupported, taskLog: () => Promise.resolve([]),
  cancelTask: unsupported, pauseTask: unsupported, resumeTask: unsupported, deleteTask: unsupported, quitTasks: () => Promise.resolve(),
}
