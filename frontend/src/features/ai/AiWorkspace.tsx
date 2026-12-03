import { Plus, Settings2 } from 'lucide-react'
import { useBinding, withHint } from '../../app/keys'
import { useAi } from '../../state/ai'
import { useUi } from '../../state/ui'
import { ChatBody, HistoryView } from './AiChat'

/** The full-page chat: the chat list on the left, the conversation on the right. It uses the same store and the same pieces as the side panel, so a chat started in one is open in the other. */
export function AiWorkspace() {
  const ai = useAi()
  const openDialog = useUi((s) => s.openDialog)
  const newChatKey = useBinding('ai.newChat')
  return (
    <div className="aiws" aria-label="AI workspace" role="region">
      <aside className="aiws-side" aria-label="Chats">
        <div className="aiws-head">
          <h2>Chats</h2>
          <button className="btn ghost icon" aria-label="New chat" title={withHint('New chat', newChatKey)} onClick={() => ai.newChat()}><Plus size={16} /></button>
        </div>
        <HistoryView activeId={ai.chatId} onOpen={(c) => { void ai.openChat(c) }} />
      </aside>
      <section className="aiws-main" aria-label="Conversation">
        <header className="aiws-head">
          <h2>Chat</h2>
          <span style={{ flex: 1 }} />
          <button className="btn ghost icon" aria-label="AI providers" title="AI providers" onClick={() => openDialog({ kind: 'ai-providers' })}><Settings2 size={16} /></button>
        </header>
        <ChatBody optionsClass="aiws-opts" />
      </section>
    </div>
  )
}
