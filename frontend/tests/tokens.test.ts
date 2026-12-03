import { describe, expect, it } from 'vitest'

const sources = import.meta.glob(['../src/**/*.{ts,tsx,css}', '!../src/bindings/**', '!../src/styles/tokens.css'], { query: '?raw', import: 'default', eager: true })

// Design system rule (doc 06 section 9): colour values live in styles/tokens.css only.
describe('design tokens', () => {
  it('keeps hex and rgb colours out of every other source file', () => {
    const offenders = Object.entries(sources).filter(([, text]) => /#[0-9a-fA-F]{3,8}\b(?![\w-])|rgba?\(/.test(String(text))).map(([f]) => f)
    expect(offenders).toEqual([])
  })
})
