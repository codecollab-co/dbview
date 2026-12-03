import { create } from 'zustand'
import { errorMessage, type Approval } from '../api/types'
import { getApi } from './api'
import { useUi } from './ui'

type ApprovalsState = {
  readonly items: readonly Approval[]
  readonly loaded: boolean
  readonly load: () => Promise<void>
  readonly upsert: (a: Approval) => void
  readonly resolved: (id: string, status: Approval['status']) => void
  /** Only ever called from a button the person pressed: nothing here approves on its own. */
  readonly decide: (id: string, decision: 'approve' | 'reject') => Promise<void>
}

export const useApprovals = create<ApprovalsState>((set, get) => ({
  items: [],
  loaded: false,
  load: async () => {
    try { set({ items: await getApi().listApprovals(), loaded: true }) } catch (e) { useUi.getState().toast(errorMessage(e), 'danger') }
  },
  upsert: (a) => set((s) => ({ items: s.items.some((x) => x.id === a.id) ? s.items.map((x) => (x.id === a.id ? a : x)) : [a, ...s.items] })),
  resolved: (id, status) => set((s) => ({ items: s.items.map((x) => (x.id === id ? { ...x, status } : x)) })),
  decide: async (id, decision) => {
    try { get().upsert(await getApi().decideApproval(id, decision)) } catch (e) {
      useUi.getState().toast(errorMessage(e), 'danger')
      await get().load() // it may have expired or been decided elsewhere
    }
  },
}))

export const pendingCount = (items: readonly Approval[]): number => items.filter((a) => a.status === 'pending').length
