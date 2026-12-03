import { Plus } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { TypeList } from './TypeList'

/** The "+" of the explorer: a searchable list of database types. Picking one opens the connection form for it. */
export function NewConnectionMenu() {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState({ left: 0, top: 0 })
  const types = useConnections((s) => s.types)
  const openDialog = useUi((s) => s.openDialog)
  const box = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!open) return
    const away = (e: MouseEvent) => { if (!box.current?.contains(e.target as Node) && !button.current?.contains(e.target as Node)) setOpen(false) }
    window.addEventListener('mousedown', away)
    return () => window.removeEventListener('mousedown', away)
  }, [open])
  return (
    <span className="newconn">
      <button ref={button} className="btn ghost icon" aria-label="New connection" title="New connection" aria-expanded={open} aria-haspopup="true" onClick={() => { const r = button.current?.getBoundingClientRect(); if (r) setPos({ left: Math.max(8, Math.min(r.left, window.innerWidth - 316)), top: r.bottom + 4 }); setOpen(!open) }}><Plus size={16} /></button>
      {open && (
        <div ref={box} className="newconn-pop" role="group" aria-label="Choose a database type" style={pos} onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); setOpen(false); button.current?.focus() } }}>
          <TypeList types={types} onPick={(t) => { setOpen(false); openDialog({ kind: 'connection', editId: null, typeId: t.id }) }} />
        </div>
      )}
    </span>
  )
}
