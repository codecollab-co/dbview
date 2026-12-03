import { useState } from 'react'
import { History, Pencil, Plus, Settings2 } from 'lucide-react'
import { useBinding, withHint } from '../../app/keys'
import { useAi } from '../../state/ai'
import { useUi } from '../../state/ui'
import { ChatBody, HistoryView } from './AiChat'
import { useRenameChat } from './useRenameChat'
import './register'

export function AiPanel() {
  const ai = useAi()
  const [view, setView] = useState<'chat' | 'history'>('chat')
  const openDialog = useUi((s) => s.openDialog)
  const renameChat = useRenameChat()
  const newChatKey = useBinding('ai.newChat')

  return (
    <aside className="aipanel" aria-label="AI assistant">
      <header>
        <h2>AI</h2>
        <span style={{ flex: 1 }} />
        {ai.chatId && <button className="btn ghost icon" aria-label="Rename chat" title="Rename chat" onClick={() => renameChat(ai.chatId ?? '', '')}><Pencil size={16} /></button>}
        <button className="btn ghost icon" aria-label="New chat" title={withHint('New chat', newChatKey)} onClick={() => { ai.newChat(); setView('chat') }}><Plus size={16} /></button>
        <button className="btn ghost icon" aria-label="Chat history" title="Chat history" aria-pressed={view === 'history'} onClick={() => setView(view === 'chat' ? 'history' : 'chat')}><History size={16} /></button>
        <button className="btn ghost icon" aria-label="AI providers" title="AI providers" onClick={() => openDialog({ kind: 'ai-providers' })}><Settings2 size={16} /></button>
      </header>
      {view === 'history' ? <HistoryView onOpen={(c) => { void ai.openChat(c).then(() => setView('chat')) }} /> : <ChatBody optionsClass="aiopts" />}
    </aside>
  )
}
