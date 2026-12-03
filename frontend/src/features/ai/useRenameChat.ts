import { errorMessage } from '../../api/types'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'

/** Rename through the shared prompt dialog; `then` runs after a successful rename. */
export function useRenameChat(): (chatId: string, current: string, then?: () => void) => void {
  const openDialog = useUi((s) => s.openDialog)
  return (chatId, current, then) => openDialog({
    kind: 'prompt', title: 'Rename chat', label: 'Title', initial: current, action: 'Rename',
    onSubmit: async (v) => { try { await getApi().work.renameChat(chatId, v.trim()); then?.(); return null } catch (e) { return errorMessage(e) } },
  })
}
