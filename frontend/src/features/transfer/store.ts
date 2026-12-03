import { create } from 'zustand'
import type { ConnectionId, ObjectRef } from '../../api/types'
import type { FormatId } from './model'

export type ExportSource =
  | { readonly kind: 'table'; readonly ref: ObjectRef }
  /** A SELECT: the editor's text or the query behind a result. */
  | { readonly kind: 'sql'; readonly sql: string; readonly label: string; readonly catalog?: string; readonly schema?: string }

export type TransferDialog =
  | { readonly kind: 'none' }
  | { readonly kind: 'export'; readonly connectionId: ConnectionId; readonly source: ExportSource; /** The format the result's Export menu picked. */ readonly format?: FormatId }
  | { readonly kind: 'import'; readonly connectionId: ConnectionId; readonly table: ObjectRef | null; readonly path?: string }
  | { readonly kind: 'generate'; readonly connectionId: ConnectionId; readonly table: ObjectRef }
  | { readonly kind: 'run-file'; readonly connectionId: ConnectionId; readonly schema?: string }

type TransferState = { readonly dialog: TransferDialog; readonly open: (d: TransferDialog) => void; readonly close: () => void }
export const useTransfer = create<TransferState>((set) => ({ dialog: { kind: 'none' }, open: (dialog) => set({ dialog }), close: () => set({ dialog: { kind: 'none' } }) }))
