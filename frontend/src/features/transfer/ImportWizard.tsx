import { useEffect, useMemo, useState } from 'react'
import { AlertTriangle } from 'lucide-react'
import type { ddl, tr } from '../../api/data'
import { CoreError, errorMessage, type ConnectionId, type ObjectRef } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useWorkspace } from '../../state/workspace'
import { toggleIn } from '../designer/model'
import { PlanPanel } from '../designer/PlanPanel'
import {
  castFailures, castLines, cleanName, defaultImportForm, effectiveMapping, importBody, importIssues, newTableColumns, POLICY_TEXT, READ_ENCODINGS, FORMATS,
  type FormatId, type ImportForm, type NewColumnDraft,
} from './model'
import { modeLine, PathField, TaskFollower, track } from './parts'
import { useTransfer } from './store'

type Step = 'file' | 'target' | 'options' | 'review' | 'running'
const STEPS: readonly { id: Exclude<Step, 'running'>; label: string }[] = [{ id: 'file', label: 'File' }, { id: 'target', label: 'Target and columns' }, { id: 'options', label: 'Rows' }, { id: 'review', label: 'Review' }]
type PreviewState = { readonly kind: 'idle' } | { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: unknown } | { readonly kind: 'ready'; readonly data: tr.Preview }
type Target = { readonly mode: 'existing'; readonly table: string } | { readonly mode: 'new'; readonly name: string }

export function ImportWizard({ connectionId, table, path }: { connectionId: ConnectionId; table: ObjectRef | null; path?: string }) {
  const close = useTransfer((s) => s.close)
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const [schema, setSchema] = useState(table?.schema ?? '')
  const [step, setStep] = useState<Step>('file')
  const [form, setForm] = useState<ImportForm>(() => defaultImportForm(path ?? ''))
  const [target, setTarget] = useState<Target>(table ? { mode: 'existing', table: table.name } : { mode: 'existing', table: '' })
  const [tables, setTables] = useState<readonly string[]>([])
  const [preview, setPreview] = useState<PreviewState>({ kind: 'idle' })
  const [created, setCreated] = useState(false)
  const [newCols, setNewCols] = useState<readonly NewColumnDraft[]>([])
  const [types, setTypes] = useState<readonly ddl.TypeOption[]>([])
  const [approved, setApproved] = useState(false)
  const [error, setError] = useState<{ message: string; hint?: string } | null>(null)
  const [taskId, setTaskId] = useState<string | null>(null)
  const [starting, setStarting] = useState(false)
  const set = (patch: Partial<ImportForm>) => setForm((f) => ({ ...f, ...patch }))
  const targetTable = target.mode === 'existing' ? target.table : ''
  const readOnly = conn?.mode === 'read-only'

  useEffect(() => {
    void useConnections.getState().open(connectionId).then(async (s) => {
      if (!s) return
      const sch = schema || s.schema
      if (!schema) setSchema(sch)
      setTables((await getApi().listObjects(s.sessionId, sch, 'table').catch(() => [])).map((r) => r.name))
    })
    void getApi().data.ddlTypes(connectionId).then(setTypes, () => setTypes([]))
  }, [connectionId]) // eslint-disable-line react-hooks/exhaustive-deps

  const mappingKey = JSON.stringify(form.mappingTouched ? form.mapping : null)
  const readKey = JSON.stringify([form.path, form.format, form.delimiter, form.quote, form.header, form.encoding, form.nullText, form.sheet])
  useEffect(() => {
    if (form.path.trim() === '') { setPreview({ kind: 'idle' }); return }
    setPreview((p) => (p.kind === 'ready' ? p : { kind: 'loading' }))
    let live = true
    const id = setTimeout(() => {
      const body = importBody({ form, approved: false, table: targetTable })
      getApi().data.previewImport({ path: body.path, ...(body.format ? { format: body.format as FormatId } : {}), read: body.read, rows: 12, connectionId, ...(schema ? { schema } : {}), ...(targetTable ? { table: targetTable } : {}), ...(body.mapping ? { mapping: body.mapping } : {}) }).then(
        (data) => { if (live) setPreview({ kind: 'ready', data }) },
        (error: unknown) => { if (live) setPreview({ kind: 'error', error }) },
      )
    }, 400)
    return () => { live = false; clearTimeout(id) }
    // The keys stand for the fields of `form` that change what the file looks like.
  }, [readKey, mappingKey, targetTable, connectionId, schema]) // eslint-disable-line react-hooks/exhaustive-deps

  const data = preview.kind === 'ready' ? preview.data : null
  const lines = useMemo(() => castLines(data), [data])
  const failures = castFailures(lines)
  const mapping = effectiveMapping(form, data)
  const issues = importIssues(form, targetTable ? { table: targetTable } : null, conn?.mode ?? null)
  const targetCols = data?.target?.columns ?? []

  // New table: the columns come from what the file looks like once, then the person edits them.
  useEffect(() => {
    if (target.mode === 'new' && data && newCols.length === 0) setNewCols(newTableColumns(data, types))
  }, [target.mode, data, types, newCols.length])
  const createSpec: ddl.Spec | null = target.mode === 'new' && target.name.trim() !== '' && newCols.length > 0 && newCols.every((c) => c.name.trim() !== '')
    ? { action: 'create_table', ...(schema ? { schema } : {}), table: { name: target.name.trim(), columns: newCols.map((c) => ({ name: c.name.trim(), type: c.type, ...(c.notNull ? { notNull: true } : {}) })) } }
    : null

  const start = async () => {
    setError(null); setStarting(true)
    try {
      const body = importBody({ form, approved: conn?.mode === 'ask', table: targetTable })
      const task = await getApi().data.startImport({ connectionId, ...(schema ? { schema } : {}), ...body, ...(body.format ? { format: body.format as FormatId } : {}), mapping: body.mapping ?? null })
      setTaskId(track(task)); setStep('running')
    } catch (e) { setError(e instanceof CoreError ? { message: e.message, ...(e.hint ? { hint: e.hint } : {}) } : { message: errorMessage(e) }) } finally { setStarting(false) }
  }

  const canNext: Record<Exclude<Step, 'running'>, boolean> = {
    file: data !== null,
    target: target.mode === 'existing' ? targetTable !== '' && data?.target?.exists === true : false,
    options: true,
    review: issues.length === 0,
  }
  const idx = STEPS.findIndex((s) => s.id === step)
  const next = STEPS[idx + 1]
  const back = STEPS[idx - 1]

  return (
    <Dialog title="Import data" onClose={close} className="big wizard" footer={step === 'running' ? undefined : <>
      <button className="btn" onClick={close}>Cancel</button>
      {back && <button className="btn" onClick={() => setStep(back.id)}>Back</button>}
      {next ? <button className="btn primary" disabled={!canNext[step as Exclude<Step, 'running'>]} onClick={() => setStep(next.id)} data-testid="import-next">Next</button>
        : <button className="btn primary" disabled={!canNext.review || starting || (conn?.mode === 'ask' && !approved && !form.dryRun)} onClick={() => { void start() }} data-testid="start-import">{starting ? 'Starting…' : form.dryRun ? 'Start dry run' : 'Start import'}</button>}
    </>}>
      {step !== 'running' && (
        <ol className="stepper" aria-label="Steps">{STEPS.map((s, i) => <li key={s.id} aria-current={s.id === step ? 'step' : undefined} data-done={i < idx}>{i + 1}. {s.label}</li>)}</ol>
      )}
      {readOnly && step !== 'running' && <p className="banner danger" role="alert" data-testid="import-readonly"><AlertTriangle size={16} aria-hidden /> This connection is read-only, so DBView will not load data into it. A dry run still works (nothing is written). To import, edit the connection and set its mode to Ask or Full.</p>}

      {step === 'file' && (
        <>
          <div className="field"><span className="label" id="im-types">File type</span>
            <div className="chips" role="group" aria-labelledby="im-types">
              {FILE_TYPES.map((t) => <button key={t.id} type="button" className="chip pick" aria-pressed={form.format === t.id} onClick={() => set({ format: t.id })} data-testid={`type-${t.id || 'any'}`}>{t.label}</button>)}
            </div>
          </div>
          <PathField id="im-path" label="File to import" value={form.path} onChange={(v) => set({ path: v, mappingTouched: false, mapping: {} })} placeholder="/full/path/data.csv" filters={[fileFilter(form.format)]} />
          <details className="opts"><summary>How to read it</summary>
            <div className="form-grid cols3">
              <div className="field"><label htmlFor="im-format">Format</label><select id="im-format" className="input" value={form.format} onChange={(e) => set({ format: e.target.value as ImportForm['format'] })}><option value="">Detect from the file name</option>{FORMATS.filter((f) => f.id !== 'markdown').map((f) => <option key={f.id} value={f.id}>{f.label}</option>)}</select></div>
              <div className="field"><label htmlFor="im-delim">Delimiter</label><input id="im-delim" className="input mono" value={form.delimiter} maxLength={2} placeholder={`detected${data?.file.delimiter ? `: ${data.file.delimiter === '\t' ? '\\t' : data.file.delimiter}` : ''}`} onChange={(e) => set({ delimiter: e.target.value })} /></div>
              <div className="field"><label htmlFor="im-quote">Quote</label><input id="im-quote" className="input mono" value={form.quote} maxLength={1} placeholder={'"'} onChange={(e) => set({ quote: e.target.value })} /></div>
              <div className="field"><label htmlFor="im-header">First row is</label><select id="im-header" className="input" value={form.header} onChange={(e) => set({ header: e.target.value as ImportForm['header'] })}><option value="auto">Detect</option><option value="yes">The column names</option><option value="no">Data</option></select></div>
              <div className="field"><label htmlFor="im-enc">Encoding</label><select id="im-enc" className="input" value={form.encoding} onChange={(e) => set({ encoding: e.target.value })}>{READ_ENCODINGS.map((x) => <option key={x} value={x}>{x || 'Detect'}</option>)}</select></div>
              <div className="field"><label htmlFor="im-null">Text that means NULL</label><input id="im-null" className="input" value={form.nullText} placeholder="empty field" onChange={(e) => set({ nullText: e.target.value })} /></div>
              {(data?.file.sheets?.length ?? 0) > 1 && <div className="field"><label htmlFor="im-sheet">Sheet</label><select id="im-sheet" className="input" value={form.sheet || data?.file.sheet || ''} onChange={(e) => set({ sheet: e.target.value })}>{data?.file.sheets?.map((s) => <option key={s}>{s}</option>)}</select></div>}
            </div>
          </details>
          {preview.kind === 'loading' && <Skeleton rows={4} />}
          {preview.kind === 'error' && <ErrorState error={preview.error instanceof CoreError ? preview.error : { message: errorMessage(preview.error) }} />}
          {preview.kind === 'idle' && <p className="muted">Choose a file to see what is in it.</p>}
          {data && <PreviewTable data={data} />}
        </>
      )}

      {step === 'target' && (
        <>
          <fieldset className="card"><legend>Load into</legend>
            <div className="row">
              <label className="check"><input type="radio" name="im-target" checked={target.mode === 'existing'} onChange={() => setTarget({ mode: 'existing', table: tables[0] ?? '' })} /> An existing table</label>
              <label className="check"><input type="radio" name="im-target" checked={target.mode === 'new'} onChange={() => { setTarget({ mode: 'new', name: cleanName(fileBase(form.path)) }); setCreated(false) }} data-testid="target-new" /> A new table</label>
            </div>
            {target.mode === 'existing' && (
              <div className="field"><label htmlFor="im-table">Table</label>
                <select id="im-table" className="input" value={target.table} onChange={(e) => { setTarget({ mode: 'existing', table: e.target.value }); set({ mapping: {}, mappingTouched: false, keys: [] }) }}>
                  <option value="">Choose a table…</option>
                  {[...new Set([...tables, ...(target.table ? [target.table] : [])])].map((t) => <option key={t}>{t}</option>)}
                </select>
                {data?.target && !data.target.exists && <span className="field-error">There is no table with that name.</span>}
              </div>
            )}
          </fieldset>
          {target.mode === 'new' && (
            <fieldset className="card"><legend>New table</legend>
              <div className="field"><label htmlFor="im-newname">Table name</label><input id="im-newname" className="input" value={target.name} onChange={(e) => { setTarget({ mode: 'new', name: e.target.value }); setCreated(false) }} spellCheck={false} /></div>
              <table className="grid-table" aria-label="New table columns"><thead><tr><th>From the file</th><th>Column name</th><th>Type</th><th>Not null</th></tr></thead>
                <tbody>{newCols.map((c, i) => (
                  <tr key={c.source}><td>{c.source}</td>
                    <td><input className="input" aria-label={`Name of column ${i + 1}`} value={c.name} onChange={(e) => setNewCols(newCols.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} /></td>
                    <td><select className="input" aria-label={`Type of column ${i + 1}`} value={c.type} onChange={(e) => setNewCols(newCols.map((x, j) => (j === i ? { ...x, type: e.target.value } : x)))}>{types.map((t) => <option key={t.id} value={t.id}>{t.label} ({t.native})</option>)}</select></td>
                    <td><input type="checkbox" aria-label={`Column ${i + 1} not null`} checked={c.notNull} onChange={(e) => setNewCols(newCols.map((x, j) => (j === i ? { ...x, notNull: e.target.checked } : x)))} /></td></tr>
                ))}</tbody></table>
              <p className="muted">The table is created first, from the reviewed SQL below. Types were guessed from every value in the first rows of the file.</p>
              {createSpec && !created && <PlanPanel connectionId={connectionId} spec={createSpec} onApplied={() => { setCreated(true); setTarget({ mode: 'existing', table: target.mode === 'new' ? target.name.trim() : '' }); set({ mapping: {}, mappingTouched: false }); setTables((t) => [...t, target.mode === 'new' ? target.name.trim() : '']) }} />}
            </fieldset>
          )}
          {target.mode === 'existing' && data?.target?.exists && <MappingTable data={data} form={form} mapping={mapping} targetCols={targetCols.map((c) => c.name)} set={set} />}
          {(data?.target?.warnings ?? []).map((w) => <p key={w} className="banner warn">{w}</p>)}
        </>
      )}

      {step === 'options' && data && (
        <>
          <fieldset className="card"><legend>When a row already exists in the table</legend>
            {(Object.keys(POLICY_TEXT) as ImportForm['policy'][]).map((p) => <label key={p} className="check"><input type="radio" name="im-policy" checked={form.policy === p} onChange={() => set({ policy: p })} /> {POLICY_TEXT[p]}</label>)}
            {form.policy !== 'error' && (
              <div className="field"><span className="label" id="im-keys">Rows are the same when these columns match</span>
                <div className="chips" role="group" aria-labelledby="im-keys">{targetCols.map((c) => <button key={c.name} type="button" className="chip pick" aria-pressed={form.keys.includes(c.name)} onClick={() => set({ keys: toggleIn(form.keys, c.name) })}>{c.name}</button>)}</div>
                <span className="muted">{form.keys.length === 0 ? `Nothing chosen: the table's primary key (${(data.target?.primaryKey ?? []).join(', ') || 'none found'}) is used.` : `${form.keys.join(', ')}`}</span></div>
            )}
          </fieldset>
          <fieldset className="card"><legend>A row that cannot be loaded</legend>
            <label className="check"><input type="radio" name="im-onerr" checked={form.onError === 'stop'} onChange={() => set({ onError: 'stop' })} /> Stop and report the row number</label>
            <label className="check"><input type="radio" name="im-onerr" checked={form.onError === 'skip'} onChange={() => set({ onError: 'skip' })} data-testid="onerr-skip" /> Skip it and write it to a rejects file</label>
            {form.onError === 'skip' && <PathField id="im-rejects" label="Rejects file" value={form.rejectsPath} onChange={(v) => set({ rejectsPath: v })} save={{ filename: 'rejects.csv' }} placeholder="/full/path/rejects.csv" />}
          </fieldset>
          <div className="checks">
            <label className="check"><input type="checkbox" checked={form.bulk} onChange={(e) => set({ bulk: e.target.checked })} data-testid="bulk" /> Bulk mode: fastest load (COPY on PostgreSQL, bigger batches elsewhere)</label>
            <label className="check"><input type="checkbox" checked={form.dryRun} onChange={(e) => set({ dryRun: e.target.checked })} data-testid="dry-run" /> Dry run: read and convert everything, write nothing</label>
          </div>
          <div className="field" style={{ maxWidth: 220 }}><label htmlFor="im-batch">Rows per batch</label><input id="im-batch" className="input" inputMode="numeric" value={form.batchSize} placeholder="core default" onChange={(e) => set({ batchSize: e.target.value })} /></div>
        </>
      )}

      {step === 'review' && (
        <>
          <dl className="kv" data-testid="import-summary">
            <dt>File</dt><dd className="mono">{form.path}</dd>
            <dt>Read as</dt><dd>{data?.file.format} · {data?.file.encoding ?? 'utf-8'}{data?.file.delimiter ? ` · delimiter ${data.file.delimiter === '\t' ? 'tab' : data.file.delimiter}` : ''} · {data?.file.hasHeader ? 'has a header' : 'no header'}</dd>
            <dt>Into</dt><dd>{schema ? `${schema}.` : ''}{targetTable}</dd>
            <dt>Existing rows</dt><dd>{POLICY_TEXT[form.policy]}</dd>
            <dt>Bad rows</dt><dd>{form.onError === 'stop' ? 'Stop at the first one' : `Skip, rejects go to ${form.rejectsPath}`}</dd>
            <dt>Mode</dt><dd>{form.bulk ? 'Bulk' : 'Normal'}{form.dryRun ? ', dry run (nothing is written)' : ''}</dd>
          </dl>
          <h3>Cast report</h3>
          {lines.length === 0 ? <p className="muted">No column is mapped yet.</p> : (
            <table className="grid-table" aria-label="Cast report">
              <thead><tr><th>File column</th><th>Table column</th><th>Type</th><th>Values that will not convert</th></tr></thead>
              <tbody>{lines.map((l) => <tr key={l.source} data-failed={l.failed > 0}><td>{l.source}</td><td>{l.target}</td><td>{l.targetType}</td><td>{l.failed > 0 ? <strong>{l.failed}{l.example ? ` (for example ${l.example})` : ''}</strong> : '0'}</td></tr>)}</tbody>
            </table>
          )}
          {failures > 0 && <p className="banner warn" data-testid="cast-warning"><AlertTriangle size={14} aria-hidden /> {failures.toLocaleString('en-US')} value{failures === 1 ? '' : 's'} will not convert. {form.onError === 'stop' ? 'The import stops at the first one. Go back to skip bad rows, or fix the mapping.' : 'Those rows go to the rejects file.'}</p>}
          <p className={`mode-note ${conn?.mode ?? ''}`}>{modeLine(conn?.mode ?? null)}</p>
          {conn?.mode === 'ask' && !form.dryRun && <label className="check"><input type="checkbox" checked={approved} onChange={(e) => setApproved(e.target.checked)} data-testid="import-approve" /> I approve loading this data into {targetTable}.</label>}
          {issues.map((i) => <p key={i.field} className="field-error" role="alert">{i.text}</p>)}
          {error && <p className="banner danger" role="alert" data-testid="import-error"><span><strong>{error.message}</strong>{error.hint ? ` ${error.hint}` : ''}</span></p>}
        </>
      )}

      {step === 'running' && taskId && <TaskFollower taskId={taskId} onDone={close} onOpenTable={() => {
        useWorkspace.getState().openTable(connectionId, { schema, name: targetTable, kind: 'table', ...(table?.catalog ? { catalog: table.catalog } : {}) }, true)
        close()
      }} />}
    </Dialog>
  )
}

const FILE_TYPES: readonly { readonly id: ImportForm['format']; readonly label: string; readonly pattern: string }[] = [
  { id: '', label: 'Any', pattern: '*.csv;*.tsv;*.json;*.jsonl;*.xlsx;*.sql' },
  { id: 'csv', label: 'CSV', pattern: '*.csv;*.csv.gz' },
  { id: 'tsv', label: 'TSV', pattern: '*.tsv;*.tsv.gz' },
  { id: 'json', label: 'JSON', pattern: '*.json' },
  { id: 'jsonl', label: 'JSON Lines', pattern: '*.jsonl;*.ndjson' },
  { id: 'xlsx', label: 'Excel', pattern: '*.xlsx' },
  { id: 'sql', label: 'SQL INSERTs', pattern: '*.sql' },
]
/** The file dialog's filter for the chosen type, so "JSON" shows only JSON files. */
const fileFilter = (format: ImportForm['format']): { name: string; pattern: string } => { const t = FILE_TYPES.find((x) => x.id === format) ?? FILE_TYPES[0]; return { name: t?.label ?? 'Data files', pattern: t?.pattern ?? '' } }

const fileBase = (p: string): string => (p.split(/[\\/]/).pop() ?? '').replace(/(\.gz)?$/i, '').replace(/\.[^.]*$/, '')

function PreviewTable({ data }: { data: tr.Preview }) {
  const cols = data.columns ?? []
  const rows = (data.rows ?? []).slice(0, 8)
  return (
    <div data-testid="import-preview">
      <p className="muted" data-testid="detected">Detected: {data.file.format}, {data.file.encoding ?? 'utf-8'}{data.file.delimiter ? `, delimiter ${data.file.delimiter === '\t' ? 'tab' : `"${data.file.delimiter}"`}` : ''}, {data.file.hasHeader ? 'header row' : 'no header row'}. Looked at {data.sampled.toLocaleString('en-US')} row{data.sampled === 1 ? '' : 's'}.</p>
      <div className="table-wrap"><table className="grid-table" aria-label="First rows of the file">
        <thead><tr>{cols.map((c) => <th key={c.index}>{c.name}<br /><span className="muted">{c.sqlType || c.type}{c.nulls > 0 ? ` · ${c.nulls} empty` : ''}</span></th>)}</tr></thead>
        <tbody>{rows.map((r, i) => <tr key={i}>{cols.map((c, ci) => <td key={c.index} className={r?.[ci] == null ? 'muted' : ''}>{r?.[ci] ?? 'NULL'}</td>)}</tr>)}</tbody>
      </table></div>
    </div>
  )
}

function MappingTable({ data, form, mapping, targetCols, set }: { data: tr.Preview; form: ImportForm; mapping: Readonly<Record<string, string>>; targetCols: readonly string[]; set: (p: Partial<ImportForm>) => void }) {
  const lines = castLines(data)
  const change = (source: string, target: string) => set({ mappingTouched: true, mapping: { ...mapping, [source]: target } })
  return (
    <div>
      <h3>Column mapping</h3>
      <table className="grid-table" aria-label="Column mapping">
        <thead><tr><th>File column</th><th>Goes to</th><th>Type</th><th>Does not convert</th></tr></thead>
        <tbody>{(data.columns ?? []).map((c) => {
          const line = lines.find((l) => l.source === c.name)
          return (
            <tr key={c.index}><td>{c.name}</td>
              <td><select className="input" aria-label={`Target of ${c.name}`} value={mapping[c.name] ?? ''} onChange={(e) => change(c.name, e.target.value)}><option value="">(skip this column)</option>{targetCols.map((t) => <option key={t}>{t}</option>)}</select></td>
              <td>{line?.targetType ?? ''}</td><td>{line ? (line.failed > 0 ? <strong>{line.failed}{line.example ? ` (e.g. ${line.example})` : ''}</strong> : '0') : ''}</td></tr>
          )
        })}</tbody>
      </table>
      {(data.target?.unmappedFileColumns ?? []).length > 0 && !form.mappingTouched && <p className="muted">Left out: {(data.target?.unmappedFileColumns ?? []).join(', ')}.</p>}
    </div>
  )
}
