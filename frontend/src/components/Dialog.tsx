import { useEffect, useId, useRef } from 'react'

export type DialogProps = {
  title: string
  onClose: () => void
  children: React.ReactNode
  footer?: React.ReactNode
  className?: string
  /** Hides the visible title (palette) but keeps it for screen readers. */
  hideTitle?: boolean
}

/** Native modal dialog: focus trap, Esc, inert page and focus return come from the browser. */
export function Dialog({ title, onClose, children, footer, className = '', hideTitle }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  useEffect(() => {
    const el = ref.current
    if (el && !el.open) el.showModal()
    return () => { if (el?.open) el.close() }
  }, [])
  return (
    <dialog ref={ref} className={`dlg ${className}`} aria-labelledby={titleId} onCancel={(e) => { e.preventDefault(); onClose() }}
      onMouseDown={(e) => { if (e.target === ref.current) onClose() }}>
      <div className={hideTitle ? 'sr-only' : 'dlg-head'}><h2 id={titleId}>{title}</h2></div>
      <div className={hideTitle ? '' : 'dlg-body'}>{children}</div>
      {footer && <div className="dlg-foot">{footer}</div>}
    </dialog>
  )
}
