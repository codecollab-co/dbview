// Manual transaction state of console sessions, kept in step by the core's txn.state and txn.rolledback events.
import { create } from 'zustand'
import { errorMessage, type SessionId } from '../api/types'
import type { TxnStatus } from '../api/work'
import { getApi } from './api'
import { useUi } from './ui'

type TxnState = {
  readonly bySession: Readonly<Record<string, TxnStatus>>
  readonly set: (id: SessionId, s: TxnStatus) => void
  readonly forget: (id: SessionId) => void
}

export const useTxn = create<TxnState>((set) => ({
  bySession: {},
  set: (id, s) => set((st) => ({ bySession: { ...st.bySession, [id]: s } })),
  forget: (id) => set((st) => ({ bySession: Object.fromEntries(Object.entries(st.bySession).filter(([k]) => k !== id)) })),
}))

export const txnOf = (s: Readonly<Record<string, TxnStatus>>, id: SessionId | null | undefined): TxnStatus | undefined => (id ? s[id] : undefined)

/** A transaction that holds work: open with at least one statement, or aborted. */
export const holdsWork = (t: TxnStatus | undefined): boolean => t !== undefined && t.open && (t.statements > 0 || t.aborted)

type Op = 'setManual' | 'begin' | 'commit' | 'rollback'
/** Runs one transaction call on a console session; the answer also arrives as txn.state, this just applies it at once. */
export async function txnCall(op: Op, id: SessionId, manual = true): Promise<boolean> {
  const w = getApi().work
  try {
    const st = op === 'setManual' ? await w.txnSetManual(id, manual) : op === 'begin' ? await w.txnBegin(id) : op === 'commit' ? await w.txnCommit(id) : await w.txnRollback(id)
    useTxn.getState().set(id, st)
    return true
  } catch (e) {
    useUi.getState().toast(errorMessage(e), 'danger')
    return false
  }
}
