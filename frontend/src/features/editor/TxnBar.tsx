import { Check, Undo2 } from 'lucide-react'
import { holdsWork } from '../../state/txn'
import type { useTxnControls } from './txnControls'

/** What a console shows while a manual transaction is on: its state and Commit and Rollback. Switching it on and Begin are in the console's settings menu. */
export function TxnBar({ ctl }: { ctl: ReturnType<typeof useTxnControls> }) {
  const { txn, call, manual, open } = ctl
  if (!manual && !open) return null
  return (
    <div className="txnbar" role="group" aria-label="Transaction">
      {open
        ? (
          <>
            <span className={`badge ${txn?.aborted ? 'danger' : 'warn'}`} role="status" data-testid="txn-open">
              {txn?.aborted ? 'Transaction failed: roll back' : `Transaction open · ${txn?.statements ?? 0} statement${txn?.statements === 1 ? '' : 's'}`}
            </span>
            <button className="btn ghost" disabled={txn?.aborted} onClick={() => void call('commit')}><Check size={12} aria-hidden /> Commit</button>
            <button className="btn ghost" onClick={() => void call('rollback')}><Undo2 size={12} aria-hidden /> Rollback</button>
          </>
        )
        : <span className="badge warn" role="status">Manual transaction</span>}
      {holdsWork(txn) && <span className="muted" role="note">Closing this tab rolls the transaction back.</span>}
    </div>
  )
}
