import { useEffect, useState } from 'react'
import { Dialog } from '../../components/Dialog'
import { EmptyState } from '../../components/States'
import { errorMessage, ProviderKind, type Provider, type ProviderInput, type ProviderTest } from '../../api/types'
import { getApi } from '../../state/api'
import { useAi } from '../../state/ai'
import { useApprovals } from '../../state/approvals'
import { useUi } from '../../state/ui'
import { ApprovalCard } from './ApprovalCard'

const KINDS: readonly { id: ProviderKind; label: string; baseUrl: string }[] = [
  { id: 'openai-compatible', label: 'OpenAI-compatible (OpenAI, Ollama, LM Studio, OpenRouter…)', baseUrl: 'https://api.openai.com/v1' },
  { id: 'anthropic', label: 'Anthropic', baseUrl: '' },
  { id: 'gemini', label: 'Google Gemini', baseUrl: '' },
]
type Draft = { id?: string; kind: ProviderKind; name: string; baseUrl: string; defaultModel: string; apiKey: string; clearKey: boolean; options?: Provider['options'] }
const fresh = (): Draft => ({ kind: ProviderKind.OpenAiCompatible, name: '', baseUrl: KINDS[0]?.baseUrl ?? '', defaultModel: '', apiKey: '', clearKey: false })
const draftOf = (p: Provider): Draft => ({ id: p.id, kind: p.kind, name: p.name, baseUrl: p.baseUrl, defaultModel: p.defaultModel, apiKey: '', clearKey: false, options: p.options })

/** Providers with write-only keys: a saved key is never shown, only whether one is stored. */
export function ProvidersDialog() {
  const close = useUi((s) => s.closeDialog)
  const { providers, providersLoaded, loadProviders } = useAi()
  const [draft, setDraft] = useState<Draft | null>(fresh)
  const [selected, setSelected] = useState<Provider | null>(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState<{ tone: 'ok' | 'danger'; text: string } | null>(null)
  const [test, setTest] = useState<ProviderTest | null>(null)
  useEffect(() => { void loadProviders() }, [loadProviders])
  const edit = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => (d ? { ...d, [k]: v } : d))
  const pick = (p: Provider | null) => { setSelected(p); setDraft(p ? draftOf(p) : fresh()); setMessage(null); setTest(null) }
  const nameError = draft && draft.name.trim() === '' ? 'Give the provider a name.' : null

  const save = async (): Promise<Provider | null> => {
    if (!draft || nameError) return null
    setBusy(true)
    try {
      const input: ProviderInput = { id: draft.id, kind: draft.kind, name: draft.name.trim(), baseUrl: draft.baseUrl.trim(), defaultModel: draft.defaultModel.trim(), options: draft.options, apiKey: draft.apiKey || undefined, clearKey: draft.clearKey }
      const saved = await getApi().saveProvider(input)
      await loadProviders()
      setSelected(saved); setDraft(draftOf(saved)); setMessage({ tone: 'ok', text: `Saved ${saved.name}.` })
      return saved
    } catch (e) { setMessage({ tone: 'danger', text: errorMessage(e) }); return null } finally { setBusy(false) }
  }
  const runTest = async () => {
    const saved = (draft && (draft.id || draft.apiKey || draft.baseUrl)) ? await save() : null
    if (!saved) return
    setBusy(true)
    try { const r = await getApi().testProvider(saved.id); setTest(r); setMessage({ tone: r.ok ? 'ok' : 'danger', text: r.message }) } catch (e) { setMessage({ tone: 'danger', text: errorMessage(e) }) } finally { setBusy(false) }
  }
  const remove = async () => {
    if (!selected) return
    try { await getApi().deleteProvider(selected.id); await loadProviders(); pick(null); setMessage({ tone: 'ok', text: 'Provider removed with its key.' }) } catch (e) { setMessage({ tone: 'danger', text: errorMessage(e) }) }
  }

  return (
    <Dialog title="AI providers" onClose={close} className="wide" footer={<button className="btn primary" onClick={close}>Done</button>}>
      <div className="providers">
        <div>
          <ul className="plist" aria-label="Saved providers">
            {providers.map((p) => (
              <li key={p.id}><button className="btn ghost" aria-current={selected?.id === p.id} onClick={() => pick(p)}>{p.name}{p.isLocal ? ' (local)' : ''}</button></li>
            ))}
          </ul>
          {providersLoaded && providers.length === 0 && <p className="muted">No provider yet. Your key stays in the system keychain and is never shown again.</p>}
          <button className="btn" onClick={() => pick(null)}>Add provider</button>
        </div>
        {draft ? (
          <form className="form-grid" noValidate onSubmit={(e) => { e.preventDefault(); void save() }} aria-label="Provider settings">
            <div className="field"><label htmlFor="pv-name">Name</label>
              <input id="pv-name" className="input" value={draft.name} onChange={(e) => edit('name', e.target.value)} aria-invalid={nameError ? true : undefined} />
              {nameError && <span className="field-error">{nameError}</span>}
            </div>
            <div className="field"><label htmlFor="pv-kind">Kind</label>
              <select id="pv-kind" className="input" value={draft.kind} disabled={selected !== null} onChange={(e) => { const k = KINDS.find((x) => x.id === e.target.value); if (k) setDraft({ ...draft, kind: k.id, baseUrl: k.baseUrl }) }}>
                {KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}
              </select>
            </div>
            <div className="field wide"><label htmlFor="pv-url">Base URL</label>
              <input id="pv-url" className="input" value={draft.baseUrl} onChange={(e) => edit('baseUrl', e.target.value)} placeholder="Leave empty for the vendor default" />
            </div>
            <div className="field"><label htmlFor="pv-model">Default model</label>
              <input id="pv-model" className="input" list="pv-models" value={draft.defaultModel} onChange={(e) => edit('defaultModel', e.target.value)} />
              <datalist id="pv-models">{(test?.models ?? []).map((m) => <option key={m} value={m} />)}</datalist>
            </div>
            <div className="field"><label htmlFor="pv-key">API key (write-only)</label>
              <input id="pv-key" className="input" type="password" autoComplete="new-password" value={draft.apiKey} disabled={draft.clearKey}
                placeholder={selected?.hasKey ? 'A key is stored. Type to replace it.' : 'Paste the key'} onChange={(e) => edit('apiKey', e.target.value)} />
              {selected?.hasKey && <label className="check"><input type="checkbox" checked={draft.clearKey} onChange={(e) => edit('clearKey', e.target.checked)} /> Remove the stored key</label>}
            </div>
            <div className="wide actions">
              <button type="submit" className="btn primary" disabled={busy}>Save provider</button>
              <button type="button" className="btn" disabled={busy} onClick={() => void runTest()}>Test connection</button>
              {selected && <button type="button" className="btn danger" disabled={busy} onClick={() => void remove()}>Delete</button>}
            </div>
            {message && <p className={`banner ${message.tone === 'danger' ? 'danger' : ''} wide`} role={message.tone === 'danger' ? 'alert' : 'status'} data-testid="provider-message">{message.text}</p>}
            {test && test.models.length > 0 && <p className="wide muted" data-testid="provider-models">Models: {test.models.join(', ')}</p>}
          </form>
        ) : <EmptyState title="Pick a provider or add one" hint="Models run where you point them: a local server keeps prompts on this machine." />}
      </div>
    </Dialog>
  )
}

/** The exact text that went to the model for one answer. */
export function SentDialog({ messageId }: { messageId: string }) {
  const close = useUi((s) => s.closeDialog)
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'ok'; text: string } | { kind: 'error'; message: string }>({ kind: 'loading' })
  useEffect(() => {
    let live = true
    getApi().getSentContext(messageId).then(
      (text) => { if (live) setState({ kind: 'ok', text }) },
      (e: unknown) => { if (live) setState({ kind: 'error', message: errorMessage(e) }) })
    return () => { live = false }
  }, [messageId])
  return (
    <Dialog title="What was sent to the model" onClose={close} className="wide" footer={<button className="btn primary" onClick={close}>Close</button>}>
      <p className="muted">This is the exact text of the request for this answer, after redaction.</p>
      {state.kind === 'loading' && <div className="skeleton" role="status" aria-label="Loading" />}
      {state.kind === 'error' && <p className="banner warn" role="alert">{state.message}</p>}
      {state.kind === 'ok' && <pre className="mono sent" data-testid="sent-text" tabIndex={0}>{state.text}</pre>}
    </Dialog>
  )
}

/** Every statement an agent or an MCP client wants to run, newest first. */
export function ApprovalsDialog() {
  const close = useUi((s) => s.closeDialog)
  const { items, loaded, load } = useApprovals()
  useEffect(() => { void load() }, [load])
  return (
    <Dialog title="Approvals" onClose={close} className="wide" footer={<button className="btn primary" onClick={close}>Close</button>}>
      {!loaded ? <div className="skeleton" role="status" aria-label="Loading" /> : items.length === 0
        ? <EmptyState title="Nothing waiting" hint="When an agent wants to run a write, it shows up here and in the chat. It never runs without your approval." />
        : <ul className="alist" aria-label="Approval requests">{items.map((a) => <li key={a.id}><ApprovalCard approval={a} /></li>)}</ul>}
    </Dialog>
  )
}
