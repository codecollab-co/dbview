import { useRef } from 'react'

export type ResizerProps = {
  orientation: 'vertical' | 'horizontal'
  value: number
  min: number
  max: number
  label: string
  /** The value grows when the pointer moves in the positive direction (explorer) or negative (bottom panel). */
  invert?: boolean
  onChange: (v: number) => void
}

export function Resizer({ orientation, value, min, max, label, invert, onChange }: ResizerProps) {
  const start = useRef<{ p: number; v: number } | null>(null)
  const clamp = (v: number) => Math.min(max, Math.max(min, v))
  const horizontal = orientation === 'horizontal'
  return (
    <div
      className={`resizer ${horizontal ? 'h' : ''}`} role="separator" tabIndex={0} aria-label={label} aria-orientation={orientation}
      aria-valuenow={Math.round(value)} aria-valuemin={min} aria-valuemax={max}
      onPointerDown={(e) => { e.currentTarget.setPointerCapture(e.pointerId); start.current = { p: horizontal ? e.clientY : e.clientX, v: value } }}
      onPointerMove={(e) => {
        if (!start.current) return
        const d = (horizontal ? e.clientY : e.clientX) - start.current.p
        onChange(clamp(start.current.v + (invert ? -d : d)))
      }}
      onPointerUp={() => { start.current = null }}
      onKeyDown={(e) => {
        const step = e.shiftKey ? 40 : 10
        const grow = horizontal ? 'ArrowUp' : 'ArrowRight'
        const shrink = horizontal ? 'ArrowDown' : 'ArrowLeft'
        if (e.key === grow) { e.preventDefault(); onChange(clamp(value + step)) }
        else if (e.key === shrink) { e.preventDefault(); onChange(clamp(value - step)) }
      }}
    />
  )
}
