import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { Paperclip, Pencil, Pin, PinOff, Send, Square, Trash2, Eye, X } from 'lucide-react'
import { Dialog } from '../../components/Dialog'
import { EmptyState, ErrorState } from '../../components/States'
import { errorMessage, Intent, type Chat, type ChatHit } from '../../api/types'
import { atQuery, matchTables, withoutAt, type AtQuery } from '../../lib/atMention'
import { lineDiff, spliced } from '../../lib/lineDiff'
import { splitFences } from '../../lib/markdown'
import { activeEditor } from '../../state/activeEditor'
import { cachedTables, prefetchTables } from '../../state/metadata'
import { getApi } from '../../state/api'
import { useAi, type ChatMsg, type ToolCall } from '../../state/ai'
import { useApprovals } from '../../state/approvals'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { ApprovalCard } from './ApprovalCard'
import { ChatOptions } from './ChatOptions'
import { useRenameChat } from './useRenameChat'
import { escapeHidden } from '../../lib/visibleText'

const INTENTS: readonly { id: Intent; label: string }[] = [
  { id: 'free_chat', label: 'Ask anything' }, { id: 'text_to_sql', label: 'Write SQL' }, { id: 'explain_sql', label: 'Explain SQL' },
  { id: 'optimize_sql', label: 'Optimise SQL' }, { id: 'fix_error', label: 'Fix an error' }, { id: 'rewrite_sql', label: 'Rewrite SQL' },
]
type Assistant = Extract<ChatMsg, { kind: 'assistant' }>

/** Provider gate, pickers, conversation and composer: everything below a chat header. */
export function ChatBody({ optionsClass }: { optionsClass: string }) {
  const ai = useAi()
  const openDialog = useUi((s) => s.openDialog)
  const loadProviders = useAi((s) => s.loadProviders)
  useEffect(() => { void loadProviders() }, [loadProviders])
  const busy = ai.sending || ai.generating !== null
  if (!ai.providersLoaded) return <div className="state" role="status">Loading…</div>
  if (ai.providers.length === 0) return <EmptyState title="No AI provider yet" hint="Add one to chat about your data. Keys are write-only and stay in the keychain." action={{ label: 'Add a provider', onClick: () => openDialog({ kind: 'ai-providers' }) }} />
  return (
    <>
      <ChatOptions className={optionsClass} />
      <Messages />
      <UsageLine />
      <Composer busy={busy} canStop={ai.generating !== null} />
    </>
  )
}

function Messages() {
  const messages = useAi((s) => s.messages)
  const end = useRef<HTMLDivElement>(null)
  useEffect(() => { end.current?.scrollIntoView({ block: 'end' }) }, [messages])
  if (messages.length === 0) return <div className="aimsgs"><EmptyState title="Ask about your data" hint="Describe what you need, or use Explain, Optimise and Fix on a query in the editor." /></div>
  return (
    <div className="aimsgs" role="log" aria-label="Conversation" aria-live="polite">
      {messages.map((m) => (m.kind === 'user' ? <p key={m.id} className="aiuser">{m.text}</p> : <AssistantMessage key={m.id} m={m} />))}
      <div ref={end} />
    </div>
  )
}

function AssistantMessage({ m }: { m: Assistant }) {
  const openDialog = useUi((s) => s.openDialog)
  const approvals = useApprovals((s) => s.items)
  const parts = useMemo(() => splitFences(m.text), [m.text])
  return (
    <article className="aimsg" aria-label="Answer" data-status={m.status}>
      {m.thinking && <details><summary>Reasoning</summary><p className="muted pre">{m.thinking}</p></details>}
      {m.tools.length > 0 && <ul className="tools" aria-label="Tool calls">{m.tools.map((t) => <ToolRow key={t.callId} t={t} />)}</ul>}
      {parts.map((p, i) => (p.kind === 'text' ? <p key={i} className="pre">{p.text}</p> : <CodeBlock key={i} sql={p.text} lang={p.lang} />))}
      {m.status === 'streaming' && <p className="muted" role="status">Thinking…</p>}
      {m.actions.map((a) => {
        const found = approvals.find((x) => x.id === a.approvalId)
        return found ? <ApprovalCard key={a.approvalId} approval={found} /> : <p key={a.approvalId} className="banner warn" role="status">Waiting for approval: <code className="mono">{escapeHidden(a.sql)}</code></p>
      })}
      {m.status === 'failed' && m.error && (m.error.code === 'CANCELLED' ? <p className="muted" role="status">Stopped.</p> : <ErrorState error={m.error} />)}
      {m.status === 'done' && m.stopReason && m.stopReason !== 'end_turn' && m.stopReason !== 'stop' && <p className="muted" role="status">Stopped: {m.stopReason.replace(/_/g, ' ')}.</p>}
      {m.status !== 'streaming' && !m.id.startsWith('e-') && (
        <button className="btn ghost" onClick={() => openDialog({ kind: 'sent', messageId: m.id })}><Eye size={14} aria-hidden /> What was sent</button>
      )}
    </article>
  )
}

function ToolRow({ t }: { t: ToolCall }) {
  return (
    <li data-state={t.state}>
      <details>
        <summary><code>{t.tool}</code> <span className="muted">{t.state === 'running' ? 'running…' : t.state}</span></summary>
        <pre className="mono">{t.input}</pre>
        {t.resultPreview && <pre className="mono">{t.resultPreview}</pre>}
      </details>
    </li>
  )
}

/** Proposed SQL. The only things it can do are copy it or open it in a new console: nothing runs from here. */
function CodeBlock({ sql, lang }: { sql: string; lang: string }) {
  const toast = useUi((s) => s.toast)
  const connection = useAi((s) => s.connection)
  const newConsole = useWorkspace((s) => s.newConsole)
  const isSql = lang === '' || lang.toLowerCase() === 'sql'
  const [preview, setPreview] = useState(false)
  return (
    <figure className="aicode">
      <pre className="mono" tabIndex={0}>{sql}</pre>
      <figcaption>
        <button className="btn" onClick={() => { void navigator.clipboard.writeText(sql).then(() => toast('Copied')).catch(() => toast('Could not copy', 'danger')) }}>Copy</button>
        {isSql && <button className="btn" onClick={() => newConsole((connection || null) as Parameters<typeof newConsole>[0], sql)}>Open in new console</button>}
        {isSql && <button className="btn" onClick={() => setPreview(true)}>Put in the editor…</button>}
      </figcaption>
      {preview && <ApplyDialog sql={sql} onClose={() => setPreview(false)} />}
    </figure>
  )
}

function Composer({ busy, canStop }: { busy: boolean; canStop: boolean }) {
  const send = useAi((s) => s.send)
  const cancel = useAi((s) => s.cancel)
  const connection = useAi((s) => s.connection)
  const toast = useUi((s) => s.toast)
  const [text, setText] = useState('')
  const [caret, setCaret] = useState(0)
  const [tables, setTables] = useState<readonly string[]>([])
  const [pick, setPick] = useState(0)
  const [intent, setIntent] = useState<Intent>(Intent.Chat)
  const area = useRef<HTMLTextAreaElement>(null)
  const uid = useId()
  const at: AtQuery | null = atQuery(text, caret)
  const [loaded, setLoaded] = useState(0)
  // The table names of the chosen connection load when it is chosen (the editor's own prefetch may never have run).
  useEffect(() => {
    if (!connection) return
    let live = true
    void prefetchTables(connection as Parameters<typeof prefetchTables>[0]).then(() => { if (live) setLoaded((n) => n + 1) })
    return () => { live = false }
  }, [connection])
  const known = cachedTables((connection || null) as Parameters<typeof cachedTables>[0])
  const loading = connection !== '' && loaded === 0 && known.length === 0
  const options = at ? matchTables(known, at.query, tables, TABLE_LIMIT) : []
  const submit = () => {
    const t = text.trim()
    if (!t || busy) return
    setText(''); setTables([])
    void send({ text: t, intent, tables })
  }
  const choose = (name: string) => {
    if (!at) return
    if (tables.length >= TABLE_LIMIT) { toast(`At most ${TABLE_LIMIT} tables can be pinned to a question.`); return }
    setTables([...tables, name])
    setText(withoutAt(text, at)); setPick(0)
    area.current?.focus()
  }
  const open = at !== null
  return (
    <form className="aicomposer" onSubmit={(e) => { e.preventDefault(); submit() }}>
      <label className="sr-only" htmlFor={`${uid}-intent`}>What you want</label>
      <select id={`${uid}-intent`} className="input" value={intent} onChange={(e) => setIntent(e.target.value as Intent)}>
        {INTENTS.map((i) => <option key={i.id} value={i.id}>{i.label}</option>)}
      </select>
      {tables.length > 0 && (
        <ul className="aichips" aria-label="Tables pinned to this question">
          {tables.map((t) => <li key={t} className="chip">{t}<button type="button" className="btn ghost icon" aria-label={`Remove ${t}`} onClick={() => setTables(tables.filter((x) => x !== t))}><X size={12} /></button></li>)}
        </ul>
      )}
      <label className="sr-only" htmlFor={`${uid}-input`}>Message</label>
      <textarea id={`${uid}-input`} ref={area} className="input" rows={3} value={text} placeholder="Ask a question. @ pins a table. Enter sends, Shift+Enter adds a line."
        role="combobox" aria-expanded={open && options.length > 0} aria-controls={`${uid}-tables`} aria-autocomplete="list" aria-activedescendant={open && options.length > 0 ? `${uid}-table-${pick}` : undefined}
        onChange={(e) => { setText(e.target.value); setCaret(e.target.selectionStart); setPick(0) }}
        onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
        onKeyDown={(e) => {
          if (open && options.length > 0) {
            if (e.key === 'ArrowDown') { e.preventDefault(); setPick((pick + 1) % options.length); return }
            if (e.key === 'ArrowUp') { e.preventDefault(); setPick((pick - 1 + options.length) % options.length); return }
            if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); const name = options[pick]; if (name) choose(name); return }
            if (e.key === 'Escape') { e.preventDefault(); setText(withoutAt(text, at)); return }
          }
          if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submit() }
        }} />
      {open && (
        <ul id={`${uid}-tables`} role="listbox" aria-label="Tables" className="aipick">
          {options.length === 0
            ? <li role="presentation" className="muted">{!connection ? 'Pick a connection above to pin its tables.' : loading ? 'Loading tables…' : 'No table matches.'}</li>
            : options.map((t, i) => <li key={t} id={`${uid}-table-${i}`} role="option" aria-selected={i === pick} onMouseDown={(e) => { e.preventDefault(); choose(t) }}>{t}</li>)}
        </ul>
      )}
      <div className="actions">
        <button type="button" className="btn ghost" disabled title="Attachments are not available: the core cannot take files in a question yet."><Paperclip size={14} aria-hidden /> Attach</button>
        <span style={{ flex: 1 }} />
        {busy ? <button type="button" className="btn danger" disabled={!canStop} onClick={() => void cancel()}><Square size={14} aria-hidden /> Stop</button>
          : <button type="submit" className="btn primary" disabled={text.trim() === ''}><Send size={14} aria-hidden /> Send</button>}
      </div>
    </form>
  )
}

/** The core allows at most this many pinned tables in one question (ai.MaxSelectedTables). */
const TABLE_LIMIT = 8

/** Tokens used by the open chat, read again when an answer finishes. */
function UsageLine() {
  const chatId = useAi((s) => s.chatId)
  const generating = useAi((s) => s.generating)
  const [usage, setUsage] = useState<{ chatId: string; input: number; output: number } | null>(null)
  useEffect(() => {
    if (!chatId || generating !== null) return
    let live = true
    getApi().work.getUsage(chatId).then((u) => { if (live) setUsage({ chatId, input: u.inputTokens, output: u.outputTokens }) }, () => { if (live) setUsage(null) })
    return () => { live = false }
  }, [chatId, generating])
  if (!chatId || usage?.chatId !== chatId) return null
  const nf = new Intl.NumberFormat('en-US')
  return <p className="muted aiusage" role="status" data-testid="ai-usage">This chat: {nf.format(usage.input)} tokens in, {nf.format(usage.output)} out</p>
}

/** Preview of putting an answer into the console the person is working in: the selection is replaced, or the answer goes at the cursor. */
function ApplyDialog({ sql, onClose }: { sql: string; onClose: () => void }) {
  const toast = useUi((s) => s.toast)
  const target = activeEditor.current
  const sel = target?.controller.selection() ?? null
  const before = target?.sql() ?? ''
  const replacing = sel !== null && sel.from !== sel.to
  // Without a selection the answer goes after what is there, on its own lines.
  const from = replacing ? sel.from : before.length
  const to = replacing ? sel.to : before.length
  const text = replacing || before.trim() === '' ? sql : `\n\n${sql}`
  const after = spliced(before, from, to, text)
  const diff = lineDiff(before, after)
  return (
    <Dialog title="Put the answer in the editor" onClose={onClose} className="preview-dialog" footer={<>
      <button className="btn" onClick={onClose}>Cancel</button>
      <button className="btn primary" autoFocus disabled={!target} onClick={() => { target?.controller.replace(from, to, text); toast(replacing ? 'Replaced the selection' : 'Added to the editor'); onClose() }}>{replacing ? 'Replace the selection' : 'Insert'}</button>
    </>}>
      {!target ? <p className="banner warn" role="status">Open a console first: there is no editor to write into.</p> : (
        <>
          <p className="muted">{replacing ? 'The selected text is replaced.' : before.trim() === '' ? 'The editor is empty.' : 'The answer is added after what is in the editor.'} Nothing is run.</p>
          <pre className="mono difflist" data-testid="ai-diff" aria-label="Changes to the editor">
            {diff.map((l, i) => <div key={i} className={`diff-${l.kind}`}><span aria-hidden>{l.kind === 'add' ? '+ ' : l.kind === 'del' ? '- ' : '  '}</span><span className="sr-only">{l.kind === 'add' ? 'added: ' : l.kind === 'del' ? 'removed: ' : ''}</span>{l.text}</div>)}
          </pre>
        </>
      )}
    </Dialog>
  )
}

const PIN_KEY = 'dbview.ai.pinnedChats'
/** Pinned chats are kept on this device: the core has no pin for a chat. */
function usePinned(): readonly [ReadonlySet<string>, (id: string) => void] {
  const [ids, setIds] = useState<readonly string[]>(() => {
    try { const v: unknown = JSON.parse(localStorage.getItem(PIN_KEY) ?? '[]'); return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [] } catch { return [] }
  })
  const toggle = (id: string) => {
    const next = ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]
    setIds(next)
    try { localStorage.setItem(PIN_KEY, JSON.stringify(next)) } catch { /* private mode: the pin lasts until the page closes */ }
  }
  return [new Set(ids), toggle]
}

/** Saved chats with search; open, rename, pin and delete. `activeId` marks the open chat. */
export function HistoryView({ onOpen, activeId }: { onOpen: (c: Chat) => void; activeId?: string | null }) {
  const toast = useUi((s) => s.toast)
  const rename = useRenameChat()
  const chatId = useAi((s) => s.chatId)
  const generating = useAi((s) => s.generating)
  const [pins, togglePin] = usePinned()
  const uid = useId()
  const [q, setQ] = useState('')
  const [chats, setChats] = useState<readonly Chat[] | null>(null)
  const [hits, setHits] = useState<readonly ChatHit[] | null>(null)
  const reload = useCallback(() => { getApi().listChats().then(setChats, (e: unknown) => { toast(errorMessage(e), 'danger'); setChats([]) }) }, [toast])
  // A chat that was just started or answered shows up in the list.
  useEffect(reload, [reload, chatId, generating])
  useEffect(() => {
    if (!q.trim()) return
    const t = setTimeout(() => { getApi().searchChats(q.trim()).then(setHits, (e: unknown) => { toast(errorMessage(e), 'danger'); setHits([]) }) }, 200)
    return () => clearTimeout(t)
  }, [q, toast])
  const open = (id: string) => { const c = chats?.find((x) => x.id === id); if (c) onOpen(c) }
  const ordered = chats === null ? null : [...chats.filter((c) => pins.has(c.id)), ...chats.filter((c) => !pins.has(c.id))]
  return (
    <div className="aihist">
      <label className="sr-only" htmlFor={`${uid}-search`}>Search chats</label>
      <input id={`${uid}-search`} className="input" type="search" placeholder="Search chats" value={q} onChange={(e) => setQ(e.target.value)} />
      {q.trim() && hits !== null ? (
        hits.length === 0 ? <p className="muted">Nothing matches “{q}”.</p> : <ul aria-label="Search results">{hits.map((h) => (
          <li key={h.messageId}><button className="btn ghost" onClick={() => open(h.chatId)}><strong>{h.chatTitle}</strong><span className="muted">{h.excerpt}</span></button></li>
        ))}</ul>
      ) : ordered === null ? <div className="skeleton" role="status" aria-label="Loading" /> : ordered.length === 0 ? <p className="muted">No saved chats yet.</p> : (
        <ul aria-label="Chats">{ordered.map((c) => (
          <li key={c.id} aria-current={c.id === activeId ? 'true' : undefined} className={c.id === activeId ? 'on' : undefined}>
            <button className="btn ghost aititle" onClick={() => onOpen(c)}>{pins.has(c.id) && <Pin size={12} aria-hidden />}{c.title}</button>
            <button className="btn ghost icon" aria-label={`${pins.has(c.id) ? 'Unpin' : 'Pin'} chat ${c.title}`} aria-pressed={pins.has(c.id)} title={pins.has(c.id) ? 'Unpin' : 'Pin to the top'} onClick={() => togglePin(c.id)}>{pins.has(c.id) ? <PinOff size={14} /> : <Pin size={14} />}</button>
            <button className="btn ghost icon" aria-label={`Rename chat ${c.title}`} onClick={() => rename(c.id, c.title, reload)}><Pencil size={14} /></button>
            <button className="btn ghost icon" aria-label={`Delete chat ${c.title}`} onClick={() => { void getApi().deleteChat(c.id).then(() => { if (c.id === chatId) useAi.getState().newChat(); reload() }, (e: unknown) => toast(errorMessage(e), 'danger')) }}><Trash2 size={14} /></button>
          </li>
        ))}</ul>
      )}
    </div>
  )
}
