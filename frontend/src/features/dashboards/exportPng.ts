// PNG export of one chart or a whole dashboard. Each chart is drawn off screen as SVG at the size it will have in the
// image, its computed styles are written into the markup (so the image needs no stylesheet and no CSS variables), and
// the whole thing is painted onto a canvas. The theme of the window decides the colours; the as-of time is in the image.
import { createElement } from 'react'
import { flushSync } from 'react-dom'
import { createRoot } from 'react-dom/client'
import type { Chart, ChartResult, Dashboard } from '../../api/dashboards'
import { Plot, type ChartLike } from './ChartBody'
import { legendItems, shape } from './model'

const STYLE_PROPS = ['fill', 'stroke', 'stroke-width', 'opacity', 'fill-opacity', 'font-size', 'font-family', 'font-weight', 'text-anchor'] as const
const esc = (s: string): string => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
export const MAX_SIDE = 8000

/** The resolved colour of a CSS value such as `var(--viz-1)`. */
function resolveColor(value: string): string {
  const probe = document.createElement('span')
  probe.style.color = value
  document.body.append(probe)
  const c = getComputedStyle(probe).color
  probe.remove()
  return c
}
const token = (name: string): string => resolveColor(`var(${name})`)

/** Copies the computed paint of every element of `from` into the matching element of `to`. */
function inlineStyles(from: Element, to: Element): void {
  const cs = getComputedStyle(from)
  const style = STYLE_PROPS.map((p) => `${p}:${cs.getPropertyValue(p)}`).join(';')
  to.setAttribute('style', style)
  for (const a of ['class', 'tabindex', 'role', 'aria-label']) to.removeAttribute(a)
  const a = from.children
  const b = to.children
  for (let i = 0; i < a.length; i++) { const x = a[i]; const y = b[i]; if (x && y) inlineStyles(x, y) }
}

/** The SVG markup of a chart at `w` x `h`, inline-styled, or null when it cannot be drawn. */
function chartSvg(chart: ChartLike, result: ChartResult, w: number, h: number): string | null {
  const m = shape(chart, result)
  if (m.kind === 'invalid' || result.rows.length === 0) return null
  const host = document.createElement('div')
  host.style.cssText = `position:fixed;left:-100000px;top:0;width:${w}px;height:${h}px`
  document.body.append(host)
  const root = createRoot(host)
  try {
    flushSync(() => root.render(createElement(Plot, { m, chart, size: { w, h }, forImage: true })))
    const svg = host.querySelector('svg')
    if (!svg) return null
    const clone = svg.cloneNode(true) as SVGSVGElement
    inlineStyles(svg, clone)
    clone.setAttribute('width', String(w))
    clone.setAttribute('height', String(h))
    return new XMLSerializer().serializeToString(clone)
  } finally {
    root.unmount()
    host.remove()
  }
}

const LEGEND_ROW = 18
const CHAR = 6.4
/** Legend as SVG text and swatches, wrapped to `width`; returns the markup and its height. */
function legendSvg(items: readonly { name: string; color: string }[], width: number, y: number): { svg: string; h: number } {
  if (items.length === 0) return { svg: '', h: 0 }
  let x = 8
  let row = 0
  let out = ''
  for (const it of items) {
    const w = it.name.length * CHAR + 26
    if (x + w > width && x > 8) { x = 8; row++ }
    out += `<rect x="${x}" y="${y + row * LEGEND_ROW - 9}" width="10" height="10" rx="2" fill="${resolveColor(it.color)}"/><text x="${x + 15}" y="${y + row * LEGEND_ROW}" font-size="11" fill="${token('--text')}">${esc(it.name)}</text>`
    x += w
  }
  return { svg: out, h: (row + 1) * LEGEND_ROW + 6 }
}

export type ImageTile = { readonly chart: Chart; readonly result: ChartResult | null }

/** One tile as an SVG group at (x, y): a bordered card with the title, the chart, the legend and the as-of time. */
function tileSvg(t: ImageTile, x: number, y: number, w: number, h: number): string {
  const head = 28
  const foot = 18
  let inner = ''
  let legend = { svg: '', h: 0 }
  if (t.result) {
    const items = legendItems(shape(t.chart, t.result), t.chart.options.palette)
    legend = legendSvg(items, w, 0)
    const markup = chartSvg(t.chart, t.result, Math.max(60, w - 8), Math.max(40, h - head - foot - legend.h))
    inner = markup
      ? `<g transform="translate(4,${head})">${markup}</g>${legend.svg ? `<g transform="translate(0,${h - foot - legend.h + 12})">${legend.svg}</g>` : ''}`
      : `<text x="${w / 2}" y="${h / 2}" text-anchor="middle" font-size="12" fill="${token('--muted')}">Nothing to draw: no rows, or the columns are not mapped.</text>`
  } else {
    inner = `<text x="${w / 2}" y="${h / 2}" text-anchor="middle" font-size="12" fill="${token('--muted')}">No result yet.</text>`
  }
  const asOf = t.result ? `As of ${new Date(t.result.asOf).toLocaleString()}${t.result.cached ? ' (kept result)' : ''}` : ''
  return `<g transform="translate(${x},${y})"><rect width="${w}" height="${h}" rx="6" fill="${token('--surface')}" stroke="${token('--border')}"/>`
    + `<text x="10" y="19" font-size="13" font-weight="600" fill="${token('--text')}">${esc(t.chart.name)}</text>${inner}`
    + `<text x="10" y="${h - 6}" font-size="10" fill="${token('--muted')}">${esc(asOf)}</text></g>`
}

function textTileSvg(text: string, x: number, y: number, w: number, h: number): string {
  const per = Math.max(8, Math.floor((w - 20) / 7))
  const lines = text.split('\n').flatMap((l) => (l.length === 0 ? [''] : l.match(new RegExp(`.{1,${per}}`, 'g')) ?? [l])).slice(0, Math.max(1, Math.floor((h - 16) / 16)))
  return `<g transform="translate(${x},${y})"><rect width="${w}" height="${h}" rx="6" fill="${token('--surface')}" stroke="${token('--border')}"/>${lines.map((l, i) => `<text x="10" y="${22 + i * 16}" font-size="12" fill="${token('--text')}">${esc(l)}</text>`).join('')}</g>`
}

async function toPng(svg: string, w: number, h: number): Promise<Blob> {
  const scale = Math.min(2, MAX_SIDE / Math.max(w, h))
  const img = new Image()
  await new Promise<void>((ok, fail) => {
    img.onload = () => ok()
    img.onerror = () => fail(new Error('The image could not be drawn.'))
    img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
  })
  const canvas = document.createElement('canvas')
  canvas.width = Math.round(w * scale)
  canvas.height = Math.round(h * scale)
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('This window cannot draw images.')
  ctx.scale(scale, scale)
  ctx.drawImage(img, 0, 0, w, h)
  return await new Promise<Blob>((ok, fail) => canvas.toBlob((b) => (b ? ok(b) : fail(new Error('The image could not be saved.'))), 'image/png'))
}

const wrap = (w: number, h: number, body: string): string => `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" font-family="${esc(getComputedStyle(document.body).fontFamily)}"><rect width="${w}" height="${h}" fill="${token('--bg')}"/>${body}</svg>`

/** A PNG of one chart. */
export async function chartPng(chart: Chart, result: ChartResult | null): Promise<Blob> {
  const w = 960
  const h = 560
  return await toPng(wrap(w + 16, h + 16, tileSvg({ chart, result }, 8, 8, w, h)), w + 16, h + 16)
}

const WIDTH = 1440
const GAP = 8
const ROW = 56

/** A PNG of a whole dashboard, laid out like the grid. `results` is what is on screen, by chart id. */
export async function dashboardPng(d: Dashboard, charts: readonly Chart[], results: Readonly<Record<string, ChartResult | undefined>>): Promise<Blob> {
  const col = (WIDTH - GAP * 13) / 12
  const titleH = 40
  let bottom = 0
  let body = `<text x="${GAP}" y="26" font-size="18" font-weight="600" fill="${token('--text')}">${esc(d.name)}</text>`
  for (const t of d.tiles) {
    const x = GAP + t.x * (col + GAP)
    const y = titleH + GAP + t.y * (ROW + GAP)
    const w = t.w * col + (t.w - 1) * GAP
    const h = t.h * ROW + (t.h - 1) * GAP
    bottom = Math.max(bottom, y + h)
    if (t.kind === 'text') { body += textTileSvg(t.text, x, y, w, h); continue }
    const chart = charts.find((c) => c.id === t.chartId)
    if (chart) body += tileSvg({ chart, result: results[chart.id] ?? null }, x, y, w, h)
  }
  const h = bottom + GAP
  return await toPng(wrap(WIDTH, h, body), WIDTH, h)
}

/** Saves a blob through the browser's download (the desktop window may ignore it; `copyImage` is the fallback). */
export function downloadBlob(blob: Blob, name: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

export async function copyImage(blob: Blob): Promise<void> {
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])
}

export const fileName = (name: string, ext: string): string => `${name.replace(/[^A-Za-z0-9._ -]+/g, '_').trim().slice(0, 80) || 'chart'}.${ext}`
