import { create } from 'zustand'
import { DEFAULT_SETTINGS, type ConnectionId, type HostKey, type ExecuteMode, type Settings } from '../api/types'

export type Toast = { readonly id: number; readonly text: string; readonly tone: 'info' | 'danger' }
export type Dialog =
  | { readonly kind: 'none' }
  /** `copyOf` only applies when `editId` is null: a new connection that starts from another one's settings. */
  | { readonly kind: 'connection'; readonly editId: ConnectionId | null; readonly copyOf?: ConnectionId; readonly groupId?: string; readonly database?: string; /** A new connection of this database type; without it the dialog asks for the type first. */ readonly typeId?: string }
  | { readonly kind: 'palette' }
  | { readonly kind: 'settings'; readonly page?: 'general' | 'editor' | 'shortcuts' | 'data' | 'network' | 'drivers' | 'about' }
  /** One text field (and an optional tick box) asked of the person: rename, copy, group name, watermark. */
  | { readonly kind: 'prompt'; readonly title: string; readonly label: string; readonly initial: string; readonly action: string; readonly hint?: string; readonly flag?: { readonly label: string; readonly initial: boolean }; readonly optional?: boolean; readonly onSubmit: (value: string, flag: boolean) => Promise<string | null> | string | null | void }
  | { readonly kind: 'save-query'; readonly sql: string; readonly connectionId: ConnectionId | null; readonly query?: { readonly id: string; readonly name: string; readonly folder: string } }
  | { readonly kind: 'ai-providers' }
  | { readonly kind: 'approvals' }
  | { readonly kind: 'sent'; readonly messageId: string }
  | { readonly kind: 'trust'; readonly hostKey: HostKey; readonly connectionId: ConnectionId | null; readonly onTrusted: () => void }
  | { readonly kind: 'cell'; readonly title: string; readonly text: string; readonly note: string | null }
  | { readonly kind: 'confirm'; readonly title: string; readonly body: string; readonly action: string; readonly onConfirm: () => void }

type UiState = {
  readonly settings: Settings
  readonly resultMode: ExecuteMode
  readonly explorerWidth: number
  readonly resultsHeight: number
  readonly explorerOpen: boolean
  readonly aiOpen: boolean
  /** The Info panel (the selected object's definition) is open in the right dock. */
  readonly infoOpen: boolean
  /** What the selected grid cells add up to; the status bar shows it. Set by the results grid, null when fewer than two cells are selected. */
  readonly selectionStats: { readonly count: number; readonly sum?: number; readonly avg?: number } | null
  readonly dialog: Dialog
  readonly toasts: readonly Toast[]
  readonly setSettings: (s: Settings) => void
  readonly setResultMode: (m: ExecuteMode) => void
  readonly setLayout: (p: { explorerWidth?: number; resultsHeight?: number }) => void
  readonly toggleExplorer: () => void
  readonly toggleAi: () => void
  readonly toggleInfo: () => void
  readonly openDialog: (d: Dialog) => void
  readonly closeDialog: () => void
  readonly toast: (text: string, tone?: Toast['tone']) => void
  readonly dismissToast: (id: number) => void
}

let toastSeq = 0
export const useUi = create<UiState>((set, get) => ({
  settings: DEFAULT_SETTINGS,
  resultMode: 'streamed',
  explorerWidth: 260,
  resultsHeight: 320,
  explorerOpen: true,
  aiOpen: false,
  infoOpen: false,
  selectionStats: null,
  dialog: { kind: 'none' },
  toasts: [],
  setSettings: (settings) => set({ settings }),
  setResultMode: (resultMode) => set({ resultMode }),
  setLayout: (p) => set((s) => ({ explorerWidth: p.explorerWidth ?? s.explorerWidth, resultsHeight: p.resultsHeight ?? s.resultsHeight })),
  toggleExplorer: () => set((s) => ({ explorerOpen: !s.explorerOpen })),
  toggleAi: () => set((s) => ({ aiOpen: !s.aiOpen })),
  toggleInfo: () => set((s) => ({ infoOpen: !s.infoOpen })),
  openDialog: (dialog) => set({ dialog }),
  closeDialog: () => set({ dialog: { kind: 'none' } }),
  toast: (text, tone = 'info') => {
    const id = ++toastSeq
    set((s) => ({ toasts: [...s.toasts, { id, text, tone }] }))
    setTimeout(() => get().dismissToast(id), tone === 'danger' ? 8000 : 4000)
  },
  dismissToast: (id) => set((s) => ({ toasts: s.toasts.filter((t) => t.id !== id) })),
}))
