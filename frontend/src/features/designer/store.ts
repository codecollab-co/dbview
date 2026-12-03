import { create } from 'zustand'
import type { PlanRequest } from '../../app/registry'
import type { ConnectionId } from '../../api/types'

export type DefinitionKind = 'view' | 'function' | 'procedure' | 'trigger'
export type DefinitionRequest = {
  readonly connectionId: ConnectionId
  readonly kind: DefinitionKind
  readonly database?: string
  readonly schema: string
  /** Empty with `create`: the person names it. */
  readonly name: string
  readonly arguments?: string
  readonly onTable?: string
  readonly create?: boolean
  /** Open in the read-only viewer first; "Edit as SQL" there moves on to the plan dialog. */
  readonly view?: boolean
}

export type DdlDialog =
  | { readonly kind: 'none' }
  | { readonly kind: 'plan'; readonly req: PlanRequest }
  | { readonly kind: 'definition'; readonly req: DefinitionRequest }

type DdlState = { readonly dialog: DdlDialog; readonly open: (d: DdlDialog) => void; readonly close: () => void }
export const useDdl = create<DdlState>((set) => ({ dialog: { kind: 'none' }, open: (dialog) => set({ dialog }), close: () => set({ dialog: { kind: 'none' } }) }))
