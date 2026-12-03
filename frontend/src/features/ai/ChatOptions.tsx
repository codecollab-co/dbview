import { useEffect, useRef, useState } from 'react'
import { Bot, ChevronDown, Cpu, Database, MessageSquare } from 'lucide-react'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { useAi } from '../../state/ai'
import { useConnections } from '../../state/connections'
import { useCurrentConnectionId } from '../../state/currentConnection'
import { useUi } from '../../state/ui'

type Which = 'connection' | 'model' | 'mode'
type Open = { readonly which: Which; readonly x: number; readonly y: number }

const MODE_TEXT = { chat: 'Chat: proposes SQL, never runs it', agent: 'Agent: reads, and asks before writing' } as const

/** One compact strip of three menu buttons: the connection the model may look at, the provider and model, and the mode. The side panel and the full-page chat show the same strip. */
export function ChatOptions({ className }: { className: string }) {
  const ai = useAi()
  const connections = useConnections((s) => s.items)
  const current = useCurrentConnectionId()
  const openDialog = useUi((s) => s.openDialog)
  const [open, setOpen] = useState<Open | null>(null)
  const chips = useRef<Partial<Record<Which, HTMLButtonElement | null>>>({})
  // A chat starts on the connection the person is working in; choosing "No connection" afterwards stays.
  useEffect(() => { if (current && useAi.getState().connection === '') useAi.getState().set({ connection: current }) }, [current])

  const connectionName = connections.find((c) => c.id === ai.connection)?.name ?? 'No connection'
  const provider = ai.providers.find((p) => p.id === ai.providerId)
  const modelText = ai.model || provider?.defaultModel || provider?.name || 'Model'

  const items = (which: Which): readonly MenuItem[] => {
    if (which === 'connection') {
      return [
        { kind: 'item', label: 'No connection', checked: ai.connection === '', onSelect: () => ai.set({ connection: '' }) },
        ...connections.map((c): MenuItem => ({ kind: 'item', label: c.name, checked: c.id === ai.connection, onSelect: () => ai.set({ connection: c.id }) })),
      ]
    }
    if (which === 'mode') return (['chat', 'agent'] as const).map((m): MenuItem => ({ kind: 'item', label: MODE_TEXT[m], checked: ai.mode === m, onSelect: () => ai.set({ mode: m }) }))
    return [
      ...ai.providers.map((p): MenuItem => ({ kind: 'item', label: p.name, checked: p.id === ai.providerId, onSelect: () => ai.set({ providerId: p.id }) })),
      { kind: 'separator' },
      {
        kind: 'item', label: `Model: ${modelText}…`, onSelect: () => openDialog({
          kind: 'prompt', title: 'Model', label: 'Model name', initial: ai.model, action: 'Use', optional: true,
          hint: provider ? `Leave empty for ${provider.defaultModel || 'the provider default'}.` : undefined,
          onSubmit: (v) => { ai.set({ model: v || provider?.defaultModel || '' }); return null },
        }),
      },
    ]
  }
  const toggle = (which: Which) => (e: React.MouseEvent<HTMLButtonElement>) => {
    if (open?.which === which) { setOpen(null); return }
    const b = e.currentTarget.getBoundingClientRect()
    setOpen({ which, x: b.left, y: b.bottom + 2 })
  }
  const close = () => { const w = open?.which; setOpen(null); if (w) chips.current[w]?.focus() }
  const chip = (which: Which, icon: React.ReactNode, label: string, text: string, tip: string) => (
    <button key={which} ref={(el) => { chips.current[which] = el }} type="button" className="btn aichip" aria-haspopup="menu" aria-expanded={open?.which === which}
      aria-label={`${label}: ${text}`} title={tip} onClick={toggle(which)}>
      {icon}<span>{text}</span><ChevronDown size={12} aria-hidden />
    </button>
  )
  return (
    <div className={className} role="group" aria-label="Chat settings">
      {chip('connection', <Database size={14} aria-hidden />, 'Connection', connectionName, 'The connection the model may look at')}
      {chip('model', <Cpu size={14} aria-hidden />, 'Model', modelText, `Provider: ${provider?.name ?? 'none'}. Pick the provider or set the model.`)}
      {chip('mode', ai.mode === 'agent' ? <Bot size={14} aria-hidden /> : <MessageSquare size={14} aria-hidden />, 'Mode', ai.mode === 'agent' ? 'Agent' : 'Chat', MODE_TEXT[ai.mode])}
      {open && <ContextMenu x={open.x} y={open.y} label={open.which === 'connection' ? 'Connection' : open.which === 'model' ? 'Provider and model' : 'Mode'} items={items(open.which)} onClose={close} />}
    </div>
  )
}
