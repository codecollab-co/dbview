import { useEffect, useRef, type ComponentType } from 'react'

export type MenuItem =
  | {
    readonly kind: 'item'; readonly label: string; readonly onSelect: () => void; readonly danger?: boolean; readonly shortcut?: string
    /** Why the item cannot be used now: it stays visible, greyed, with this as its tooltip. */
    readonly disabled?: string
    /** A colour name (--swatch-<name>) drawn as a dot before the label. */
    readonly swatch?: string
    readonly checked?: boolean
    /** A small icon before the label. */
    readonly icon?: ComponentType<{ size?: number }>
  }
  | { readonly kind: 'separator' }

export type ContextMenuProps = { x: number; y: number; items: readonly MenuItem[]; onClose: () => void; label: string }

export function ContextMenu({ x, y, items, onClose, label }: ContextMenuProps) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>('[role^="menuitem"]')?.focus()
    const away = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) onClose() }
    window.addEventListener('mousedown', away)
    return () => window.removeEventListener('mousedown', away)
  }, [onClose])
  const onKey = (e: React.KeyboardEvent) => {
    const els = [...(ref.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])]
    const i = els.indexOf(document.activeElement as HTMLElement)
    if (e.key === 'ArrowDown') { e.preventDefault(); els[(i + 1) % els.length]?.focus() }
    else if (e.key === 'ArrowUp') { e.preventDefault(); els[(i - 1 + els.length) % els.length]?.focus() }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onClose() }
    else if (e.key === 'Tab') e.preventDefault()
  }
  const left = Math.min(x, window.innerWidth - 220)
  const top = Math.max(8, Math.min(y, window.innerHeight - items.length * 30 - 16))
  return (
    <div ref={ref} className="menu" role="menu" aria-label={label} style={{ left, top }} onKeyDown={onKey}>
      {items.map((it, i) => it.kind === 'separator'
        ? <hr key={i} />
        : <button key={it.label} role={it.checked === undefined ? 'menuitem' : 'menuitemradio'} aria-checked={it.checked} aria-disabled={it.disabled ? true : undefined} title={it.disabled}
            className={it.danger ? 'danger' : ''} onClick={() => { if (it.disabled) return; onClose(); it.onSelect() }}>
            <span>{it.icon && <it.icon size={14} />}{it.swatch && <span className="dot" style={{ background: `var(--swatch-${it.swatch})`, display: 'inline-block', marginRight: 8 }} aria-hidden />}{it.label}</span>{it.shortcut && <kbd>{it.shortcut}</kbd>}
          </button>)}
    </div>
  )
}
