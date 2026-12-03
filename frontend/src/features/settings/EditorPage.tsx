import { useEffect, useState } from 'react'
import type { SettingEntry } from '../../api/nav'
import { ErrorState, Skeleton } from '../../components/States'
import { useEditorSettings } from '../../state/editorSettings'

const SAMPLE = [
  '-- Orders from the last week',
  'select o.id, o.total, c.name',
  'from orders o',
  '\tjoin customers c on c.id = o.customer_id',
  "where o.created_at > now() - interval '7 days'",
  '  and o.total > 100 -- a long comment that shows what word wrap does to a line that does not fit in the preview box',
  'order by o.total desc;',
]
const KEYWORDS = /\b(select|from|join|on|where|and|order by|desc|interval|now)\b/gi

export const caseKeywords = (line: string, mode: string): string => (mode === 'keep' || line.trimStart().startsWith('--') ? line : line.replace(KEYWORDS, (k) => (mode === 'lower' ? k.toLowerCase() : k.toUpperCase())))

const value = (entries: readonly SettingEntry[], key: string): string => entries.find((e) => e.key === key)?.value ?? ''

/** What the editor will look like, drawn from the saved options: font, size, line height, tab size, line numbers, wrapping, keyword case, theme. */
export function EditorPreview({ entries }: { entries: readonly SettingEntry[] }) {
  const family = [value(entries, 'editor.customFont'), value(entries, 'editor.fontFamily')].filter((x) => x !== '').join(', ')
  const theme = value(entries, 'editor.theme')
  const wrap = value(entries, 'editor.wordWrap') === 'true'
  const numbers = value(entries, 'editor.lineNumbers') === 'true'
  const kw = value(entries, 'editor.keywordCase')
  return (
    <div className={`editor-preview ${theme === 'auto' ? '' : `theme-${theme}`}`} data-testid="editor-preview" aria-label="Preview of the editor" role="img"
      style={{ fontFamily: family || 'var(--font-mono)', fontSize: `${value(entries, 'editor.fontSize') || 13}px`, lineHeight: value(entries, 'editor.lineHeight') || 1.6, tabSize: Number(value(entries, 'editor.tabSize')) || 4, whiteSpace: wrap ? 'pre-wrap' : 'pre' }}>
      {SAMPLE.map((l, i) => <div key={i} className="ep-line">{numbers && <span className="ep-no" aria-hidden>{i + 1}</span>}<span>{caseKeywords(l, kw)}</span></div>)}
    </div>
  )
}

function Control({ e, onSet }: { e: SettingEntry; onSet: (key: string, value: string) => Promise<string | null> }) {
  const [draft, setDraft] = useState(e.value)
  const [error, setError] = useState('')
  useEffect(() => { setDraft(e.value) }, [e.value])
  const id = `ed-${e.key}`
  const commit = async (v: string) => { if (v === e.value) return; const err = await onSet(e.key, v); setError(err ?? ''); if (err) setDraft(e.value) }
  let input: React.ReactNode
  switch (e.kind) {
    case 'bool': input = <input id={id} type="checkbox" checked={draft === 'true'} onChange={(ev) => { const v = ev.target.checked ? 'true' : 'false'; setDraft(v); void commit(v) }} />; break
    case 'enum': input = <select id={id} className="input" value={e.value} onChange={(ev) => void commit(ev.target.value)}>{(e.choices ?? []).map((c) => <option key={c} value={c}>{c}</option>)}</select>; break
    case 'int': case 'float': input = <input id={id} className="input" type="number" step={e.kind === 'int' ? 1 : 0.1} value={draft} onChange={(ev) => setDraft(ev.target.value)} onBlur={() => void commit(draft)} onKeyDown={(ev) => { if (ev.key === 'Enter') void commit(draft) }} />; break
    default: input = <input id={id} className="input" value={draft} spellCheck={false} onChange={(ev) => setDraft(ev.target.value)} onBlur={() => void commit(draft)} onKeyDown={(ev) => { if (ev.key === 'Enter') void commit(draft) }} />
  }
  return (
    <div className={e.kind === 'bool' ? 'field inline' : 'field'}>
      <label htmlFor={id}>{e.title ?? e.key}{e.source === 'stored' && <span className="muted"> · changed</span>}</label>
      {input}
      <span className="muted" style={{ fontSize: 12 }}>{e.description}</span>
      {error && <span className="field-error" role="alert">{error}</span>}
    </div>
  )
}

export function EditorPage() {
  const { entries, status, load, set, reset } = useEditorSettings()
  const [error, setError] = useState('')
  useEffect(() => { void load() }, [load])
  if (status.kind === 'loading' || status.kind === 'idle') return <Skeleton rows={6} />
  if (status.kind === 'error') return <ErrorState error={{ message: 'Could not load the editor settings', hint: status.message }} onRetry={() => void load()} />
  return (
    <div>
      <EditorPreview entries={entries} />
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', margin: '8px 0' }}>
        <span className="muted">{entries.length} options. Changes save at once.</span>
        <button className="btn" onClick={() => void reset().then((e) => setError(e ?? ''))}>Reset all</button>
      </div>
      {error && <p className="banner danger" role="alert">{error}</p>}
      <div className="form-grid">{entries.map((e) => <Control key={e.key} e={e} onSet={set} />)}</div>
    </div>
  )
}
