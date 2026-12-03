// Plugs the full-page chat into the shell: a rail item, the tab view and a palette command. Imported for its effect by AiPanel.tsx, which the shell mounts.
import { MessagesSquare } from 'lucide-react'
import { registerCommand } from '../../app/keys'
import { registerRailItem, registerView } from '../../app/registry'
import { useWorkspace } from '../../state/workspace'
import { AiWorkspace } from './AiWorkspace'

/** The tab is a singleton: open it, or switch to it. */
const openChatPage = (): void => { useWorkspace.getState().openView({ view: 'ai-chat', title: 'Chat' }) }

registerView('ai-chat', AiWorkspace)
registerRailItem({ id: 'ai-chat', label: 'Chat', icon: MessagesSquare, order: 410, run: openChatPage })
registerCommand({ id: 'ai.chatPage', title: 'Open the chat page', run: openChatPage })
