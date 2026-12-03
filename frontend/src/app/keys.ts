// The key-binding registry (owner: ui-nav). One list of commands feeds the palette, the menus, the tooltips,
// the Shortcuts page and the keyboard handler. Features add their commands with `registerCommand`:
//
//   registerCommand({ id: 'editor.format', title: 'Format SQL', run: () => ... })
//
// When `id` is one of the 42 rebindable shortcut ids of the core (SettingsService.ListShortcuts) the command
// takes the binding the person chose there; any other id uses `defaultBinding` (or has no shortcut).
// A binding is written `Mod+Shift+K`: Mod is Command on macOS and Control elsewhere (core/settings/shortcuts.go).
import { create } from 'zustand'
import type { ShortcutEntry } from '../api/nav'

export type Scope = 'global' | 'workspace' | 'editor' | 'results'

export type CommandSpec = {
  readonly id: string
  readonly title: string
  /** Only for commands that are not in the core's shortcut list. */
  readonly scope?: Scope
  readonly defaultBinding?: string
  /** Listed in the command palette. Default true. */
  readonly palette?: boolean
  /** A command that does not apply right now (no console open, ...) is skipped by the keyboard handler and greyed in the palette. */
  readonly when?: () => boolean
  readonly run: () => void
}

/** Parsed binding. `key` is upper case for letters: `K`, `Enter`, `,`, `F2`. */
export type Chord = { readonly mod: boolean; readonly ctrl: boolean; readonly alt: boolean; readonly shift: boolean; readonly key: string }

const NAMED = new Set(['Enter', 'Backspace', 'Delete', 'Escape', 'Tab', 'Space', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown'])
const MODS = ['Mod', 'Ctrl', 'Alt', 'Shift'] as const

/** Parses `Mod+Shift+K`; null for text that is not a binding. A `+` key is written `Mod++`. */
export function parseBinding(text: string): Chord | null {
  if (text === '') return null
  const parts: string[] = []
  let rest = text
  while (rest.length > 0) {
    const i = rest.indexOf('+', rest.startsWith('+') ? 1 : 0)
    if (i < 0) { parts.push(rest); break }
    parts.push(rest.slice(0, i))
    rest = rest.slice(i + 1)
  }
  const key = parts.pop() ?? ''
  const mods = new Set(parts)
  if (key === '' || MODS.some((x) => x === key) || [...mods].some((m) => !MODS.some((x) => x === m))) return null
  return { mod: mods.has('Mod'), ctrl: mods.has('Ctrl'), alt: mods.has('Alt'), shift: mods.has('Shift'), key: key.length === 1 ? key.toUpperCase() : key }
}

export const bindingText = (c: Chord): string => [c.mod && 'Mod', c.ctrl && 'Ctrl', c.alt && 'Alt', c.shift && 'Shift'].filter((x): x is string => typeof x === 'string').concat(c.key).join('+')

const CODE_KEYS: Readonly<Record<string, string>> = {
  Comma: ',', Period: '.', Minus: '-', Equal: '=', Slash: '/', Backslash: '\\', Semicolon: ';', Quote: "'", Backquote: '`', BracketLeft: '[', BracketRight: ']', Space: 'Space',
}

/** The key of an event as the core writes it, independent of Shift and of the keyboard layout for letters and digits. */
export function keyOfEvent(e: Pick<KeyboardEvent, 'code' | 'key'>): string {
  if (/^Key[A-Z]$/.test(e.code)) return e.code.slice(3)
  if (/^Digit\d$/.test(e.code)) return e.code.slice(5)
  const sym = CODE_KEYS[e.code]
  if (sym) return sym
  if (/^F\d{1,2}$/.test(e.key) || NAMED.has(e.key)) return e.key
  return e.key.length === 1 ? e.key.toUpperCase() : e.key
}

export const isMac = (): boolean => typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

/** The binding an event stands for, or null when it is only a modifier press. */
export function chordOfEvent(e: Pick<KeyboardEvent, 'code' | 'key' | 'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey'>, mac: boolean = isMac()): Chord | null {
  if (['Meta', 'Control', 'Alt', 'Shift'].includes(e.key)) return null
  return { mod: mac ? e.metaKey : e.ctrlKey, ctrl: mac ? e.ctrlKey : false, alt: e.altKey, shift: e.shiftKey, key: keyOfEvent(e) }
}

/** `Mod+Shift+K` as a person reads it: `⌘⇧K` on macOS, `Ctrl+Shift+K` elsewhere. */
export function formatBinding(binding: string, mac: boolean = isMac()): string {
  const c = parseBinding(binding)
  if (!c) return ''
  const key = c.key === 'Space' ? 'Space' : c.key
  if (mac) return `${c.ctrl ? '⌃' : ''}${c.alt ? '⌥' : ''}${c.shift ? '⇧' : ''}${c.mod ? '⌘' : ''}${key}`
  return [c.mod && 'Ctrl', c.ctrl && 'Ctrl', c.alt && 'Alt', c.shift && 'Shift'].filter((x): x is string => typeof x === 'string').concat(key).join('+')
}

/** A binding without any modifier (Enter, F2, Backspace) must not fire while someone types. */
export const isBare = (c: Chord): boolean => !c.mod && !c.ctrl && !c.alt

/** Where the focus is, which decides which scopes may answer a key. */
export function scopeOfTarget(el: Element | null): Scope | null {
  if (!el) return null
  if (el.closest('.explorer')) return 'workspace'
  if (el.closest('.editor-host')) return 'editor'
  if (el.closest('.results, .grid-host')) return 'results'
  return null
}

const typing = (el: Element | null): boolean => !!el && (el.matches('input, textarea, select, [contenteditable="true"]') || el.closest('.monaco-editor') !== null)

/** Whether a command of `scope` answers a key pressed with the focus in `where`. Pure, so it is tested. */
export function scopeAllows(scope: Scope, where: Scope | null): boolean {
  switch (scope) {
    case 'global': return true
    case 'workspace': return where === 'workspace'
    case 'editor': return where === 'editor' || where === 'results' || where === null // Run works from the toolbar and the result too
    case 'results': return where === 'results'
  }
}

type KeysState = {
  readonly entries: readonly ShortcutEntry[]
  readonly loaded: boolean
  readonly commands: readonly CommandSpec[]
  readonly setEntries: (items: readonly ShortcutEntry[]) => void
}

export const useKeys = create<KeysState>((set) => ({
  entries: [],
  loaded: false,
  commands: [],
  setEntries: (entries) => set({ entries, loaded: true }),
}))

/** The live list (same objects as the store's), for callers that only look commands up by id. */
export const commands: CommandSpec[] = []

export function registerCommand(spec: CommandSpec): () => void {
  const i = commands.findIndex((c) => c.id === spec.id)
  if (i >= 0) commands.splice(i, 1, spec)
  else commands.push(spec)
  useKeys.setState({ commands: [...commands] })
  return () => {
    const j = commands.indexOf(spec)
    if (j >= 0) { commands.splice(j, 1); useKeys.setState({ commands: [...commands] }) }
  }
}

export const runCommand = (id: string): void => {
  const c = commands.find((x) => x.id === id)
  if (c && (c.when?.() ?? true)) c.run()
}

export const entryOf = (entries: readonly ShortcutEntry[], id: string): ShortcutEntry | undefined => entries.find((e) => e.id === id)

export function bindingOf(spec: CommandSpec, entries: readonly ShortcutEntry[]): string {
  const e = entryOf(entries, spec.id)
  return e ? e.binding : (spec.defaultBinding ?? '')
}

export function scopeOf(spec: CommandSpec, entries: readonly ShortcutEntry[]): Scope {
  return entryOf(entries, spec.id)?.scope ?? spec.scope ?? 'global'
}

/** The binding of a command as a person reads it (`⌘⇧A`), or '' when it has none. Follows what the person chose in Settings. */
export function useBinding(id: string): string {
  const entries = useKeys((s) => s.entries)
  const spec = useKeys((s) => s.commands.find((c) => c.id === id))
  return formatBinding(entryOf(entries, id)?.binding ?? spec?.defaultBinding ?? '')
}

/** A tooltip: the label with its shortcut in brackets when there is one. */
export const withHint = (label: string, hint: string): string => (hint ? `${label} (${hint})` : label)

/** The command a key press runs, or undefined. Pure over its inputs. */
export function resolveCommand(chord: Chord, specs: readonly CommandSpec[], entries: readonly ShortcutEntry[], where: Scope | null, isTyping: boolean): CommandSpec | undefined {
  const text = bindingText(chord)
  return specs.find((c) => {
    if (bindingOf(c, entries) !== text) return false
    if (isBare(chord) && isTyping) return false
    // Workspace shortcuts with a modifier (search the tree) work from anywhere; the bare ones (Enter, F2) only inside the explorer.
    const scope = scopeOf(c, entries)
    if (!scopeAllows(scope, where) && !(scope === 'workspace' && !isBare(chord))) return false
    return c.when?.() ?? true
  })
}

/** Installs the window handler (capture phase, so the editor and the grid cannot swallow an app shortcut). Returns the remover. */
/** True while the Shortcuts page waits for the next key press, so that press is recorded and not run. */
export const recording = { on: false }

export function installKeyHandler(): () => void {
  const onKey = (e: KeyboardEvent) => {
    if (recording.on || e.defaultPrevented || e.isComposing || e.repeat) return
    const chord = chordOfEvent(e)
    if (!chord) return
    const target = e.target instanceof Element ? e.target : null
    const { commands: specs, entries } = useKeys.getState()
    const hit = resolveCommand(chord, specs, entries, scopeOfTarget(target), typing(target))
    if (!hit) return
    e.preventDefault()
    e.stopPropagation()
    hit.run()
  }
  window.addEventListener('keydown', onKey, true)
  return () => window.removeEventListener('keydown', onKey, true)
}

/** Reads the person's bindings from the core. Without them every command keeps its default. */
export async function loadBindings(list: () => Promise<readonly ShortcutEntry[]>): Promise<void> {
  useKeys.getState().setEntries(await list())
}
