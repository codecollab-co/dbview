// Chat state of the AI side panel. Answers stream in as ai.* events; nothing here runs SQL.
import { create } from 'zustand'
import { errorMessage, isCoreError, type AiEvent, type AiMode, type Chat, type CoreError, type Intent, type Provider } from '../api/types'
import { sqlBlocks } from '../lib/markdown'
import { getApi } from './api'
import { useUi } from './ui'
import { useWorkspace } from './workspace'

export type ToolCall = { readonly callId: string; readonly tool: string; readonly input: string; readonly state: 'running' | 'done' | 'failed'; readonly resultPreview?: string }
export type PendingAction = { readonly approvalId: string; readonly connectionId: string; readonly sql: string }
export type ChatMsg =
  | { readonly kind: 'user'; readonly id: string; readonly text: string; readonly intent: Intent }
  | {
    readonly kind: 'assistant'; readonly id: string; readonly text: string; readonly thinking: string
    readonly status: 'streaming' | 'done' | 'failed'
    readonly error: CoreError | null; readonly sql: readonly string[]; readonly tools: readonly ToolCall[]; readonly actions: readonly PendingAction[]
    readonly stopReason: string
  }
type Assistant = Extract<ChatMsg, { kind: 'assistant' }>

export type SendArgs = { readonly text: string; readonly intent: Intent; readonly editorSql?: string; readonly lastError?: string; readonly tables?: readonly string[] }

type AiState = {
  readonly providers: readonly Provider[]
  readonly providersLoaded: boolean
  readonly providerId: string | null
  readonly model: string
  readonly mode: AiMode
  /** Connection the model may look at (id), or '' for none. */
  readonly connection: string
  readonly chatId: string | null
  readonly messages: readonly ChatMsg[]
  readonly sending: boolean
  readonly generating: string | null
  readonly loadProviders: () => Promise<void>
  readonly set: (p: Partial<Pick<AiState, 'providerId' | 'model' | 'mode' | 'connection'>>) => void
  readonly send: (a: SendArgs) => Promise<void>
  readonly cancel: () => Promise<void>
  readonly newChat: () => void
  readonly openChat: (c: Chat) => Promise<void>
  readonly apply: (e: AiEvent) => void
}

const blank = (id: string): Assistant => ({ kind: 'assistant', id, text: '', thinking: '', status: 'streaming', error: null, sql: [], tools: [], actions: [], stopReason: '' })
let seq = 0

export const useAi = create<AiState>((set, get) => {
  const patch = (id: string, fn: (m: Assistant) => Assistant) => set((s) => {
    const has = s.messages.some((m) => m.kind === 'assistant' && m.id === id)
    return { messages: has ? s.messages.map((m) => (m.kind === 'assistant' && m.id === id ? fn(m) : m)) : [...s.messages, fn(blank(id))] }
  })

  // Tokens are copied into state at most every 50 ms (doc 05, section on streaming).
  const buffer = new Map<string, { text: string; thinking: string }>()
  let timer: ReturnType<typeof setTimeout> | undefined
  const flush = () => {
    timer = undefined
    for (const [id, b] of buffer) patch(id, (m) => ({ ...m, text: m.text + b.text, thinking: m.thinking + b.thinking }))
    buffer.clear()
  }

  return {
    providers: [], providersLoaded: false, providerId: null, model: '', mode: 'chat', connection: '', chatId: null, messages: [], sending: false, generating: null,
    loadProviders: async () => {
      try {
        const providers = await getApi().listProviders()
        set((s) => {
          const keep = providers.find((p) => p.id === s.providerId) ?? providers[0] ?? null
          return { providers, providersLoaded: true, providerId: keep?.id ?? null, model: keep && keep.id !== s.providerId ? keep.defaultModel : s.model }
        })
      } catch (e) { useUi.getState().toast(errorMessage(e), 'danger'); set({ providersLoaded: true }) }
    },
    set: (p) => set((s) => {
      if (p.providerId && p.providerId !== s.providerId) return { ...p, model: s.providers.find((x) => x.id === p.providerId)?.defaultModel ?? '' }
      return p
    }),
    send: async ({ text, intent, editorSql, lastError, tables }) => {
      const s = get()
      if (!s.providerId || s.sending || s.generating) return
      set({ sending: true, messages: [...s.messages, { kind: 'user', id: `u-${++seq}`, text, intent }] })
      try {
        const r = await getApi().sendMessage({
          chatId: s.chatId ?? undefined, providerId: s.providerId, model: s.model || undefined, connection: s.connection || undefined,
          intent, text, editorSql, lastError, tables, mode: s.mode,
        })
        set({ chatId: r.chatId, generating: r.messageId, sending: false })
        patch(r.messageId, (m) => m)
      } catch (e) {
        set((st) => ({ sending: false, messages: [...st.messages, { ...blank(`e-${++seq}`), status: 'failed', error: isCoreError(e) ? e : null, text: isCoreError(e) ? '' : errorMessage(e) }] }))
      }
    },
    cancel: async () => {
      const id = get().generating
      if (id) await getApi().cancelGeneration(id).catch((e: unknown) => useUi.getState().toast(errorMessage(e), 'danger'))
    },
    newChat: () => set({ chatId: null, messages: [], generating: null }),
    openChat: async (c) => {
      try {
        const items = await getApi().getMessages(c.id)
        const messages = items.flatMap((m): ChatMsg[] => {
          if (m.role === 'user') return [{ kind: 'user', id: m.id, text: m.text, intent: 'free_chat' }]
          if (m.role === 'assistant') return [{ ...blank(m.id), text: m.text, status: 'done', sql: sqlBlocks(m.text) }]
          return []
        })
        set({ chatId: c.id, messages, generating: null, connection: c.connectionId ?? get().connection })
      } catch (e) { useUi.getState().toast(errorMessage(e), 'danger') }
    },
    apply: (e) => {
      const s = get()
      if (s.chatId !== null ? e.chatId !== s.chatId : !s.sending) return
      switch (e.type) {
        case 'ai.token': {
          const b = buffer.get(e.messageId) ?? { text: '', thinking: '' }
          buffer.set(e.messageId, e.kind === 'thinking' ? { ...b, thinking: b.thinking + e.text } : { ...b, text: b.text + e.text })
          timer ??= setTimeout(flush, 50)
          return
        }
        case 'ai.toolcall': {
          const call: ToolCall = { callId: e.callId, tool: e.tool, input: e.input, state: e.state, resultPreview: e.resultPreview }
          patch(e.messageId, (m) => ({ ...m, tools: m.tools.some((t) => t.callId === e.callId) ? m.tools.map((t) => (t.callId === e.callId ? call : t)) : [...m.tools, call] }))
          return
        }
        case 'ai.pending':
          patch(e.messageId, (m) => ({ ...m, actions: m.actions.some((a) => a.approvalId === e.actionId) ? m.actions : [...m.actions, { approvalId: e.actionId, connectionId: e.connectionId, sql: e.sql }] }))
          return
        case 'ai.done':
          buffer.delete(e.messageId)
          patch(e.messageId, (m) => ({ ...m, text: e.text || m.text, thinking: m.thinking, status: 'done', sql: e.sql, stopReason: e.stopReason }))
          set((st) => ({ generating: st.generating === e.messageId ? null : st.generating }))
          return
        case 'ai.failed':
          buffer.delete(e.messageId)
          patch(e.messageId, (m) => ({ ...m, status: 'failed', error: e.error }))
          set((st) => ({ generating: st.generating === e.messageId ? null : st.generating }))
      }
    },
  }
})

const INTENT_TEXT: Readonly<Record<Intent, string>> = {
  free_chat: '', text_to_sql: '', explain_sql: 'Explain this query.', optimize_sql: 'Optimise this query and say what you changed.',
  fix_error: 'This query failed. Explain why and propose a fix.', rewrite_sql: 'Rewrite this query.',
}

/** Inline actions of the editor and of a failed result: open the panel and ask about this SQL. Proposals are never run for you. */
export async function askAi(intent: Intent, a: { sql: string; connectionId?: string | null; lastError?: string }): Promise<void> {
  const ui = useUi.getState()
  await useAi.getState().loadProviders()
  if (!useAi.getState().providerId) {
    ui.toast('Add an AI provider first.')
    ui.openDialog({ kind: 'ai-providers' })
    return
  }
  useUi.setState({ aiOpen: true })
  const ai = useAi.getState()
  ai.newChat()
  const w = useWorkspace.getState()
  const tab = w.tabs.find((t) => t.id === w.activeId)
  ai.set({ connection: a.connectionId ?? tab?.connectionId ?? '', mode: 'chat' })
  await useAi.getState().send({ text: INTENT_TEXT[intent], intent, editorSql: a.sql, lastError: a.lastError })
}
