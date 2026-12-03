// The editor of the console the person is working in, for things outside the console that write into it (the AI panel).
import type { EditorController } from '../features/editor/SqlEditor'

export type ActiveEditor = { readonly tabId: string; readonly controller: EditorController; readonly sql: () => string }
export const activeEditor: { current: ActiveEditor | null } = { current: null }
