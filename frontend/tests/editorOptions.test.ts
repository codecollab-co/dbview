import { describe, expect, it } from 'vitest'
import { keywordCaseOf, monacoOptions } from '../src/features/editor/options'

describe('monacoOptions', () => {
  it('uses the defaults of the core while nothing has loaded', () => {
    const o = monacoOptions([], 14)
    expect(o).toMatchObject({ fontSize: 14, tabSize: 4, lineNumbers: 'on', minimap: { enabled: false }, wordWrap: 'off', folding: true, renderLineHighlight: 'line', acceptSuggestionOnEnter: 'on' })
    expect(o.stickyScroll.enabled).toBe(false)
  })
  it('maps each setting', () => {
    const o = monacoOptions([
      { key: 'editor.fontSize', value: '20' }, { key: 'editor.lineHeight', value: '1.5' }, { key: 'editor.tabSize', value: '2' }, { key: 'editor.lineNumbers', value: 'false' },
      { key: 'editor.minimap', value: 'true' }, { key: 'editor.wordWrap', value: 'true' }, { key: 'editor.lineHighlight', value: 'gutter' }, { key: 'editor.stickyScroll', value: '5' },
      { key: 'editor.acceptKey', value: 'tab' }, { key: 'editor.fontFamily', value: '"JetBrains Mono"' },
    ])
    expect(o).toMatchObject({ fontSize: 20, lineHeight: 30, tabSize: 2, lineNumbers: 'off', minimap: { enabled: true }, wordWrap: 'on', renderLineHighlight: 'gutter', stickyScroll: { enabled: true, maxLineCount: 5 }, acceptSuggestionOnEnter: 'off', tabCompletion: 'on' })
    expect(o.fontFamily).toMatch(/^"JetBrains Mono", /)
  })
  it('ignores values it does not understand', () => {
    expect(monacoOptions([{ key: 'editor.fontSize', value: 'big' }, { key: 'editor.lineHighlight', value: 'x' }], 13)).toMatchObject({ fontSize: 13, renderLineHighlight: 'line' })
    expect(keywordCaseOf([{ key: 'editor.keywordCase', value: 'upper' }])).toBe('upper')
    expect(keywordCaseOf([])).toBe('keep')
  })
})
