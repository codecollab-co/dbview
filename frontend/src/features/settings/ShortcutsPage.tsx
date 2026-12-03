import { useCallback, useEffect, useMemo, useState } from 'react'
import type { ShortcutEntry } from '../../api/nav'
import { ErrorCode, errorMessage, isCoreError } from '../../api/types'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { bindingText, chordOfEvent, commands, formatBinding, recording, useKeys } from '../../app/keys'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly rows: readonly ShortcutEntry[] }
type Pending = { readonly id: string; readonly binding: string; readonly owner: string }
const SCOPE_TEXT = { global: 'Everywhere', workspace: 'Explorer', editor: 'Editor', results: 'Results' } as const

/** The 42 rebindable commands: press the new keys, see a conflict named, replace or cancel, reset one or all. */
export function ShortcutsPage() {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [text, setText] = useState('')
  const [recordingId, setRecordingId] = useState<string | null>(null)
  const [pending, setPending] = useState<Pending | null>(null)
  const [error, setError] = useState('')
  const toast = useUi((s) => s.toast)
  const [confirmAll, setConfirmAll] = useState(false)
  const apply = useCallback((rows: readonly ShortcutEntry[]) => { setLoad({ kind: 'ready', rows }); useKeys.getState().setEntries(rows) }, [])
  const reload = useCallback(() => { getApi().nav.listShortcuts().then(apply, (e: unknown) => setLoad({ kind: 'error', message: errorMessage(e) })) }, [apply])
  useEffect(() => { reload() }, [reload])

  const assign = useCallback(async (id: string, binding: string, force: boolean) => {
    try {
      const r = await getApi().nav.setShortcut(id, binding, force)
      setPending(null); setError('')
      const rows = await getApi().nav.listShortcuts()
      apply(rows)
      if (r.unbound.length > 0) toast(`Removed the shortcut of ${r.unbound.map((u) => rows.find((x) => x.id === u)?.title ?? u).join(', ')}`)
    } catch (e) {
      if (isCoreError(e) && e.code === ErrorCode.Conflict && binding !== '') setPending({ id, binding, owner: e.message })
      else { setPending(null); setError(errorMessage(e)) }
    }
  }, [apply, toast])

  useEffect(() => {
    if (!recordingId) return
    recording.on = true
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault(); e.stopPropagation()
      if (e.key === 'Escape' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) { setRecordingId(null); return }
      const chord = chordOfEvent(e)
      if (!chord) return
      setRecordingId(null)
      void assign(recordingId, bindingText(chord), false)
    }
    window.addEventListener('keydown', onKey, true)
    return () => { window.removeEventListener('keydown', onKey, true); recording.on = false }
  }, [recordingId, assign])

  const known = useMemo(() => new Set(commands.map((c) => c.id)), [])
  if (load.kind === 'loading') return <Skeleton rows={8} />
  if (load.kind === 'error') return <ErrorState error={{ message: 'Could not load the shortcuts', hint: load.message }} onRetry={reload} />
  const q = text.trim().toLowerCase()
  // A shortcut for a command this build does not have would do nothing, so it is not listed.
  const hidden = load.rows.filter((r) => !known.has(r.id)).length
  const rows = load.rows.filter((r) => known.has(r.id)).filter((r) => !q || r.title.toLowerCase().includes(q) || r.binding.toLowerCase().includes(q) || formatBinding(r.binding).toLowerCase().includes(q))
  const reset = (id?: string) => { void getApi().nav.resetShortcuts(id).then(apply, (e: unknown) => setError(errorMessage(e))) }
  return (
    <div>
      <div style={{ display: 'flex', gap: 8, marginBottom: 8 }}>
        <label className="sr-only" htmlFor="sc-search">Search shortcuts</label>
        <input id="sc-search" className="input" placeholder="Search commands or keys…" value={text} onChange={(e) => setText(e.target.value)} style={{ flex: 1 }} />
        <button className="btn" onClick={() => setConfirmAll(true)}>Reset all</button>
      </div>
      {confirmAll && (
        <p className="banner warn" role="alert">
          <span style={{ flex: 1 }}>Every shortcut goes back to its default.</span>
          <button className="btn danger" onClick={() => { setConfirmAll(false); reset() }}>Reset all shortcuts</button>
          <button className="btn" onClick={() => setConfirmAll(false)}>Cancel</button>
        </p>
      )}
      {error && <p className="banner danger" role="alert">{error}</p>}
      {pending && (
        <p className="banner warn" role="alert" data-testid="shortcut-conflict">
          <span style={{ flex: 1 }}>{pending.owner}</span>
          <button className="btn danger" onClick={() => void assign(pending.id, pending.binding, true)}>Replace</button>
          <button className="btn" onClick={() => setPending(null)}>Cancel</button>
        </p>
      )}
      {rows.length === 0 ? <EmptyState title="No shortcut matches" hint="Try another word or key." /> : (
        <table className="sc-table" aria-label="Keyboard shortcuts">
          <thead><tr><th scope="col">Command</th><th scope="col">Where</th><th scope="col">Shortcut</th><th scope="col"><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} data-testid="shortcut-row" data-id={r.id}>
                <td>{r.title}</td>
                <td className="muted">{SCOPE_TEXT[r.scope]}</td>
                <td>{recordingId === r.id ? <em role="status">Press the new keys, Esc to cancel</em> : r.binding ? <kbd>{formatBinding(r.binding)}</kbd> : <span className="muted">None</span>}{r.custom && <span className="muted"> · changed</span>}</td>
                <td style={{ whiteSpace: 'nowrap', textAlign: 'right' }}>
                  <button className="btn ghost" aria-label={`Change shortcut of ${r.title}`} onClick={() => { setPending(null); setError(''); setRecordingId(r.id) }}>Change</button>
                  {r.binding !== '' && <button className="btn ghost" aria-label={`Remove shortcut of ${r.title}`} onClick={() => void assign(r.id, '', false)}>Remove</button>}
                  {r.custom && <button className="btn ghost" aria-label={`Reset shortcut of ${r.title}`} onClick={() => reset(r.id)}>Reset</button>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {hidden > 0 && <p className="muted" style={{ fontSize: 12 }} data-testid="shortcut-hidden" data-count={hidden}>{hidden} more shortcuts belong to features that are not in this build, so they are not listed.</p>}
    </div>
  )
}
