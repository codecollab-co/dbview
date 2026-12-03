/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { ACCENTS } from '../src/lib/appearance'

const css = readFileSync(new URL('../src/styles/tokens.css', import.meta.url), 'utf8')
const lum = (hex: string) => {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)) as [number, number, number]
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const contrast = (a: string, b: string) => { const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x) as [number, number]; return (hi + 0.05) / (lo + 0.05) }
const rule = (selector: string) => {
  const m = new RegExp(`${selector.replace(/[[\]".:()]/g, '\\$&')} \\{ --accent: (#[0-9A-Fa-f]{6}); --accent-text: (#[0-9A-Fa-f]{6}); \\}`).exec(css)
  if (!m) throw new Error(`no accent rule for ${selector}`)
  return { accent: m[1] as string, text: m[2] as string }
}

describe('accent colours', () => {
  const DARK = ['#0E1217', '#151B23', '#1C2430']
  const LIGHT = ['#F6F8FB', '#FFFFFF', '#EEF2F7']
  for (const a of ACCENTS.filter((x) => x !== 'blue')) {
    it(`${a} has a dark and a light rule that read on every surface (4.5:1) and carry their own text`, () => {
      const d = rule(`:root[data-accent="${a}"]`)
      const l = rule(`:root[data-theme="light"][data-accent="${a}"]`)
      for (const s of DARK) expect(contrast(d.accent, s), `${a} dark on ${s}`).toBeGreaterThanOrEqual(4.5)
      for (const s of LIGHT) expect(contrast(l.accent, s), `${a} light on ${s}`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(d.accent, d.text)).toBeGreaterThanOrEqual(4.5)
      expect(contrast(l.accent, l.text)).toBeGreaterThanOrEqual(4.5)
      expect(css).toContain(`:root:not([data-theme])[data-accent="${a}"] { --accent: ${l.accent}; --accent-text: ${l.text}; }`)
    })
  }
})

describe('dimmed dark', () => {
  const rule = /:root\[data-dim\]:not\(\[data-theme="light"\]\) \{\s*--bg: (#\w{6}); --surface: (#\w{6}); --raised: (#\w{6}); --border: (#\w{6});\s*--text: (#\w{6}); --muted: (#\w{6});/.exec(css)
  it('has a rule, and text, muted text and every accent read on its surfaces (4.5:1)', () => {
    expect(rule).not.toBeNull()
    const [, bg, surface, raised, , text, muted] = rule as unknown as string[]
    for (const s of [bg, surface, raised] as string[]) {
      expect(contrast(text as string, s), `text on ${s}`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(muted as string, s), `muted on ${s}`).toBeGreaterThanOrEqual(4.5)
      for (const a of ACCENTS.filter((x) => x !== 'blue')) expect(contrast(rule2(a), s), `${a} on ${s}`).toBeGreaterThanOrEqual(4.5)
      expect(contrast('#5B9DFF', s), `blue on ${s}`).toBeGreaterThanOrEqual(4.5)
    }
  })
})
function rule2(a: string): string { const m = new RegExp(`:root\\[data-accent="${a}"\\] \\{ --accent: (#[0-9A-Fa-f]{6})`).exec(css); if (!m) throw new Error(a); return m[1] as string }
