import { useEffect, useMemo, useState } from 'react'
import { X } from 'lucide-react'
import { errorMessage, type Cell } from '../../api/types'
import type { CellValue } from '../../api/work'
import { cellNote, cellText, formatBytes } from '../../lib/format'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { hexDump, hexToBytes, imageMime, prettyJson, prettyXml, viewsFor, type ViewKind } from './cellView'
import { isWhole } from './editLogic'
import type { ResultModel } from './resultModel'

const SHOW_CHARS = 200_000 // the dialog draws this much text; the rest is for "Save to a file"
const VIEW_LABEL: Readonly<Record<ViewKind, string>> = { text: 'Text', json: 'JSON', xml: 'XML', image: 'Image', hex: 'Hex' }

type Loaded =
  | { readonly kind: 'loading' }
  | { readonly kind: 'error'; readonly message: string; readonly hint: string }
  | { readonly kind: 'ready'; readonly value: CellValue; readonly text: string }

/** Whole value of the cell: from the grid when it was not shortened, otherwise read again from the table (GetCellValue). */
function useWholeValue(model: ResultModel, row: number, col: number, cell: Cell): Loaded {
  const [state, setState] = useState<Loaded>(() => (isWhole(cell) ? { kind: 'ready', text: cell.kind === 'bytes' ? cell.previewHex : cellText(cell), value: { kind: cell.kind, text: null, size: 0, path: null, source: 'buffer', stale: false } } : { kind: 'loading' }))
  useEffect(() => {
    if (isWhole(cell)) return
    let live = true
    getApi().work.getCellValue(model.id, model.offset + row, col).then(
      (value) => { if (live) setState({ kind: 'ready', value, text: (value.text ?? '').replace(/^\\x/, '') }) },
      (e: unknown) => { if (live) setState({ kind: 'error', message: errorMessage(e), hint: e instanceof Error && 'hint' in e ? String((e as { hint?: string }).hint ?? '') : '' }) },
    )
    return () => { live = false }
  }, [model, row, col, cell])
  return state
}

const base64 = (bytes: Uint8Array): string => { let s = ''; for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000)); return btoa(s) }

export type CellViewerProps = { model: ResultModel; row: number; col: number; cell: Cell; onClose: () => void }

/** The whole value of one cell, beside the grid (the grid stays in view and usable). Esc or the close button hides it. */
export function CellViewerPanel({ model, row, col, cell, onClose }: CellViewerProps) {
  const toast = useUi((s) => s.toast)
  const column = model.columns[col]
  const loaded = useWholeValue(model, row, col, cell)
  const text = loaded.kind === 'ready' ? loaded.text : cell.kind === 'bytes' ? cell.previewHex : cellText(cell)
  const kind = cell.kind === 'bytes' ? 'bytes' : cell.kind === 'json' ? 'json' : 'text'
  const views = useMemo(() => (cell.kind === 'null' ? (['text'] as const) : viewsFor(kind, text)), [cell.kind, kind, text])
  const [picked, setPicked] = useState<ViewKind | null>(null)
  const view = picked && views.includes(picked) ? picked : (views[0] ?? 'text')
  const [path, setPath] = useState('')
  const [saving, setSaving] = useState(false)
  const size = loaded.kind === 'ready' && loaded.value.size > 0 ? loaded.value.size : cell.kind === 'text' ? cell.size : cell.kind === 'bytes' ? cell.size : text.length

  const body = useMemo(() => {
    if (cell.kind === 'null') return 'NULL'
    const cut = (t: string) => (t.length > SHOW_CHARS ? t.slice(0, SHOW_CHARS) : t)
    switch (view) {
      case 'json': return cut(prettyJson(text) ?? text)
      case 'xml': return cut(prettyXml(text))
      case 'hex': return hexDump(text)
      case 'image': return ''
      case 'text': return cut(text)
    }
  }, [view, text, cell.kind])
  const imgSrc = useMemo(() => {
    const mime = view === 'image' ? imageMime(text) : null
    return mime ? `data:${mime};base64,${base64(hexToBytes(text))}` : null
  }, [view, text])

  const save = async () => {
    setSaving(true)
    try {
      const r = await getApi().work.getCellValue(model.id, model.offset + row, col, { path: path.trim() })
      toast(`Saved ${formatBytes(r.size)} to ${r.path ?? path}`)
    } catch (e) { toast(errorMessage(e), 'danger') } finally { setSaving(false) }
  }

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !e.defaultPrevented) onClose() }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <aside className="rowdetail cellpanel" aria-label="Cell value" data-testid="cell-panel">
      <header>
        <strong>{column?.name ?? 'Cell'} <span className="muted">row {row + model.offset + 1}</span></strong>
        <span style={{ flex: 1 }} />
        <button className="btn ghost" onClick={() => { void navigator.clipboard.writeText(text).then(() => toast('Copied')).catch(() => toast('Could not copy', 'danger')) }}>Copy</button>
        <button className="btn ghost icon" aria-label="Close the value" onClick={onClose}><X size={14} /></button>
      </header>
      <div className="cellpanel-body">
      <p className="muted" data-testid="cell-meta">{column?.typeName ?? ''} · {formatBytes(size)}{loaded.kind === 'ready' && loaded.value.source === 'primary-key' ? ' · read again from the table' : ''}</p>
      {loaded.kind === 'loading' && <div className="skeleton" role="status" aria-label="Loading the whole value" style={{ height: 80 }} />}
      {loaded.kind === 'error' && (
        <p className="banner warn" role="alert" data-testid="cell-note">
          <span>{cellNote(cell) ?? 'Only the first part of this value is shown.'} {loaded.message}{loaded.hint ? ` ${loaded.hint}` : ''}</span>
        </p>
      )}
      {loaded.kind === 'ready' && loaded.value.stale && <p className="banner warn" role="status">This row was changed since the result was read; the value shown is the current one.</p>}
      {views.length > 1 && (
        <div role="tablist" aria-label="View as" className="tablist">
          {views.map((v) => <button key={v} role="tab" className="rtab" aria-selected={v === view} onClick={() => setPicked(v)}>{VIEW_LABEL[v]}</button>)}
        </div>
      )}
      {view === 'image' && imgSrc
        ? <img src={imgSrc} alt={`${column?.name ?? 'cell'} as an image`} style={{ maxWidth: '100%', display: 'block' }} />
        : <pre className="mono" data-testid="cell-text" style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', margin: 0, overflow: 'auto' }} tabIndex={0}>{loaded.kind === 'loading' ? text : body}</pre>}
      {(loaded.kind === 'ready' && (loaded.text.length > SHOW_CHARS || view === 'hex' && loaded.text.length / 2 > 4096)) && <p className="muted">Showing the first part only. Save to a file to get all of it.</p>}
      {cell.kind !== 'null' && (
        <form className="rbar" onSubmit={(e) => { e.preventDefault(); void save() }} aria-label="Save the value to a file">
          <label className="sr-only" htmlFor="cell-save-path">File to save to</label>
          <input id="cell-save-path" className="input" placeholder="Full path of a new file" value={path} onChange={(e) => setPath(e.target.value)} />
          <button type="submit" className="btn" disabled={!path.trim() || saving}>Save to file</button>
        </form>
      )}
      </div>
    </aside>
  )
}
