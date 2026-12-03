import { useEffect, useId, useState } from 'react'
import { erDiffApi, type SavedDiagram } from '../../api/erdiff'
import { errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { ErrorState, Skeleton } from '../../components/States'

/** Asks for a name and calls `save`; a refused name (already used) is shown in the dialog and the person can try another. */
export function SaveDiagramDialog({ initial, save, onClose }: { initial: string; save: (name: string) => Promise<void>; onClose: () => void }) {
  const [name, setName] = useState(initial)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const submit = async (): Promise<void> => {
    setBusy(true); setError(null)
    try { await save(name.trim()); onClose() } catch (e) { setError(errorMessage(e)); setBusy(false) }
  }
  return (
    <Dialog title="Save diagram" onClose={onClose} footer={<>
      <button className="btn" onClick={onClose}>Cancel</button>
      <button className="btn primary" disabled={busy || name.trim() === ''} onClick={() => void submit()}>Save diagram</button>
    </>}>
      <form className="field" onSubmit={(e) => { e.preventDefault(); if (name.trim() !== '' && !busy) void submit() }}>
        <label htmlFor={id}>Name</label>
        <input id={id} className="input" value={name} autoFocus aria-invalid={error !== null} aria-describedby={error ? `${id}-e` : undefined} onChange={(e) => setName(e.target.value)} />
        {error && <span id={`${id}-e`} role="alert" className="field-error">{error}</span>}
        <span className="muted">Saves which tables are shown, where they are, which are collapsed and the zoom.</span>
      </form>
    </Dialog>
  )
}

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: unknown } | { readonly kind: 'ready'; readonly items: readonly SavedDiagram[] }

/** The saved diagrams of one connection: open or delete. */
export function OpenDiagramDialog({ connectionId, open, onClose }: { connectionId: string; open: (d: SavedDiagram) => void; onClose: () => void }) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [confirm, setConfirm] = useState<string | null>(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setLoad({ kind: 'loading' })
    void erDiffApi().then((a) => a.listDiagrams(connectionId)).then((items) => { if (live) setLoad({ kind: 'ready', items }) }, (error: unknown) => { if (live) setLoad({ kind: 'error', error }) })
    return () => { live = false }
  }, [connectionId, tick])
  const remove = async (d: SavedDiagram): Promise<void> => {
    try { await (await erDiffApi()).deleteDiagram(d.id); setConfirm(null); setTick((n) => n + 1) } catch (error) { setLoad({ kind: 'error', error }) }
  }
  return (
    <Dialog title="Open diagram" onClose={onClose} footer={<button className="btn" onClick={onClose}>Close</button>}>
      {load.kind === 'loading' && <Skeleton rows={3} />}
      {load.kind === 'error' && <ErrorState error={{ message: errorMessage(load.error) }} onRetry={() => setTick((n) => n + 1)} />}
      {load.kind === 'ready' && load.items.length === 0 && <p className="muted" data-testid="er-no-saved">No saved diagrams for this connection yet. Use Save in the toolbar to keep this one.</p>}
      {load.kind === 'ready' && load.items.length > 0 && (
        <ul className="er-saved" aria-label="Saved diagrams">
          {load.items.map((d) => (
            <li key={d.id}>
              <span className="er-saved-name">{d.name}<span className="muted"> · {d.schema || 'default schema'} · {new Date(d.updatedAt).toLocaleString()}</span></span>
              <button className="btn" onClick={() => { open(d); onClose() }} aria-label={`Open ${d.name}`}>Open</button>
              {confirm === d.id
                ? <button className="btn danger" onClick={() => void remove(d)} aria-label={`Confirm delete ${d.name}`}>Delete {d.name}</button>
                : <button className="btn ghost" onClick={() => setConfirm(d.id)} aria-label={`Delete ${d.name}`}>Delete</button>}
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}
