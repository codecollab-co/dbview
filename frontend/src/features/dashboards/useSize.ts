import { useEffect, useRef, useState } from 'react'

export type Size = { readonly w: number; readonly h: number }

/** The content size of an element, kept up to date. Where ResizeObserver is missing (jsdom) it returns `fallback`. */
export function useSize<T extends HTMLElement>(fallback: Size = { w: 480, h: 280 }): readonly [React.RefObject<T | null>, Size] {
  const ref = useRef<T | null>(null)
  const [size, setSize] = useState<Size>(fallback)
  useEffect(() => {
    const el = ref.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const read = () => {
      const r = el.getBoundingClientRect()
      if (r.width > 0 && r.height > 0) setSize((s) => (Math.abs(s.w - r.width) < 1 && Math.abs(s.h - r.height) < 1 ? s : { w: Math.floor(r.width), h: Math.floor(r.height) }))
    }
    read()
    const ro = new ResizeObserver(read)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, size]
}
