import { useEffect, useState } from 'react'
import { Dialog } from '../../components/Dialog'
import { ErrorState } from '../../components/States'
import { errorMessage } from '../../api/types'
import type { CommitOutcome, EditPreview } from '../../api/work'
import { useUi } from '../../state/ui'
import type { EditModel } from './editModel'

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly preview: EditPreview }

const STATUS_TEXT = { ok: 'ready', missing: 'row not found', ambiguous: 'matches more than one row' } as const

/** The exact SQL of every staged change with how many rows it will touch; Commit writes them all in one transaction. */
export function PreviewDialog({ edit, onClose }: { edit: EditModel; onClose: () => void }) {
  const toast = useUi((s) => s.toast)
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [outcome, setOutcome] = useState<CommitOutcome | null>(null)
  useEffect(() => {
    let live = true
    edit.preview().then((preview) => { if (live) setLoad({ kind: 'ready', preview }) }, (e: unknown) => { if (live) setLoad({ kind: 'error', message: errorMessage(e) }) })
    return () => { live = false }
  }, [edit])

  const commit = async (confirm: boolean) => {
    try {
      const out = await edit.commit(confirm)
      if (out.committed) { toast(`Committed ${out.rows.length} change${out.rows.length === 1 ? '' : 's'}`); onClose() } else setOutcome(out)
    } catch (e) { toast(errorMessage(e), 'danger') }
  }
  const ready = load.kind === 'ready' ? load.preview : null
  const blocked = ready?.verdict === 'block'
  return (
    <Dialog title="Preview changes" onClose={onClose} className="preview-dialog" footer={<>
      <button className="btn" onClick={onClose}>{outcome ? 'Close' : 'Cancel'}</button>
      {!outcome && <button className="btn primary" autoFocus disabled={!ready?.ready || blocked || edit.busy} onClick={() => void commit(ready?.verdict === 'needs-approval')}>{ready?.verdict === 'needs-approval' ? 'Approve and commit' : 'Commit'}</button>}
    </>}>
      {load.kind === 'loading' && <div className="skeleton" role="status" aria-label="Loading the preview" style={{ height: 60 }} />}
      {load.kind === 'error' && <ErrorState error={{ message: load.message }} />}
      {ready && (
        <>
          {ready.verdict === 'block' && <p className="banner danger" role="alert">{ready.reason || 'This connection does not allow these changes.'}</p>}
          {ready.verdict === 'needs-approval' && <p className="banner warn" role="status">{ready.reason || 'This connection asks before it writes.'} Committing here is the approval.</p>}
          {ready.warnings.map((w) => <p key={w} className="banner warn" role="status">{w}</p>)}
          <ol className="preview-list" aria-label="Changes to write">
            {ready.rows.map((r) => (
              <li key={r.change} data-status={r.status}>
                <div className="preview-head">
                  <strong>{r.op}</strong>
                  <span className={r.status === 'ok' ? 'muted' : 'bad'}>{STATUS_TEXT[r.status]}</span>
                  {r.matches !== null && <span className="muted" data-testid="preview-matches">{r.matches} of {r.expect} row{r.expect === 1 ? '' : 's'} match</span>}
                </div>
                <pre className="mono" data-testid="preview-sql">{r.display || r.sql}</pre>
                {r.message && <span className="muted">{r.message}</span>}
              </li>
            ))}
          </ol>
        </>
      )}
      {outcome && (
        <div role="alert" data-testid="commit-outcome">
          <p className="banner danger">Nothing was written. {outcome.error?.message ?? 'A change failed, so the whole transaction was rolled back.'}</p>
          <ul className="preview-list" aria-label="Result of each change">
            {outcome.rows.map((r) => (
              <li key={r.change} data-status={r.status}>
                <strong>{r.op}</strong> {r.status}{r.error ? ` · ${r.error.code}: ${r.error.message}` : ''}
              </li>
            ))}
          </ul>
        </div>
      )}
    </Dialog>
  )
}
