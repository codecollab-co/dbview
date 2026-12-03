// In-memory AI service and approval queue for the fake core: canned streamed answers, no model behind them.
import { CoreError, ErrorCode, type Api, type Approval, type Chat, type CoreEvent, type Provider, type StoredMessage } from './types'

type AiApi = Pick<Api, 'listProviders' | 'saveProvider' | 'testProvider' | 'deleteProvider' | 'listModels' | 'sendMessage' | 'cancelGeneration' | 'listChats' | 'getMessages' | 'deleteChat' | 'searchChats' | 'getSentContext' | 'listApprovals' | 'decideApproval'>

const notFound = (what: string) => new CoreError({ code: ErrorCode.NotFound, message: `${what} not found` })

export function createFakeAi(emit: (e: CoreEvent) => void): AiApi {
  let providers: Provider[] = []
  const chats = new Map<string, { chat: Chat; messages: StoredMessage[] }>()
  const sent = new Map<string, string>()
  const approvals = new Map<string, Approval>()
  const timers = new Map<string, ReturnType<typeof setTimeout>>()
  let seq = 0
  const id = (p: string) => `${p}-${++seq}`

  function answer(chatId: string, messageId: string, text: string, intent: string): void {
    const sql = intent === 'free_chat' ? 'SELECT 1 AS n;' : 'SELECT id, customer FROM orders ORDER BY id LIMIT 10;'
    const full = `Here is a query.\n\`\`\`sql\n${sql}\n\`\`\`\nIt is a proposal and has not been run.`
    const chunks = full.match(/.{1,12}/gs) ?? []
    const base = { chatId, messageId }
    const step = (i: number): void => {
      if (i < chunks.length) {
        emit({ type: 'ai.token', ...base, kind: 'text', text: chunks[i] ?? '' })
        timers.set(messageId, setTimeout(() => step(i + 1), 15))
        return
      }
      if (text.includes('@@agent@@')) {
        const a: Approval = { id: id('appr'), connectionId: 'fake', connectionName: 'Local', sql: "UPDATE orders SET status = 'paid' WHERE id = 1", kind: 'write', caller: 'ai', status: 'pending', createdAt: new Date().toISOString(), expiresAt: new Date(Date.now() + 300_000).toISOString() }
        approvals.set(a.id, a)
        emit({ type: 'ai.toolcall', ...base, callId: 'c1', tool: 'run_query', input: JSON.stringify({ sql: a.sql }), state: 'running' })
        emit({ type: 'approval.waiting', approval: a, pending: 1 })
        emit({ type: 'ai.pending', ...base, actionId: a.id, connectionId: 'fake', sql: a.sql })
      }
      emit({ type: 'ai.done', ...base, stopReason: 'end_turn', text: full, sql: [sql.replace(/;$/, '')] })
      timers.delete(messageId)
    }
    timers.set(messageId, setTimeout(() => step(0), 10))
  }

  return {
    listProviders: () => Promise.resolve(providers),
    saveProvider: (p) => {
      const old = providers.find((x) => x.id === p.id)
      const saved: Provider = { id: p.id ?? id('prov'), kind: p.kind, name: p.name, baseUrl: p.baseUrl, defaultModel: p.defaultModel, hasKey: p.clearKey ? false : Boolean(p.apiKey) || Boolean(old?.hasKey), isLocal: /127\.0\.0\.1|localhost/.test(p.baseUrl), options: p.options ?? {} }
      providers = old ? providers.map((x) => (x.id === saved.id ? saved : x)) : [...providers, saved]
      return Promise.resolve(saved)
    },
    testProvider: (pid) => Promise.resolve(providers.some((p) => p.id === pid) ? { ok: true, message: 'Connected', models: ['fake-small', 'fake-large'] } : { ok: false, message: 'Unknown provider', models: [] }),
    deleteProvider: (pid) => { providers = providers.filter((p) => p.id !== pid); return Promise.resolve() },
    listModels: () => Promise.resolve(['fake-small', 'fake-large']),
    sendMessage: (i) => {
      const chatId = i.chatId ?? id('chat')
      const messageId = id('msg')
      const entry = chats.get(chatId) ?? { chat: { id: chatId, title: i.text.slice(0, 40) || 'Chat', connectionId: i.connection ?? null, updatedAt: new Date().toISOString() }, messages: [] }
      entry.messages.push({ id: id('um'), role: 'user', text: i.text }, { id: messageId, role: 'assistant', text: 'Here is a query.' })
      chats.set(chatId, entry)
      sent.set(messageId, `intent: ${i.intent}\nconnection: ${i.connection ?? '(none)'}\n\n${i.editorSql ? `<editor_sql>\n${i.editorSql}\n</editor_sql>\n` : ''}${i.lastError ? `<error>${i.lastError}</error>\n` : ''}\n${i.text}`)
      answer(chatId, messageId, i.text, i.intent)
      return Promise.resolve({ chatId, messageId })
    },
    cancelGeneration: (messageId) => {
      const t = timers.get(messageId)
      if (t) {
        clearTimeout(t); timers.delete(messageId)
        const chatId = [...chats.values()].find((c) => c.messages.some((m) => m.id === messageId))?.chat.id ?? ''
        emit({ type: 'ai.failed', chatId, messageId, error: new CoreError({ code: ErrorCode.Cancelled, message: 'Cancelled' }) })
      }
      return Promise.resolve()
    },
    listChats: () => Promise.resolve([...chats.values()].map((c) => c.chat).reverse()),
    getMessages: (cid) => { const c = chats.get(cid); return c ? Promise.resolve(c.messages) : Promise.reject(notFound('Chat')) },
    deleteChat: (cid) => { chats.delete(cid); return Promise.resolve() },
    searchChats: (q) => Promise.resolve([...chats.values()].flatMap((c) => c.messages.filter((m) => m.text.toLowerCase().includes(q.toLowerCase())).map((m) => ({ chatId: c.chat.id, chatTitle: c.chat.title, messageId: m.id, role: m.role, excerpt: m.text.slice(0, 80) })))),
    getSentContext: (mid) => { const s = sent.get(mid); return s ? Promise.resolve(s) : Promise.reject(notFound('Sent context')) },
    listApprovals: () => Promise.resolve([...approvals.values()].reverse()),
    decideApproval: (aid, decision) => {
      const a = approvals.get(aid)
      if (!a) return Promise.reject(notFound('Approval'))
      if (a.status !== 'pending') return Promise.reject(new CoreError({ code: ErrorCode.Conflict, message: 'Already decided' }))
      const next: Approval = { ...a, status: decision === 'approve' ? 'approved' : 'rejected' }
      approvals.set(aid, next)
      emit({ type: 'approval.resolved', id: aid, status: next.status, pending: 0 })
      return Promise.resolve(next)
    },
  }
}
