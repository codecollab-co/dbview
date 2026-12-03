import { describe, expect, it } from 'vitest'
import type { ShortcutEntry } from '../src/api/nav'
import { bindingOf, bindingText, chordOfEvent, formatBinding, isBare, parseBinding, resolveCommand, scopeAllows, type CommandSpec } from '../src/app/keys'

const ev = (o: Partial<Pick<KeyboardEvent, 'code' | 'key' | 'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey'>>) => ({ code: '', key: '', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...o })
const entry = (id: string, binding: string, scope: ShortcutEntry['scope'] = 'global'): ShortcutEntry => ({ id, title: id, scope, default: binding, binding, custom: false })
const cmd = (id: string, over: Partial<CommandSpec> = {}): CommandSpec => ({ id, title: id, run: () => undefined, ...over })

describe('binding text', () => {
  it('parses and prints the same text', () => {
    for (const t of ['Mod+K', 'Mod+Shift+K', 'Mod+Alt+Shift+C', 'Enter', 'F2', 'Mod+,', 'Mod+Shift+,', 'Mod+.', 'Mod+-', 'Mod+=']) {
      const c = parseBinding(t)
      expect(c && bindingText(c), t).toBe(t)
    }
  })
  it('rejects text that is not a binding', () => {
    expect(parseBinding('')).toBeNull()
    expect(parseBinding('Hyper+K')).toBeNull()
    expect(parseBinding('Mod+')).toBeNull()
  })
  it('knows a plus key', () => { expect(parseBinding('Mod++')?.key).toBe('+') })
  it('shows macOS symbols or words', () => {
    expect(formatBinding('Mod+Shift+K', true)).toBe('⇧⌘K')
    expect(formatBinding('Mod+Shift+K', false)).toBe('Ctrl+Shift+K')
    expect(formatBinding('F2', false)).toBe('F2')
  })
})

describe('key events', () => {
  it('turns Command (mac) or Control (others) into Mod', () => {
    expect(chordOfEvent(ev({ code: 'KeyK', key: 'k', metaKey: true }), true)).toMatchObject({ mod: true, key: 'K' })
    expect(chordOfEvent(ev({ code: 'KeyK', key: 'k', ctrlKey: true }), true)).toMatchObject({ mod: false, ctrl: true })
    expect(chordOfEvent(ev({ code: 'KeyK', key: 'k', ctrlKey: true }), false)).toMatchObject({ mod: true, ctrl: false })
  })
  it('reads the physical key, so Shift+, is not a "<"', () => {
    const c = chordOfEvent(ev({ code: 'Comma', key: '<', metaKey: true, shiftKey: true }), true)
    expect(c && bindingText(c)).toBe('Mod+Shift+,')
  })
  it('ignores a bare modifier press', () => {
    expect(chordOfEvent(ev({ code: 'ShiftLeft', key: 'Shift', shiftKey: true }))).toBeNull()
  })
})

describe('which command a key runs', () => {
  const run = parseBinding('Mod+K')
  const entries = [entry('palette', 'Mod+K'), entry('editor.run', 'Mod+Enter', 'editor'), entry('files.rename', 'F2', 'workspace'), entry('tree.search', 'Mod+Shift+O', 'workspace')]
  const specs = [cmd('palette'), cmd('editor.run'), cmd('files.rename'), cmd('tree.search')]
  it('uses the binding the person chose, not the default', () => {
    expect(run && resolveCommand(run, specs, entries, null, false)?.id).toBe('palette')
    const rebound = [entry('palette', 'Mod+J')]
    expect(run && resolveCommand(run, specs, rebound, null, false)).toBeUndefined()
  })
  it('falls back to the default binding when the core has no entry', () => {
    const c = parseBinding('Mod+Shift+L')
    expect(c && resolveCommand(c, [cmd('x', { defaultBinding: 'Mod+Shift+L' })], [], null, false)?.id).toBe('x')
    expect(bindingOf(cmd('x', { defaultBinding: 'Mod+L' }), [])).toBe('Mod+L')
  })
  it('keeps a command of another scope silent', () => {
    const c = parseBinding('Mod+Enter')
    expect(c && resolveCommand(c, specs, entries, 'workspace', false)).toBeUndefined()
    expect(c && resolveCommand(c, specs, entries, 'editor', true)?.id).toBe('editor.run')
  })
  it('lets a workspace shortcut with a modifier work from anywhere, a bare one only in the explorer and not while typing', () => {
    const search = parseBinding('Mod+Shift+O')
    expect(search && resolveCommand(search, specs, entries, null, false)?.id).toBe('tree.search')
    const f2 = parseBinding('F2')
    expect(f2 && resolveCommand(f2, specs, entries, null, false)).toBeUndefined()
    expect(f2 && resolveCommand(f2, specs, entries, 'workspace', false)?.id).toBe('files.rename')
    expect(f2 && resolveCommand(f2, specs, entries, 'workspace', true)).toBeUndefined()
  })
  it('skips a command that does not apply now', () => {
    const c = parseBinding('Mod+K')
    expect(c && resolveCommand(c, [cmd('palette', { when: () => false })], entries, null, false)).toBeUndefined()
  })
  it('scopes', () => {
    expect(scopeAllows('global', 'editor')).toBe(true)
    expect(scopeAllows('results', 'editor')).toBe(false)
    expect(isBare(parseBinding('Enter') ?? { key: '', mod: false, ctrl: false, shift: false, alt: false })).toBe(true)
  })
})
