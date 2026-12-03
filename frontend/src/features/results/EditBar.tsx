import { useState } from 'react'
import { X } from 'lucide-react'
import type { SessionId } from '../../api/types'
import { useTxn } from '../../state/txn'
import { describe } from './editLogic'
import type { EditModel } from './editModel'
import type { ResultModel } from './resultModel'

export type EditBarProps = { model: ResultModel; edit: EditModel; sessionId: SessionId | null; onClose: () => void; onReload: () => void }

/**
 * What the toolbar cannot say while rows are being edited: opening, why editing is blocked, the key in use, a failed write and the
 * list of pending changes. The buttons (add, delete, revert, preview, submit) are in the result toolbar; with nothing to say this renders nothing.
 */
export function EditBar({ model, edit, sessionId, onClose, onReload }: EditBarProps) {
  const txn = useTxn((s) => (sessionId ? s.bySession[sessionId] : undefined))
  if (edit.phase.kind === 'opening') return <div className="banner" role="status" data-testid="edit-bar">Opening the table for editing…</div>
  if (edit.phase.kind === 'blocked') {
    return (
      <div className="banner warn" role="alert" data-testid="edit-blocked">
        <span><strong>Editing is not available.</strong> {edit.phase.reason}{edit.phase.hint ? ` ${edit.phase.hint}` : ''}</span>
        <span style={{ flex: 1 }} />
        <button className="btn" onClick={onClose}>Close</button>
      </div>
    )
  }
  const info = edit.info
  const n = edit.staged.length
  const inTxn = txn?.open === true
  return (
    <div className="editbar" data-testid="edit-bar">
      {(n > 0 || inTxn || edit.undoStack.length > 0 || edit.redoStack.length > 0) && (
        <div className="rbar editnote" role="group" aria-label="Pending changes">
          <strong data-testid="edit-summary" role="status">{n === 0 ? 'No changes' : `${n} pending`}</strong>
          <span className="muted">{info && info.keyColumns.length > 0 ? `Rows are found by ${info.keyColumns.join(', ')} (${info.keySource})` : 'No key'}</span>
          {inTxn && <span className="muted" data-testid="edit-txn">{`This console has a transaction open (${txn?.statements} statement${txn?.statements === 1 ? '' : 's'}); these edits are written separately.`}</span>}
          <span style={{ flex: 1 }} />
          <button className="btn ghost" disabled={edit.undoStack.length === 0 || edit.busy} onClick={() => void edit.undo()}>Undo</button>
          <button className="btn ghost" disabled={edit.redoStack.length === 0 || edit.busy} onClick={() => void edit.redo()}>Redo</button>
        </div>
      )}
      {edit.error && (
        <div className="banner danger" role="alert" data-testid="edit-error">
          <span>{edit.error}</span>
          <span style={{ flex: 1 }} />
          {edit.failed.size > 0 && <button className="btn" onClick={() => void edit.dropFailed()}>Remove the failed changes</button>}
          <button className="btn" onClick={onReload}>Reload the data</button>
        </div>
      )}
      {info?.readOnlyReason && <KeyPicker edit={edit} />}
      {info && info.risk && <p className="banner warn" role="status">{info.risk}</p>}
      {edit.info?.warnings.map((w) => <p key={w} className="banner warn" role="status">{w}</p>)}
      {n > 0 && (
        <details className="changes">
          <summary>Changes ({n})</summary>
          <ol aria-label="Staged changes">
            {edit.staged.map((s, i) => (
              <li key={i} data-failed={edit.failed.has(i) || undefined}>
                <span>{describe(s, model.columns)}</span>
                {edit.failed.get(i) && <span className="bad"> · {edit.failed.get(i)}</span>}
                <button className="btn ghost icon" aria-label={`Remove change ${i + 1}`} onClick={() => void edit.removeAt(i)}><X size={12} /></button>
              </li>
            ))}
          </ol>
        </details>
      )}
    </div>
  )
}

/** A table without a primary or unique key: the person picks the columns that find a row, and accepts that they may match several. */
function KeyPicker({ edit }: { edit: EditModel }) {
  const [cols, setCols] = useState<ReadonlySet<string>>(new Set())
  const [risk, setRisk] = useState(false)
  const all = edit.info?.table.columns.map((c) => c.name) ?? []
  return (
    <div className="banner warn keypick" role="group" aria-label="Choose the key columns">
      <span>{edit.info?.readOnlyReason}</span>
      <span className="keypick-cols">
        {all.map((c) => (
          <label key={c}><input type="checkbox" checked={cols.has(c)} onChange={() => setCols((s) => { const n = new Set(s); if (n.has(c)) n.delete(c); else n.add(c); return n })} /> {c}</label>
        ))}
      </span>
      <label><input type="checkbox" checked={risk} onChange={(e) => setRisk(e.target.checked)} /> I know these columns may match more than one row</label>
      <button className="btn" disabled={cols.size === 0 || !risk} onClick={() => void edit.setKey([...cols], risk)}>Use these columns</button>
    </div>
  )
}
