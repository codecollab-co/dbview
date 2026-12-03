// Loaded with a dynamic import() so the editor and its worker stay out of the first paint.
import 'monaco-editor/editor/contrib/bracketMatching/browser/bracketMatching'
import 'monaco-editor/editor/contrib/clipboard/browser/clipboard'
import 'monaco-editor/editor/contrib/comment/browser/comment'
import 'monaco-editor/editor/contrib/contextmenu/browser/contextmenu'
import 'monaco-editor/editor/contrib/find/browser/findController'
import 'monaco-editor/editor/contrib/folding/browser/folding'
import 'monaco-editor/editor/contrib/stickyScroll/browser/stickyScrollContribution'
import 'monaco-editor/editor/contrib/hover/browser/hoverContribution'
import 'monaco-editor/editor/contrib/linesOperations/browser/linesOperations'
import 'monaco-editor/editor/contrib/multicursor/browser/multicursor'
import 'monaco-editor/editor/contrib/snippet/browser/snippetController2'
import 'monaco-editor/editor/contrib/suggest/browser/suggestController'
import 'monaco-editor/editor/contrib/wordOperations/browser/wordOperations'
import 'monaco-editor/editor/contrib/parameterHints/browser/parameterHints'
import 'monaco-editor/editor/browser/coreCommands'
import 'monaco-editor/languages/definitions/sql/register'
import '@monaco-codicons'
import * as monaco from 'monaco-editor/editor/editor.api'
import EditorWorker from 'monaco-editor/editor/editor.worker?worker'
import { readTokens } from '../../lib/tokens'
import { useEditorSettings } from '../../state/editorSettings'
import { complete, referencedTables, type ColumnHint, type ForeignKeyHint, type SuggestionKind } from './completion'
import { keywordCaseOf } from './options'

self.MonacoEnvironment = { getWorker: () => new EditorWorker() }

export { monaco }

/** What the completion provider asks of the console that owns the model. */
export type EditorHost = {
  readonly tables: () => readonly string[]
  readonly columns: (table: string) => Promise<readonly ColumnHint[]>
  readonly foreignKeys: (table: string) => Promise<readonly ForeignKeyHint[]>
}
const hosts = new Map<string, EditorHost>() // model uri -> host

export const registerHost = (uri: monaco.Uri, host: EditorHost): (() => void) => { hosts.set(uri.toString(), host); return () => { hosts.delete(uri.toString()) } }

const KIND: Record<SuggestionKind, monaco.languages.CompletionItemKind> = {
  column: monaco.languages.CompletionItemKind.Field, table: monaco.languages.CompletionItemKind.Class,
  function: monaco.languages.CompletionItemKind.Function, keyword: monaco.languages.CompletionItemKind.Keyword,
  snippet: monaco.languages.CompletionItemKind.Snippet,
}

monaco.languages.registerCompletionItemProvider('sql', {
  triggerCharacters: ['.', ' '],
  provideCompletionItems: async (model, position) => {
    const host = hosts.get(model.uri.toString())
    const sql = model.getValue()
    const offset = model.getOffsetAt(position)
    const tables = host?.tables() ?? []
    const columns: Record<string, readonly ColumnHint[]> = {}
    const foreignKeys: Record<string, readonly ForeignKeyHint[]> = {}
    const wantsJoin = /\b(join|on)\s+[\w.]*$/i.test(sql.slice(0, offset))
    if (host) {
      // Load columns of the tables this statement names (cached by the host).
      const refs = referencedTables(sql)
      await Promise.all(refs.map(async (r) => {
        const real = tables.find((t) => t.toLowerCase() === r.table.toLowerCase())
        if (real) [columns[real], foreignKeys[real]] = await Promise.all([host.columns(real), wantsJoin ? host.foreignKeys(real) : Promise.resolve([])])
      }))
    }
    const word = model.getWordUntilPosition(position)
    const range = new monaco.Range(position.lineNumber, word.startColumn, position.lineNumber, word.endColumn)
    const items = complete(sql, offset, { tables, columns, foreignKeys, keywordCase: keywordCaseOf(useEditorSettings.getState().entries) })
    return {
      suggestions: items.map((s, i) => ({
        label: s.label, kind: KIND[s.kind], detail: s.detail, insertText: s.insertText, range, sortText: String(i).padStart(3, '0'),
        insertTextRules: s.kind === 'snippet' || s.kind === 'function' ? monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet : undefined,
      })),
    }
  },
})

/** Defines (or redefines) the editor theme from the CSS tokens of the current theme. */
export function applyEditorTheme(): void {
  const t = readTokens()
  const hex = (c: string) => c.replace('#', '')
  monaco.editor.defineTheme('dbview', {
    base: t.dark ? 'vs-dark' : 'vs', inherit: true,
    rules: [
      { token: 'keyword', foreground: hex(t.accent), fontStyle: 'bold' },
      { token: 'string', foreground: hex(t.ok) },
      // The built-in vs themes colour the SQL tokens by their own, more specific names (string.sql is pure red); these keep the DBView palette.
      { token: 'string.sql', foreground: hex(t.ok) },
      { token: 'operator.sql', foreground: hex(t.text) }, // the vs grey is 3.6:1 on white
      { token: 'number', foreground: hex(t.warn) },
      { token: 'comment', foreground: hex(t.muted), fontStyle: 'italic' },
    ],
    colors: {
      'editor.background': t.surface, 'editor.foreground': t.text, 'editorLineNumber.foreground': t.muted,
      'editor.lineHighlightBackground': t.raised, 'editor.selectionBackground': `${t.accent}44`, 'editorCursor.foreground': t.accent,
      'editorWidget.background': t.raised, 'editorSuggestWidget.background': t.raised, 'editorSuggestWidget.border': t.border,
      'editorSuggestWidget.selectedBackground': `${t.accent}33`, 'editorGutter.background': t.surface,
    },
  })
  monaco.editor.setTheme('dbview')
}
