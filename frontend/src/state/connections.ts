import { create } from 'zustand'
import { hostKeyOf } from '../lib/hostKey'
import { errorMessage, type ConnectionId, type ConnectionInput, type ConnectionSummary, type DatabaseType, type SessionInfo, type TunnelState } from '../api/types'
import { getApi } from './api'
import { useUi } from './ui'

export type ConnectionsStatus =
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready' }
  | { readonly kind: 'error'; readonly message: string }

type ConnectionsState = {
  readonly status: ConnectionsStatus
  readonly items: readonly ConnectionSummary[]
  readonly types: readonly DatabaseType[]
  /** Metadata sessions of opened connections. */
  readonly sessions: Readonly<Record<string, SessionInfo>>
  readonly openError: Readonly<Record<string, string>>
  readonly tunnels: Readonly<Record<string, { readonly state: TunnelState; readonly message: string }>>
  readonly setTunnel: (id: ConnectionId, state: TunnelState, message: string) => void
  readonly load: () => Promise<void>
  readonly save: (input: ConnectionInput) => Promise<ConnectionSummary>
  readonly remove: (id: ConnectionId) => Promise<void>
  /** `retry` runs after the person trusts an unknown SSH server. */
  readonly open: (id: ConnectionId, retry?: () => void) => Promise<SessionInfo | null>
  readonly close: (id: ConnectionId) => Promise<void>
}

export const useConnections = create<ConnectionsState>((set, get) => ({
  status: { kind: 'loading' },
  items: [],
  types: [],
  sessions: {},
  openError: {},
  tunnels: {},
  setTunnel: (id, state, message) => set((s) => ({ tunnels: { ...s.tunnels, [id]: { state, message } } })),
  load: async () => {
    set({ status: { kind: 'loading' } })
    try {
      const api = getApi()
      const [items, types] = await Promise.all([api.listConnections(), api.listDatabaseTypes()])
      set({ items, types, status: { kind: 'ready' } })
    } catch (e) {
      set({ status: { kind: 'error', message: errorMessage(e) } })
    }
  },
  save: async (input) => {
    const saved = await getApi().saveConnection(input)
    set((s) => ({ items: s.items.some((c) => c.id === saved.id) ? s.items.map((c) => (c.id === saved.id ? saved : c)) : [...s.items, saved] }))
    return saved
  },
  remove: async (id) => {
    await getApi().deleteConnection(id)
    set((s) => ({ items: s.items.filter((c) => c.id !== id), sessions: Object.fromEntries(Object.entries(s.sessions).filter(([k]) => k !== id)) }))
  },
  open: async (id, retry) => {
    const existing = get().sessions[id]
    if (existing) return existing
    try {
      const session = await getApi().openConnection(id)
      set((s) => ({ sessions: { ...s.sessions, [id]: session }, openError: { ...s.openError, [id]: '' } }))
      return session
    } catch (e) {
      const hostKey = hostKeyOf(e)
      if (hostKey && retry) useUi.getState().openDialog({ kind: 'trust', hostKey, connectionId: id, onTrusted: retry })
      set((s) => ({ openError: { ...s.openError, [id]: errorMessage(e) } }))
      return null
    }
  },
  close: async (id) => {
    await getApi().closeConnection(id)
    set((s) => ({ sessions: Object.fromEntries(Object.entries(s.sessions).filter(([k]) => k !== id)) }))
  },
}))
