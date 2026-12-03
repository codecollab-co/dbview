// SVG and PNG export of the diagram on screen. The screen version is styled with CSS variables, which a saved file cannot
// resolve, so the export copies the computed colours and fonts of every element into the copy (one drawing path for both).
import type { Box } from './model'

const STYLE_PROPS = ['fill', 'fill-opacity', 'stroke', 'stroke-width', 'stroke-dasharray', 'opacity', 'font-family', 'font-size', 'font-weight', 'text-anchor', 'dominant-baseline'] as const
const MAX_PNG_SIDE = 8192
const MAX_PNG_PIXELS = 48_000_000
const PAD = 32

/** The scale of a PNG: 2x when it fits, smaller for a very large diagram (a canvas has a size limit). */
export function pngScale(w: number, h: number): number {
  if (w <= 0 || h <= 0) return 1
  return Math.min(2, MAX_PNG_SIDE / w, MAX_PNG_SIDE / h, Math.sqrt(MAX_PNG_PIXELS / (w * h)))
}

export const fileNameFor = (name: string, ext: string): string => `${name.replace(/[^\p{L}\p{N}._-]+/gu, '_').replace(/^_+|_+$/g, '') || 'diagram'}.${ext}`

function inlineStyles(from: Element, to: Element): void {
  if (from instanceof SVGElement && to instanceof SVGElement) {
    const cs = getComputedStyle(from)
    for (const p of STYLE_PROPS) to.style.setProperty(p, cs.getPropertyValue(p))
  }
  const a = from.children
  const b = to.children
  for (let i = 0; i < a.length; i++) { const x = a.item(i); const y = b.item(i); if (x && y) inlineStyles(x, y) }
}

/** The diagram as a standalone SVG file's text. `world` is the group that holds the tables and lines; `bounds` is in its own coordinates. */
export function exportSvgText(world: SVGGElement, bounds: Box): { readonly text: string; readonly width: number; readonly height: number } {
  const copy = world.cloneNode(true)
  if (!(copy instanceof SVGGElement)) throw new Error('The diagram could not be copied.')
  copy.removeAttribute('transform')
  inlineStyles(world, copy)
  for (const el of [copy, ...copy.querySelectorAll('*')]) for (const a of ['tabindex', 'data-testid', 'aria-label', 'role', 'class']) el.removeAttribute(a)
  const width = Math.ceil(bounds.w + PAD * 2)
  const height = Math.ceil(bounds.h + PAD * 2)
  const ns = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(ns, 'svg')
  svg.setAttribute('xmlns', ns)
  svg.setAttribute('width', String(width))
  svg.setAttribute('height', String(height))
  svg.setAttribute('viewBox', `${bounds.x - PAD} ${bounds.y - PAD} ${width} ${height}`)
  const bg = document.createElementNS(ns, 'rect')
  bg.setAttribute('x', String(bounds.x - PAD)); bg.setAttribute('y', String(bounds.y - PAD))
  bg.setAttribute('width', String(width)); bg.setAttribute('height', String(height))
  bg.setAttribute('fill', getComputedStyle(document.documentElement).getPropertyValue('--bg').trim() || 'white')
  svg.append(bg, copy)
  return { text: `<?xml version="1.0" encoding="UTF-8"?>\n${new XMLSerializer().serializeToString(svg)}`, width, height }
}

export async function svgToPng(text: string, width: number, height: number): Promise<Blob> {
  const scale = pngScale(width, height)
  const url = URL.createObjectURL(new Blob([text], { type: 'image/svg+xml;charset=utf-8' }))
  try {
    const img = new Image()
    img.decoding = 'async'
    await new Promise<void>((resolve, reject) => { img.onload = () => resolve(); img.onerror = () => reject(new Error('The image could not be drawn.')); img.src = url })
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(width * scale)); canvas.height = Math.max(1, Math.round(height * scale))
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('This window cannot draw images.')
    ctx.drawImage(img, 0, 0, canvas.width, canvas.height)
    return await new Promise<Blob>((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('The PNG could not be made.'))), 'image/png'))
  } finally { URL.revokeObjectURL(url) }
}

export function download(blob: Blob, name: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url; a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}
