import { useEffect, useRef, useState } from 'react'
import { onThemeChange } from '../../lib/tokens'
import type { monaco as Monaco } from './monaco'

const LINE_PX = 19
/** Read-only SQL with highlighting, in the same Monaco and theme as the console editor. Without Monaco it is plain text. */
export function SqlViewer({ value, label, testId }: { value: string; label: string; testId?: string }) {
  const host = useRef<HTMLDivElement>(null)
  const [failed, setFailed] = useState(false)
  const latest = useRef(value)
  const editorRef = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null)
  useEffect(() => {
    let disposed = false
    const cleanups: (() => void)[] = []
    import('./monaco').then(({ monaco, applyEditorTheme }) => {
      const el = host.current
      if (disposed || !el) return
      applyEditorTheme()
      const editor = monaco.editor.create(el, {
        value: latest.current, language: 'sql', theme: 'dbview', readOnly: true, domReadOnly: true, automaticLayout: true, ariaLabel: label,
        minimap: { enabled: false }, scrollBeyondLastLine: false, lineNumbers: 'on', renderLineHighlight: 'none', contextmenu: false, fixedOverflowWidgets: true,
      })
      editorRef.current = editor
      cleanups.push(onThemeChange(() => applyEditorTheme()), () => editor.dispose())
    }).catch((e: unknown) => { console.error('Monaco failed to load', e); setFailed(true) })
    return () => { disposed = true; cleanups.forEach((c) => c()) }
  }, [label])
  useEffect(() => {
    latest.current = value
    const ed = editorRef.current
    if (ed && ed.getValue() !== value) ed.setValue(value)
  }, [value])
  if (failed) return <pre className="ddl-text mono" tabIndex={0} aria-label={label} data-testid={testId}>{value}</pre>
  const lines = value.split('\n').length
  return <div ref={host} className="sql-viewer" aria-label={label} data-testid={testId} style={{ height: Math.min(Math.max(lines, 4) * LINE_PX + 12, 560) }} />
}
