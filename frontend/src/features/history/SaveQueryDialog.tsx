import { useId, useState } from 'react'
import { Dialog } from '../../components/Dialog'
import { useConnections } from '../../state/connections'
import { useSaved } from '../../state/saved'
import { useUi, type Dialog as DialogState } from '../../state/ui'

type Props = Extract<DialogState, { kind: 'save-query' }>

/** Save the console's SQL: a name, an optional folder, and for one connection or for every connection. A taken name asks before it overwrites. */
export function SaveQueryDialog({ d, onClose }: { d: Props; onClose: () => void }) {
  const conn = useConnections((s) => s.items.find((c) => c.id === d.connectionId))
  const toast = useUi((s) => s.toast)
  const [name, setName] = useState(d.query?.name ?? '')
  const [folder, setFolder] = useState(d.query?.folder ?? '')
  const [global, setGlobal] = useState(d.connectionId === null)
  const [error, setError] = useState('')
  const [clash, setClash] = useState(false)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const save = async (overwrite: boolean) => {
    setBusy(true)
    const r = await useSaved.getState().save({
      ...(d.query ? { id: d.query.id } : {}), name: name.trim(), sql: d.sql, ...(folder.trim() ? { folder: folder.trim() } : {}),
      ...(!global && d.connectionId ? { connectionId: d.connectionId } : {}), ...(overwrite ? { overwrite: true } : {}),
    })
    setBusy(false)
    if (r === null) { toast(`Saved ${name.trim()}`); onClose(); return }
    setError(r.error); setClash(r.exists)
  }
  return (
    <Dialog title={d.query ? 'Save query again' : 'Save query'} onClose={onClose} footer={<>
      <button className="btn" onClick={onClose}>Cancel</button>
      {clash && <button className="btn danger" disabled={busy} onClick={() => void save(true)}>Overwrite</button>}
      <button className="btn primary" disabled={busy || name.trim() === '' || d.sql.trim() === ''} onClick={() => void save(false)}>Save</button>
    </>}>
      <form className="form-grid" onSubmit={(e) => { e.preventDefault(); if (name.trim() !== '') void save(false) }}>
        <div className="field"><label htmlFor={`${id}-n`}>Name</label>
          <input id={`${id}-n`} className="input" autoFocus value={name} onChange={(e) => { setName(e.target.value); setError(''); setClash(false) }} /></div>
        <div className="field"><label htmlFor={`${id}-f`}>Folder (optional)</label>
          <input id={`${id}-f`} className="input" value={folder} onChange={(e) => { setFolder(e.target.value); setError(''); setClash(false) }} /></div>
        {d.connectionId && <label className="check"><input type="checkbox" checked={global} onChange={(e) => setGlobal(e.target.checked)} /> Available on every connection{conn && !global ? ` (otherwise only ${conn.name})` : ''}</label>}
        {d.sql.trim() === '' && <p className="field-error" role="alert">The console is empty, so there is nothing to save.</p>}
        {error && <p className="field-error" role="alert">{error}{clash ? ' Press Overwrite to replace it.' : ''}</p>}
      </form>
    </Dialog>
  )
}
