// Runs SQL for console and table tabs and keeps their results.
import { create } from 'zustand'
import { ErrorCode, errorMessage, isCoreError, type ConnectionId, type CoreError, type ExecutionId, type QueryEvent, type SessionInfo } from '../api/types'
import type { CountResult, PlanResult } from '../api/work'
import { ResultModel } from '../features/results/resultModel'
import { hostKeyOf } from '../lib/hostKey'
import { isDangerous, splitStatements } from '../lib/sql'
import { NO_VIEW, type ViewSpec } from '../lib/sqlView'
import { getApi } from './api'
import { useConnections } from './connections'
import { useUi } from './ui'

export type RunState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'starting' }
  | { readonly kind: 'running' }

/** The plan of the last Explain of a console: shown as its own result tab. */
export type PlanState =
  | { readonly kind: 'running'; readonly sql: string; readonly analyze: boolean }
  | { readonly kind: 'done'; readonly sql: string; readonly result: PlanResult }
  | { readonly kind: 'failed'; readonly sql: string; readonly message: string; readonly hint: string }

export type ConsoleRun = {
  readonly run: RunState
  readonly session: SessionInfo | null
  readonly models: readonly ResultModel[]
  readonly pinned: readonly ExecutionId[]
  /** Names the user gave to result tabs. */
  readonly names: Readonly<Record<string, string>>
  /** Error of the call itself (blocked, no connection); statement errors live in each model. */
  readonly error: CoreError | { readonly message: string; readonly hint?: string; readonly code: string } | null
  readonly sql: string
  readonly plan: PlanState | null
}
export const EMPTY_RUN: ConsoleRun = { run: { kind: 'idle' }, session: null, models: [], pinned: [], names: {}, error: null, sql: '', plan: null }
const EMPTY = EMPTY_RUN

/** `replace` runs the statement in place of one result (a refresh, a page size change, a WHERE or ORDER BY); the others stay. */
export type RunOptions = {
  readonly approved?: boolean
  readonly mode?: 'streamed' | 'paged'
  readonly pageSize?: number
  readonly replace?: { readonly id: ExecutionId; readonly baseSql: string; readonly view: ViewSpec; /** A total counted for the same rows: still right, so the new result starts with it. */ readonly count?: CountResult }
}

type ConsolesState = {
  readonly byTab: Readonly<Record<string, ConsoleRun>>
  readonly run: (tabId: string, connectionId: ConnectionId | null, sql: string, opts?: RunOptions) => Promise<void>
  readonly stop: (tabId: string) => Promise<void>
  readonly explain: (tabId: string, connectionId: ConnectionId | null, sql: string, analyze: boolean) => Promise<void>
  readonly pin: (tabId: string, id: ExecutionId) => void
  readonly rename: (tabId: string, id: ExecutionId, name: string) => void
  /** Removes result tabs (the core frees their cursors). */
  readonly closeResults: (tabId: string, keep: (id: ExecutionId) => boolean) => void
  readonly ensureSession: (tabId: string, connectionId: ConnectionId) => Promise<SessionInfo>
  /** Moves the console's session to another database or schema (like USE). The session id stays; a running statement refuses it. */
  readonly setScope: (tabId: string, connectionId: ConnectionId, scope: { readonly catalog?: string; readonly schema?: string }) => Promise<void>
  readonly drop: (tabId: string) => Promise<void>
}

const models = new Map<ExecutionId, ResultModel>()
let askedMode: 'streamed' | 'paged' = 'streamed'
const modelFor = (id: ExecutionId): ResultModel => {
  let m = models.get(id)
  if (!m) { m = new ResultModel(getApi(), id); m.assumedMode = askedMode; models.set(id, m) }
  return m
}

/** Routes a query event to its result model (called by the event router at start-up). */
export const applyQueryEvent = (e: QueryEvent): void => { modelFor(e.executionId).apply(e) }

/** Tabs whose Stop was pressed before the core had the statement. */
const stopAsked = new Set<string>()

export const useConsoles = create<ConsolesState>((set, get) => {
  const patch = (tabId: string, p: Partial<ConsoleRun>) => set((s) => ({ byTab: { ...s.byTab, [tabId]: { ...(s.byTab[tabId] ?? EMPTY), ...p } } }))

  async function ensureSession(tabId: string, connectionId: ConnectionId, fresh: boolean): Promise<SessionInfo> {
    const cur = get().byTab[tabId]?.session
    // A console whose connection was switched needs a session of the new one.
    if (cur && !fresh && cur.connectionId === connectionId) return cur
    const session = await getApi().openSession(connectionId)
    patch(tabId, { session })
    return session
  }

  return {
    byTab: {},
    ensureSession: (tabId, connectionId) => ensureSession(tabId, connectionId, false),
    setScope: async (tabId, connectionId, scope) => {
      const session = await ensureSession(tabId, connectionId, false)
      const now = await getApi().work.setScope(session.sessionId, scope)
      patch(tabId, { session: { ...session, catalog: now.catalog, schema: now.schema } })
    },
    run: async (tabId, connectionId, sql, opts = {}) => {
      const ui = useUi.getState()
      if (!connectionId) {
        patch(tabId, { error: { code: 'NO_CONNECTION', message: 'Pick a connection to run on.', hint: 'Use the connection picker in the toolbar.' }, sql })
        return
      }
      const conn = useConnections.getState().items.find((c) => c.id === connectionId)
      if (conn?.environment === 'prod' && !opts.approved && splitStatements(sql).some((s) => isDangerous(s.text))) {
        ui.openDialog({ kind: 'confirm', title: 'Run on production?', action: 'Run anyway', body: `This changes data on ${conn.name} (production).\n\n${sql}`, onConfirm: () => { void get().run(tabId, connectionId, sql, { ...opts, approved: true }) } })
        return
      }
      // A second in-place run started before the first has swapped its result in would find nothing to replace and add a second result beside it.
      if (opts.replace && get().byTab[tabId]?.run.kind === 'starting') return
      const before = get().byTab[tabId] ?? EMPTY
      const replaced = opts.replace ? before.models.find((m) => m.id === opts.replace?.id) : undefined
      // A streamed result can keep its cursor open after the first rows; a new run replaces it, so release it first.
      const toRelease = opts.replace ? (replaced ? [replaced] : []) : before.models.filter((m) => !m.finished && !before.pinned.includes(m.id))
      await Promise.all(toRelease.filter((m) => !m.finished).map((m) => m.cancel().catch(() => undefined)))
      stopAsked.delete(tabId)
      patch(tabId, { run: { kind: 'starting' }, error: null, ...(opts.replace ? {} : { sql }) })
      const mode = opts.mode ?? ui.resultMode
      const attempt = async (fresh: boolean): Promise<void> => {
        const session = await ensureSession(tabId, connectionId, fresh)
        askedMode = mode
        const infos = await getApi().execute({ sessionId: session.sessionId, sql, mode, pageSize: opts.pageSize ?? ui.settings.defaultPageSize, approved: opts.approved })
        const fresh_ = infos.map((info) => {
          const m = modelFor(info.executionId)
          m.info = info
          m.baseSql = opts.replace?.baseSql ?? info.sql
          m.view = opts.replace?.view ?? NO_VIEW
          const carried = opts.replace?.count
          if (carried) m.count = { kind: 'done', result: { ...carried, pageSize: m.pageSize, lastPage: Math.max(1, Math.ceil(carried.count / m.pageSize)) } }
          return m
        })
        const cur = get().byTab[tabId] ?? before
        if (opts.replace && replaced) {
          // One result changes in place: same position, same pin, same name.
          const oldId = replaced.id
          const at = cur.models.findIndex((m) => m.id === oldId)
          const next = fresh_[0]
          models.delete(oldId); replaced.dispose()
          if (!next) return
          const nameOf = cur.names[oldId]
          patch(tabId, {
            models: at < 0 ? [...cur.models, next] : cur.models.map((m, i) => (i === at ? next : m)),
            pinned: cur.pinned.map((id) => (id === oldId ? next.id : id)),
            names: Object.fromEntries(Object.entries(cur.names).filter(([k]) => k !== oldId).concat(nameOf ? [[next.id, nameOf]] : [])),
            run: { kind: 'running' },
          })
          return
        }
        const keep = cur.models.filter((m) => cur.pinned.includes(m.id))
        cur.models.filter((m) => !cur.pinned.includes(m.id)).forEach((m) => { models.delete(m.id); m.dispose() })
        patch(tabId, { models: [...keep, ...fresh_], pinned: cur.pinned.filter((id) => keep.some((m) => m.id === id)), run: { kind: 'running' } })
        if (stopAsked.delete(tabId)) void Promise.all(fresh_.map((m) => m.cancel().catch(() => undefined)))
      }
      try {
        try { await attempt(false) } catch (e) {
          // The session may have been closed by the core since the last run: open a new one once.
          if (isCoreError(e) && e.code === ErrorCode.SessionClosed) await attempt(true)
          else throw e
        }
      } catch (e) {
        patch(tabId, { run: { kind: 'idle' } })
        if (isCoreError(e) && e.code === ErrorCode.NeedsApproval) {
          useUi.getState().openDialog({
            kind: 'confirm', title: 'Run on production?', action: 'Run anyway',
            body: `${e.message}.\n\n${sql}`,
            onConfirm: () => { void get().run(tabId, connectionId, sql, { ...opts, approved: true }) },
          })
          return
        }
        const hostKey = hostKeyOf(e)
        if (hostKey) ui.openDialog({ kind: 'trust', hostKey, connectionId: null, onTrusted: () => { void get().run(tabId, connectionId, sql, opts) } })
        patch(tabId, { error: isCoreError(e) ? e : { code: 'INTERNAL', message: errorMessage(e) } })
      }
    },
    explain: async (tabId, connectionId, sql, analyze) => {
      if (!connectionId) { useUi.getState().toast('Pick a connection to explain on.'); return }
      patch(tabId, { plan: { kind: 'running', sql, analyze } })
      try {
        const session = await ensureSession(tabId, connectionId, false)
        const result = await getApi().work.explain(session.sessionId, sql, { analyze })
        patch(tabId, { plan: { kind: 'done', sql, result } })
      } catch (e) {
        patch(tabId, { plan: { kind: 'failed', sql, message: errorMessage(e), hint: isCoreError(e) ? (e.hint ?? '') : '' } })
      }
    },
    stop: async (tabId) => {
      const cur = get().byTab[tabId]
      if (!cur) return
      if (cur.run.kind === 'starting') stopAsked.add(tabId) // the statement is not on the core yet: cancel it when it arrives
      await Promise.all(cur.models.filter((m) => !m.finished).map((m) => m.cancel()))
    },
    pin: (tabId, id) => set((s) => {
      const cur = s.byTab[tabId]
      if (!cur) return s
      const pinned = cur.pinned.includes(id) ? cur.pinned.filter((x) => x !== id) : [...cur.pinned, id]
      return { byTab: { ...s.byTab, [tabId]: { ...cur, pinned } } }
    }),
    rename: (tabId, id, name) => set((s) => {
      const cur = s.byTab[tabId]
      if (!cur) return s
      const names = Object.fromEntries(Object.entries(cur.names).filter(([k]) => k !== id).concat(name.trim() ? [[id, name.trim()]] : []))
      return { byTab: { ...s.byTab, [tabId]: { ...cur, names } } }
    }),
    closeResults: (tabId, keep) => set((s) => {
      const cur = s.byTab[tabId]
      if (!cur) return s
      const gone = cur.models.filter((m) => !keep(m.id))
      gone.forEach((m) => { models.delete(m.id); m.dispose() })
      return { byTab: { ...s.byTab, [tabId]: { ...cur, models: cur.models.filter((m) => keep(m.id)), pinned: cur.pinned.filter(keep) } } }
    }),
    drop: async (tabId) => {
      const cur = get().byTab[tabId]
      if (!cur) return
      cur.models.forEach((m) => { models.delete(m.id) })
      if (cur.session) await getApi().closeSession(cur.session.sessionId)
      set((s) => ({ byTab: Object.fromEntries(Object.entries(s.byTab).filter(([k]) => k !== tabId)) }))
    },
  }
})

/** Whether any statement of the tab is still running (drives Run/Stop). */
export const isRunning = (c: ConsoleRun | undefined): boolean => c !== undefined && (c.run.kind === 'starting' || c.models.some((m) => !m.finished))
