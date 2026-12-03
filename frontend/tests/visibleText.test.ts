import { describe, expect, it } from 'vitest'
import { escapeHidden, hasHidden } from '../src/lib/visibleText'

describe('escapeHidden', () => {
  it('leaves ordinary text, newlines, tabs and non-Latin letters alone', () => {
    const text = "SELECT 'héllo 日本 😀'\n\tFROM t"
    expect(escapeHidden(text)).toBe(text)
    expect(hasHidden(text)).toBe(false)
  })

  it('writes control, bidi and zero-width characters out', () => {
    const cases: readonly (readonly [string, string])[] = [
      ['x\u001b[2Ay', 'x\\x1b[2Ay'],
      ['x\ry', 'x\\x0dy'],
      ['x\u0000y\u007fz\u0085', 'x\\x00y\\x7fz\\x85'],
      ['a\u202eb\u202ac', 'a\\u{202e}b\\u{202a}c'],
      ['a\u2066b\u2069', 'a\\u{2066}b\\u{2069}'],
      ['a\u200bb\u200fc\ufeffd', 'a\\u{200b}b\\u{200f}c\\u{feff}d'],
      ['a\u2028b\u2029', 'a\\u{2028}b\\u{2029}'],
      ['a\u00adb', 'a\\xadb'],
    ]
    for (const [input, want] of cases) {
      expect(escapeHidden(input)).toBe(want)
      expect(hasHidden(input)).toBe(true)
    }
  })
})
