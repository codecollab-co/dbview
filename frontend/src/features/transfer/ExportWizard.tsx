import { useEffect, useMemo, useState } from 'react'
import { CoreError, errorMessage, type ConnectionId } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { toggleIn } from '../designer/model'
import { ENCODINGS, defaultExportForm, exportIssues, exportOptions, FORMATS, formatInfo, suggestFileName, withExtension, type ExportForm, type FormatId } from './model'
import { canBrowse, browseSave } from './files'
import { PathField, TaskFollower, track } from './parts'
import { useTransfer, type ExportSource } from './store'

export function ExportWizard({ connectionId, source, format }: { connectionId: ConnectionId; source: ExportSource; format?: FormatId }) {
  const close = useTransfer((s) => s.close)
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const base = source.kind === 'table' ? source.ref.name : source.label
  const [form, setForm] = useState<ExportForm>(() => { const f = defaultExportForm(); return { ...f, path: '', ...(format ? { format } : {}) } })
  const [columns, setColumns] = useState<readonly string[]>([])
  const [error, setError] = useState<{ message: string; hint?: string } | null>(null)
  const [taskId, setTaskId] = useState<string | null>(null)
  const [starting, setStarting] = useState(false)
  const set = (patch: Partial<ExportForm>) => setForm((f) => {
    const next = { ...f, ...patch }
    return 'format' in patch || 'gzip' in patch ? { ...next, path: withExtension(next.path, next) } : next
  })
  useEffect(() => {
    if (source.kind !== 'table') return
    void useConnections.getState().open(connectionId).then(async (s) => {
      if (s) setColumns((await getApi().getTable(s.sessionId, source.ref).catch(() => ({ columns: [] }))).columns.map((c) => c.name))
    })
  }, [connectionId, source])

  // The desktop window asks where to save at once (its own file dialog); the browser adapter has only the typed path.
  useEffect(() => {
    if (!canBrowse(getApi())) return
    void browseSave('Save to', suggestFileName(base, defaultExportForm())).then((p) => { if (p) setForm((f) => (f.path === '' ? { ...f, path: withExtension(p, f) } : f)) }, () => undefined)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const issues = useMemo(() => exportIssues(form), [form])
  const info = formatInfo(form.format)
  const fieldError = (f: string) => issues.find((i) => i.field === f)?.text

  const start = async () => {
    setError(null); setStarting(true)
    try {
      const body = source.kind === 'table'
        ? { table: source.ref.name, ...(source.ref.schema ? { schema: source.ref.schema } : {}) }
        : { sql: source.sql, ...(source.catalog ? { database: source.catalog } : {}), ...(source.schema ? { schema: source.schema } : {}) }
      const task = await getApi().data.startExport({ connectionId, ...body, format: form.format, path: form.path.trim(), options: exportOptions(form) })
      setTaskId(track(task))
    } catch (e) { setError(e instanceof CoreError ? { message: e.message, ...(e.hint ? { hint: e.hint } : {}) } : { message: errorMessage(e) }) } finally { setStarting(false) }
  }

  return (
    <Dialog title="Export data" onClose={close} className="big wizard" footer={taskId ? undefined : <>
      <button className="btn" onClick={close}>Cancel</button>
      <button className="btn primary" disabled={issues.length > 0 || starting} onClick={() => { void start() }} data-testid="start-export">{starting ? 'Starting…' : 'Start export'}</button>
    </>}>
      <p className="muted" data-testid="export-source">{source.kind === 'table' ? <>Table <strong>{source.ref.schema ? `${source.ref.schema}.` : ''}{source.ref.name}</strong></> : <strong>{source.label}</strong>} on {conn?.name ?? 'the connection'}. Exporting only reads, so it works on read-only connections too.</p>
      {taskId ? <TaskFollower taskId={taskId} onDone={close} /> : (
        <>
          <div className="form-grid cols2">
            <div className="field"><label htmlFor="ex-format">Format</label>
              <select id="ex-format" className="input" value={form.format} onChange={(e) => set({ format: e.target.value as FormatId })}>{FORMATS.map((f) => <option key={f.id} value={f.id}>{f.label}</option>)}</select></div>
            <label className="check"><input type="checkbox" checked={form.gzip} onChange={(e) => set({ gzip: e.target.checked })} /> Compress with gzip (adds .gz)</label>
          </div>
          <PathField id="ex-path" label="Save to" value={form.path} onChange={(v) => set({ path: v })} save={{ filename: suggestFileName(base, form) }} placeholder={`/full/path/${suggestFileName(base, form)}`} error={form.path === '' ? undefined : fieldError('path')} />
          <details open className="opts"><summary>Options</summary>
            <div className="form-grid cols3">
              {info.delimited && <div className="field"><label htmlFor="ex-delim">Delimiter</label><input id="ex-delim" className="input mono" value={form.delimiter} placeholder={form.format === 'tsv' ? '\\t' : ','} maxLength={2} onChange={(e) => set({ delimiter: e.target.value })} aria-invalid={fieldError('delimiter') ? true : undefined} /></div>}
              {info.delimited && <div className="field"><label htmlFor="ex-quote">Quote</label><input id="ex-quote" className="input mono" value={form.quote} placeholder={'"'} maxLength={1} onChange={(e) => set({ quote: e.target.value })} /></div>}
              {info.delimited && <div className="field"><label htmlFor="ex-null">Text for NULL</label><input id="ex-null" className="input" value={form.nullText} placeholder="empty field" onChange={(e) => set({ nullText: e.target.value })} /></div>}
              {form.format !== 'xlsx' && <div className="field"><label htmlFor="ex-enc">Encoding</label><select id="ex-enc" className="input" value={form.encoding} onChange={(e) => set({ encoding: e.target.value })}>{ENCODINGS.map((x) => <option key={x}>{x}</option>)}</select></div>}
              <div className="field"><label htmlFor="ex-limit">Row limit</label><input id="ex-limit" className="input" inputMode="numeric" value={form.limit} placeholder="all rows" onChange={(e) => set({ limit: e.target.value })} aria-invalid={fieldError('limit') ? true : undefined} />{fieldError('limit') && <span className="field-error">{fieldError('limit')}</span>}</div>
              {form.format === 'sql' && <div className="field"><label htmlFor="ex-batch">Rows per INSERT</label><input id="ex-batch" className="input" inputMode="numeric" value={form.batchSize} placeholder="core default" onChange={(e) => set({ batchSize: e.target.value })} />{fieldError('batchSize') && <span className="field-error">{fieldError('batchSize')}</span>}</div>}
              {form.format === 'sql' && <div className="field"><label htmlFor="ex-target">Table name in the INSERTs</label><input id="ex-target" className="input" value={form.targetTable} placeholder={base} onChange={(e) => set({ targetTable: e.target.value })} /></div>}
            </div>
            <div className="checks">
              {(info.delimited || form.format === 'xlsx') && <label className="check"><input type="checkbox" checked={form.header} onChange={(e) => set({ header: e.target.checked })} /> First row holds the column names</label>}
              {(info.delimited || form.format === 'xlsx') && <label className="check"><input type="checkbox" checked={form.safePrefix} onChange={(e) => set({ safePrefix: e.target.checked })} data-testid="safe-prefix" /> Protect against spreadsheet formulas (puts a quote before a cell that starts with = + - or @)</label>}
              {info.delimited && <label className="check"><input type="checkbox" checked={form.quoteAll} onChange={(e) => set({ quoteAll: e.target.checked })} /> Quote every field</label>}
              {info.delimited && <label className="check"><input type="checkbox" checked={form.crlf} onChange={(e) => set({ crlf: e.target.checked })} /> Windows line endings (CRLF)</label>}
              {form.format === 'sql' && <label className="check"><input type="checkbox" checked={form.includeDdl} onChange={(e) => set({ includeDdl: e.target.checked })} /> Include CREATE TABLE</label>}
              <label className="check"><input type="checkbox" checked={form.overwrite} onChange={(e) => set({ overwrite: e.target.checked })} /> Replace the file if it exists</label>
            </div>
          </details>
          {columns.length > 0 && (
            <div className="field"><span className="label" id="ex-cols">Columns</span>
              <div className="chips" role="group" aria-labelledby="ex-cols">
                {columns.map((c) => <button key={c} type="button" className="chip pick" aria-pressed={form.columns.length === 0 || form.columns.includes(c)} onClick={() => set({ columns: form.columns.length === 0 ? columns.filter((x) => x !== c) : toggleIn(form.columns, c) })}>{c}</button>)}
              </div>
              <span className="muted">{form.columns.length === 0 ? 'All columns are exported. Click one to leave it out.' : `${form.columns.length} of ${columns.length} columns.`}</span>
            </div>
          )}
          {error && <p className="banner danger" role="alert" data-testid="export-error"><span><strong>{error.message}</strong>{error.hint ? ` ${error.hint}` : ''}</span></p>}
        </>
      )}
    </Dialog>
  )
}
