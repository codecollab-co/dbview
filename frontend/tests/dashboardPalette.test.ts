/// <reference types="node" />
import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'

// The chart colours are validated with the dataviz skill's validate_palette.js; this re-checks the numbers that matter
// from the file the app ships, so a hex edited by hand cannot slip a bad palette in.
const tokens = readFileSync(new URL('../src/styles/tokens.css', import.meta.url), 'utf8')
type Mode = 'dark' | 'light'
const lin = (c: number): number => { const v = c / 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4 }
const rgb = (hex: string): [number, number, number] => { const n = parseInt(hex.slice(1), 16); return [(n >> 16) & 255, (n >> 8) & 255, n & 255] }
const luminance = (hex: string): number => { const [r, g, b] = rgb(hex); return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b) }
const contrast = (a: string, b: string): number => { const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p); return ((x ?? 0) + 0.05) / ((y ?? 0) + 0.05) }
function oklab(hex: string): [number, number, number] {
  const [r, g, b] = rgb(hex).map(lin) as [number, number, number]
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b)
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b)
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b)
  return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s]
}
const deltaE = (a: string, b: string): number => { const [x, y] = [oklab(a), oklab(b)]; return 100 * Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]) }

function block(mode: Mode): string {
  const start = tokens.indexOf('/* Chart colours')
  const open = mode === 'dark' ? ':root, :root[data-theme="dark"] {' : ':root[data-theme="light"] {'
  const from = tokens.indexOf(open, start)
  return tokens.slice(from, tokens.indexOf('}', from))
}
const vars = (text: string, prefix: string): string[] => [...text.matchAll(new RegExp(`--${prefix}-(\\d+): (#[0-9A-Fa-f]{6})`, 'g'))].sort((a, b) => Number(a[1]) - Number(b[1])).map((m) => m[2] ?? '')
const surface = (mode: Mode): string => {
  const open = mode === 'dark' ? ':root, :root[data-theme="dark"] {' : ':root[data-theme="light"] {'
  const from = tokens.indexOf(open)
  return /--surface: (#[0-9A-Fa-f]{6})/.exec(tokens.slice(from, tokens.indexOf('}', from)))?.[1] ?? ''
}

describe.each<Mode>(['dark', 'light'])('chart palettes, %s theme', (mode) => {
  const text = block(mode)
  const bg = surface(mode)
  it('has eight categorical slots in each order and a five step ramp', () => {
    expect(vars(text, 'viz')).toHaveLength(8)
    expect(vars(text, 'vizw')).toHaveLength(8)
    expect(vars(text, 'viz-seq')).toHaveLength(5)
    expect(vars(text, 'viz-seq-ink')).toHaveLength(5)
  })
  it.each(['viz', 'vizw'])('keeps neighbours in %s apart for full-colour readers (OKLab delta E at least 15)', (prefix) => {
    const p = vars(text, prefix)
    for (let i = 1; i < p.length; i++) expect(deltaE(p[i - 1] ?? '', p[i] ?? ''), `${p[i - 1]} and ${p[i]}`).toBeGreaterThanOrEqual(15)
  })
  it.each(['viz', 'vizw'])('shows every %s mark against the surface (at least 2:1; weaker ones are why a table view and a legend exist)', (prefix) => {
    for (const c of vars(text, prefix)) expect(contrast(c, bg), c).toBeGreaterThanOrEqual(2)
  })
  it('keeps the ramp one-directional and its pale end visible', () => {
    const ramp = vars(text, 'viz-seq')
    const lum = ramp.map(luminance)
    const dir = (lum[4] ?? 0) - (lum[0] ?? 0) > 0 ? 1 : -1
    for (let i = 1; i < lum.length; i++) expect(((lum[i] ?? 0) - (lum[i - 1] ?? 0)) * dir).toBeGreaterThan(0.02)
    expect(Math.min(...ramp.map((c) => contrast(c, bg)))).toBeGreaterThanOrEqual(2)
  })
  it('writes heatmap numbers in an ink that reads on every step (4.5:1)', () => {
    const ramp = vars(text, 'viz-seq')
    const ink = vars(text, 'viz-seq-ink')
    ramp.forEach((c, i) => expect(contrast(c, ink[i] ?? ''), `step ${i + 1}`).toBeGreaterThanOrEqual(4.5))
  })
})
