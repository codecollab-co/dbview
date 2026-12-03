// The editor options of the core (`editor.*` settings) as Monaco options. Pure, so it is tested without Monaco.
import type { KeywordCase } from './completion'

export type SettingValue = { readonly key: string; readonly value: string }

export type EditorOptions = {
  readonly fontSize: number
  readonly fontFamily?: string
  readonly lineHeight: number
  readonly tabSize: number
  readonly lineNumbers: 'on' | 'off'
  readonly minimap: { readonly enabled: boolean }
  readonly wordWrap: 'on' | 'off'
  readonly folding: boolean
  readonly renderLineHighlight: 'none' | 'gutter' | 'line' | 'all'
  readonly stickyScroll: { readonly enabled: boolean; readonly maxLineCount: number }
  readonly acceptSuggestionOnEnter: 'on' | 'off'
  readonly tabCompletion: 'on' | 'off'
}

export const DEFAULT_FONT = 'ui-monospace, "SF Mono", Menlo, Consolas, monospace'

const find = (list: readonly SettingValue[], key: string): string | undefined => list.find((s) => s.key === key)?.value
const num = (v: string | undefined, fallback: number): number => { const n = Number(v); return v !== undefined && v !== '' && Number.isFinite(n) ? n : fallback }
const bool = (v: string | undefined, fallback: boolean): boolean => (v === 'true' ? true : v === 'false' ? false : fallback)
const LINE_HIGHLIGHT = ['none', 'gutter', 'line', 'all'] as const

/** `fallbackFontSize` is the app-wide editor font size, used until the editor settings have loaded. */
export function monacoOptions(list: readonly SettingValue[], fallbackFontSize = 13): EditorOptions {
  const fontSize = num(find(list, 'editor.fontSize'), fallbackFontSize)
  const family = [find(list, 'editor.customFont'), find(list, 'editor.fontFamily')].filter((f): f is string => !!f && f.trim() !== '').join(', ')
  const hl = find(list, 'editor.lineHighlight')
  const sticky = Math.max(0, Math.round(num(find(list, 'editor.stickyScroll'), 0)))
  const tabKey = find(list, 'editor.acceptKey') === 'tab'
  return {
    fontSize,
    ...(family ? { fontFamily: `${family}, ${DEFAULT_FONT}` } : { fontFamily: DEFAULT_FONT }),
    lineHeight: Math.round(fontSize * num(find(list, 'editor.lineHeight'), 1.6)),
    tabSize: Math.round(num(find(list, 'editor.tabSize'), 4)),
    lineNumbers: bool(find(list, 'editor.lineNumbers'), true) ? 'on' : 'off',
    minimap: { enabled: bool(find(list, 'editor.minimap'), false) },
    wordWrap: bool(find(list, 'editor.wordWrap'), false) ? 'on' : 'off',
    folding: bool(find(list, 'editor.folding'), true),
    renderLineHighlight: LINE_HIGHLIGHT.find((x) => x === hl) ?? 'line',
    stickyScroll: { enabled: sticky > 0, maxLineCount: Math.max(1, sticky) },
    acceptSuggestionOnEnter: tabKey ? 'off' : 'on',
    tabCompletion: tabKey ? 'on' : 'off',
  }
}

export function keywordCaseOf(list: readonly SettingValue[]): KeywordCase {
  const v = find(list, 'editor.keywordCase')
  return v === 'lower' || v === 'upper' ? v : 'keep'
}
