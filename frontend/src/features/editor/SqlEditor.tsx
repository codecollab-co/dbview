import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { looksLikeWrite, splitStatements } from '../../lib/sql'
import { onThemeChange } from '../../lib/tokens'
import { formatBinding } from '../../app/keys'
import { commands } from '../../state/commands'
import type { EditorHost, monaco as Monaco } from './monaco'
import type { EditorOptions } from './options'

/** What the rest of the app can do to the editor of a console: read the selection, replace text, run an editor action. */
export type EditorController = {
  readonly selection: () => { readonly from: number; readonly to: number; readonly text: string } | null
  readonly replace: (from: number, to: number, text: string) => void
  readonly action: (name: 'find' | 'replace' | 'comment' | 'upper' | 'lower') => void
  readonly goToLine: (line: number) => void
  readonly lineCount: () => number
  readonly focus: () => void
}

export type SqlEditorProps = {
  value: string
  options: EditorOptions
  readOnlyHint: boolean
  /** Filled once the editor is ready (null before, and when Monaco could not load). */
  controller?: React.MutableRefObject<EditorController | null>
  host: EditorHost
  onChange: (sql: string) => void
  /** Cursor offset is passed so the caller can run "the current statement". */
  onRun: (scope: 'statement' | 'all', cursor: number, selection: string) => void
  onStop: () => void
  onCursor?: (offset: number, selection: string, pos: { readonly line: number; readonly col: number }) => void
}

/** Monaco, loaded on first use; falls back to a textarea if it cannot load. */
export function SqlEditor(props: SqlEditorProps) {
  const hostRef = useRef<HTMLDivElement>(null)
  const latest = useRef(props)
  useLayoutEffect(() => { latest.current = props })
  const [state, setState] = useState<'loading' | 'ready' | 'failed'>('loading')
  const editorRef = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null)

  useEffect(() => {
    let disposed = false
    const cleanups: (() => void)[] = []
    const t0 = performance.now()
    import('./monaco').then(({ monaco, applyEditorTheme, registerHost }) => {
      const el = hostRef.current
      if (disposed || !el) return
      applyEditorTheme()
      const p = latest.current
      const editor = monaco.editor.create(el, {
        ...p.options, value: p.value, language: 'sql', theme: 'dbview', automaticLayout: true,
        scrollBeyondLastLine: false, glyphMargin: true, multiCursorModifier: 'alt',
        quickSuggestions: { other: true, comments: false, strings: false }, ariaLabel: 'SQL editor',
        fixedOverflowWidgets: true,
      })
      editorRef.current = editor
      cleanups.push(registerHost(editor.getModel()?.uri ?? monaco.Uri.parse('inmemory://none'), { tables: () => latest.current.host.tables(), columns: (t) => latest.current.host.columns(t), foreignKeys: (t) => latest.current.host.foreignKeys(t) }))
      editor.onDidChangeModelContent(() => latest.current.onChange(editor.getValue()))
      const run = (scope: 'statement' | 'all') => {
        const model = editor.getModel()
        const sel = editor.getSelection()
        const selected = model && sel && !sel.isEmpty() ? model.getValueInRange(sel) : ''
        latest.current.onRun(scope, model && sel ? model.getOffsetAt(sel.getPosition()) : 0, selected)
      }
      const { KeyMod, KeyCode } = monaco
      editor.addCommand(KeyMod.CtrlCmd | KeyCode.Enter, () => run('statement'))
      editor.addCommand(KeyMod.CtrlCmd | KeyMod.Shift | KeyCode.Enter, () => run('all'))
      editor.addCommand(KeyMod.CtrlCmd | KeyCode.Period, () => latest.current.onStop())
      const ids = { find: 'actions.find', replace: 'editor.action.startFindReplace', comment: 'editor.action.commentLine', upper: 'editor.action.transformToUppercase', lower: 'editor.action.transformToLowercase' } as const
      const controller: EditorController = {
        selection: () => { const m = editor.getModel(); const sel = editor.getSelection(); return m && sel ? { from: m.getOffsetAt(sel.getStartPosition()), to: m.getOffsetAt(sel.getEndPosition()), text: m.getValueInRange(sel) } : null },
        replace: (from, to, text) => {
          const m = editor.getModel()
          if (!m) return
          const a = m.getPositionAt(from), b = m.getPositionAt(to)
          editor.pushUndoStop()
          editor.executeEdits('dbview', [{ range: new monaco.Range(a.lineNumber, a.column, b.lineNumber, b.column), text, forceMoveMarkers: true }])
          editor.pushUndoStop()
        },
        action: (name) => { editor.focus(); void editor.getAction(ids[name])?.run() },
        goToLine: (line) => { const n = Math.min(Math.max(1, line), editor.getModel()?.getLineCount() ?? 1); editor.setPosition({ lineNumber: n, column: 1 }); editor.revealLineInCenter(n); editor.focus() },
        lineCount: () => editor.getModel()?.getLineCount() ?? 1,
        focus: () => editor.focus(),
      }
      if (latest.current.controller) latest.current.controller.current = controller
      cleanups.push(() => { if (latest.current.controller?.current === controller) latest.current.controller.current = null })
      // Monaco would swallow these app shortcuts (Cmd/Ctrl+K is its chord prefix), so route them to the command registry.
      for (const [code, shift, id] of [[KeyCode.KeyK, false, 'palette'], [KeyCode.KeyT, false, 'new-console'], [KeyCode.KeyW, false, 'close-tab'], [KeyCode.KeyO, true, 'search-tree'], [KeyCode.KeyB, false, 'toggle-explorer'], [KeyCode.Comma, false, 'settings']] as const) {
        editor.addCommand(KeyMod.CtrlCmd | (shift ? KeyMod.Shift : 0) | code, () => commands.find((c) => c.id === id)?.run())
      }
      editor.onDidChangeCursorSelection(() => {
        const model = editor.getModel()
        const sel = editor.getSelection()
        if (model && sel) latest.current.onCursor?.(model.getOffsetAt(sel.getPosition()), sel.isEmpty() ? '' : model.getValueInRange(sel), { line: sel.positionLineNumber, col: sel.positionColumn })
      })
      // Inline lock hint on writes while the connection is read-only (the core's guard still decides).
      const decorations = editor.createDecorationsCollection()
      const mark = () => {
        const model = editor.getModel()
        if (!model || !latest.current.readOnlyHint) return void decorations.clear()
        decorations.set(splitStatements(model.getValue()).filter((s) => looksLikeWrite(s.text)).map((s) => {
          const start = model.getPositionAt(s.from)
          return { range: new monaco.Range(start.lineNumber, 1, start.lineNumber, 1), options: { isWholeLine: true, glyphMarginClassName: 'lock-glyph', glyphMarginHoverMessage: { value: 'Writes are blocked on a read-only connection.' }, className: 'lock-line' } }
        }))
      }
      editor.onDidChangeModelContent(mark); mark()
      // Select-all via the keyboard is not delivered to Monaco's edit context in headless Chromium on macOS,
      // so the e2e build gives specs a way to clear the focused editor before typing.
      if (import.meta.env.MODE === 'e2e') editor.onDidFocusEditorText(() => { (window as unknown as { __e2eClear?: () => void }).__e2eClear = () => editor.setValue('') })
      cleanups.push(onThemeChange(() => applyEditorTheme()))
      cleanups.push(() => editor.dispose())
      setState('ready')
      ;(window as unknown as { __editorLoadMs?: number }).__editorLoadMs ??= performance.now() - t0
    }).catch((e: unknown) => { console.error('Monaco failed to load', e); setState('failed') })
    return () => { disposed = true; cleanups.forEach((c) => c()) }
  }, [])

  // Keep the editor in step with outside changes (restored tab, history "use in editor").
  useEffect(() => {
    const ed = editorRef.current
    if (ed && ed.getValue() !== props.value) ed.setValue(props.value)
  }, [props.value])
  useEffect(() => { editorRef.current?.updateOptions(props.options) }, [props.options])

  if (state === 'failed') {
    return <textarea className="monaco-fallback mono" aria-label="SQL editor" value={props.value} onChange={(e) => props.onChange(e.target.value)} />
  }
  return (
    <div className="editor-host" ref={hostRef} data-editor-state={state}>
      {state === 'loading' && <div className="skeleton" style={{ margin: 12, width: '40%' }} />}
      {state === 'ready' && props.value === '' && <div className="editor-hint" aria-hidden>Write SQL here, or press {formatBinding('Mod+Shift+A')} to invoke AI</div>}
    </div>
  )
}
