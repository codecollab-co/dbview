import { create } from 'zustand'
import type { Task, TaskLogLine, TaskProgress } from '../../api/data'
import { errorMessage } from '../../api/types'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { finishedMessage, mergeLogs, sortTasks } from './model'

type TasksState = {
  readonly byId: Readonly<Record<string, Task>>
  readonly logs: Readonly<Record<string, readonly TaskLogLine[]>>
  readonly status: 'idle' | 'loading' | 'ready' | 'error'
  readonly error: string
  readonly panelOpen: boolean
  readonly selectedId: string | null
  readonly quitOpen: boolean
  readonly load: () => Promise<void>
  readonly apply: (t: Task) => void
  readonly progress: (taskId: string, p: TaskProgress) => void
  readonly log: (taskId: string, line: TaskLogLine) => void
  readonly loadLog: (id: string) => Promise<void>
  readonly refresh: (id: string) => Promise<void>
  readonly act: (kind: 'cancel' | 'pause' | 'resume' | 'delete', id: string) => Promise<void>
  readonly setPanel: (open: boolean) => void
  readonly select: (id: string | null) => void
  readonly setQuit: (open: boolean) => void
}

export const useTasks = create<TasksState>((set, get) => ({
  byId: {}, logs: {}, status: 'idle', error: '', panelOpen: false, selectedId: null, quitOpen: false,
  load: async () => {
    set({ status: 'loading' })
    try {
      const items = await getApi().data.listTasks(200)
      set({ byId: Object.fromEntries(items.map((t) => [t.id, t])), status: 'ready', error: '' })
    } catch (e) { set({ status: 'error', error: errorMessage(e) }) }
  },
  apply: (t) => {
    const prev = get().byId[t.id]
    set((s) => ({ byId: { ...s.byId, [t.id]: t } }))
    // A person is told once when a task ends; the first sight of an already ended task (after a reload) is silent.
    if (prev && prev.state !== t.state) {
      const m = finishedMessage(t)
      if (m) useUi.getState().toast(m.text, m.tone)
    }
  },
  progress: (taskId, p) => set((s) => { const t = s.byId[taskId]; return t ? { byId: { ...s.byId, [taskId]: { ...t, progress: p } } } : s }),
  log: (taskId, line) => set((s) => ({ logs: { ...s.logs, [taskId]: mergeLogs(s.logs[taskId] ?? [], [line]) } })),
  loadLog: async (id) => {
    try {
      const lines = await getApi().data.taskLog(id)
      set((s) => ({ logs: { ...s.logs, [id]: mergeLogs(lines, s.logs[id] ?? []) } }))
    } catch (e) { useUi.getState().toast(errorMessage(e), 'danger') }
  },
  /** Asks the core for the task again: events sent before the page listened (a very short task) are not replayed. */
  refresh: async (id) => {
    try { get().apply(await getApi().data.getTask(id)) } catch { /* the next tick or event tries again */ }
  },
  act: async (kind, id) => {
    const d = getApi().data
    try {
      if (kind === 'delete') {
        await d.deleteTask(id)
        set((s) => ({ byId: Object.fromEntries(Object.entries(s.byId).filter(([k]) => k !== id)), selectedId: s.selectedId === id ? null : s.selectedId }))
      } else {
        get().apply(await (kind === 'cancel' ? d.cancelTask(id) : kind === 'pause' ? d.pauseTask(id) : d.resumeTask(id)))
      }
    } catch (e) { useUi.getState().toast(errorMessage(e), 'danger') }
  },
  setPanel: (panelOpen) => set({ panelOpen }),
  select: (selectedId) => set({ selectedId }),
  setQuit: (quitOpen) => set({ quitOpen }),
}))

export const orderedTasks = (byId: Readonly<Record<string, Task>>): readonly Task[] => sortTasks(Object.values(byId))
