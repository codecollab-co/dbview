import { useState } from 'react'
import { AlertTriangle } from 'lucide-react'
import { GENERATORS, testDataApi, type GenerateRequest, type Preview } from '../../api/testdata'
import { CoreError, errorMessage, type ConnectionId, type ObjectRef } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { useConnections } from '../../state/connections'
import { modeLine, TaskFollower, track } from './parts'
import { useTransfer } from './store'

const MAX_ROWS = 1_000_000
type Failure = { readonly message: string; readonly hint?: string }
const failure = (e: unknown): Failure => (e instanceof CoreError ? { message: e.message, ...(e.hint ? { hint: e.hint } : {}) } : { message: errorMessage(e) })

/** The "number" fields are text while typed; this returns the number, or null when it is not one in range. */
const wholeNumber = (text: string, min: number, max: number): number | null => {
  const n = Number(text)
  return text.trim() !== '' && Number.isInteger(n) && n >= min && n <= max ? n : null
}

/** Generate Test Data: how many rows, a preview of what would be written (first 20 rows, the generator of each column), then a task. */
export function GenerateDialog({ connectionId, table }: { connectionId: ConnectionId; table: ObjectRef }) {
  const close = useTransfer((s) => s.close)
  const conn = useConnections((s) => s.items.find((c) => c.id === connectionId))
  const [rows, setRows] = useState('100')
  const [seed, setSeed] = useState('')
  const [nullPercent, setNullPercent] = useState('')
  const [rules, setRules] = useState<Readonly<Record<string, string>>>({})
  const [preview, setPreview] = useState<Preview | null>(null)
  const [busy, setBusy] = useState<'preview' | 'generate' | null>(null)
  const [approved, setApproved] = useState(false)
  const [error, setError] = useState<Failure | null>(null)
  const [taskId, setTaskId] = useState<string | null>(null)
  const readOnly = conn?.mode === 'read-only'
  const rowCount = wholeNumber(rows, 1, MAX_ROWS)
  const seedValue = seed.trim() === '' ? undefined : wholeNumber(seed, 1, Number.MAX_SAFE_INTEGER)
  const nullPct = nullPercent.trim() === '' ? undefined : wholeNumber(nullPercent, 0, 100)
  const problem = rowCount === null ? `Rows must be a whole number from 1 to ${MAX_ROWS.toLocaleString('en-US')}.` : seedValue === null ? 'The seed must be a whole number from 1.' : nullPct === null ? 'Share of NULL must be a whole number from 0 to 100.' : null

  const request = (chosen: Readonly<Record<string, string>>): GenerateRequest | null => {
    if (problem !== null || rowCount === null) return null
    const columns = Object.entries(chosen).flatMap(([column, g]) => { const generator = GENERATORS.find((x) => x === g); return generator && generator !== 'auto' ? [{ column, generator }] : [] })
    return {
      connectionId, table: table.name, rows: rowCount, ...(table.schema ? { schema: table.schema } : {}), ...(table.catalog ? { database: table.catalog } : {}),
      ...(seedValue ? { seed: seedValue } : {}), ...(nullPct != null ? { nullRatio: nullPct / 100 } : {}), ...(columns.length > 0 ? { columns } : {}),
    }
  }
  const run = async (what: 'preview' | 'generate', chosen: Readonly<Record<string, string>> = rules): Promise<void> => {
    const req = request(chosen)
    if (!req) return
    setError(null); setBusy(what)
    try {
      const api = await testDataApi()
      if (what === 'preview') setPreview(await api.preview(req))
      else setTaskId(track(await api.generate({ ...req, ...(conn?.mode === 'ask' ? { approved: true } : {}) })))
    } catch (e) { setError(failure(e)) } finally { setBusy(null) }
  }
  const pick = (column: string, generator: string): void => { const next = { ...rules, [column]: generator }; setRules(next); void run('preview', next) }

  return (
    <Dialog title="Generate test data" onClose={close} className="big wizard" footer={taskId ? undefined : <>
      <button className="btn" onClick={close}>Cancel</button>
      <button className="btn" disabled={problem !== null || busy !== null} onClick={() => { void run('preview') }} data-testid="gen-preview">{busy === 'preview' ? 'Reading…' : 'Preview'}</button>
      <button className="btn primary" disabled={problem !== null || busy !== null || readOnly || (conn?.mode === 'ask' && !approved)} onClick={() => { void run('generate') }} data-testid="gen-start">{busy === 'generate' ? 'Starting…' : `Generate ${rowCount?.toLocaleString('en-US') ?? ''} rows`}</button>
    </>}>
      <p className="muted" data-testid="gen-target">Table <strong>{table.schema ? `${table.schema}.` : ''}{table.name}</strong> on {conn?.name ?? 'the connection'}. The rows are made up; the same seed gives the same rows.</p>
      {taskId ? <TaskFollower taskId={taskId} onDone={close} /> : (
        <>
          {readOnly && <p className="banner danger" role="alert" data-testid="gen-readonly"><AlertTriangle size={16} aria-hidden /> This connection is read-only, so DBView will not write rows into it. Preview still works. To generate, edit the connection and set its mode to Ask or Full.</p>}
          <div className="form-grid cols3">
            <div className="field"><label htmlFor="gen-rows">Rows</label><input id="gen-rows" className="input" inputMode="numeric" value={rows} onChange={(e) => { setRows(e.target.value); setPreview(null) }} aria-invalid={rowCount === null ? true : undefined} /></div>
            <div className="field"><label htmlFor="gen-seed">Seed</label><input id="gen-seed" className="input" inputMode="numeric" value={seed} placeholder="1" onChange={(e) => { setSeed(e.target.value); setPreview(null) }} /></div>
            <div className="field"><label htmlFor="gen-null">Share of NULL (%)</label><input id="gen-null" className="input" inputMode="numeric" value={nullPercent} placeholder="10" onChange={(e) => { setNullPercent(e.target.value); setPreview(null) }} /></div>
          </div>
          {problem && <p className="field-error" role="alert">{problem}</p>}
          {preview === null && !error && <p className="muted">Choose Preview to see the first rows and which generator each column gets.</p>}
          {preview && <PreviewTable preview={preview} rules={rules} onPick={pick} />}
          <p className={`mode-note ${conn?.mode ?? ''}`}>{modeLine(conn?.mode ?? null)}</p>
          {conn?.mode === 'ask' && <label className="check"><input type="checkbox" checked={approved} onChange={(e) => setApproved(e.target.checked)} data-testid="gen-approve" /> I approve writing these rows into {table.name}.</label>}
          {error && <p className="banner danger" role="alert" data-testid="gen-error"><span><strong>{error.message}</strong>{error.hint ? ` ${error.hint}` : ''}</span></p>}
        </>
      )}
    </Dialog>
  )
}

function PreviewTable({ preview, rules, onPick }: { preview: Preview; rules: Readonly<Record<string, string>>; onPick: (column: string, generator: string) => void }) {
  return (
    <div className="gen-preview" data-testid="gen-preview-result">
      {preview.warnings.map((w) => <p key={w} className="banner warn">{w}</p>)}
      {preview.skipped.length > 0 && <p className="muted">Left to the server: {preview.skipped.map((s) => `${s.column} (${s.reason})`).join(', ')}.</p>}
      <div className="table-wrap"><table className="grid-table" aria-label="Generated columns">
        <thead><tr><th>Column</th><th>Type</th><th>Generator</th><th>Note</th></tr></thead>
        <tbody>{preview.columns.map((c) => (
          <tr key={c.name}><td>{c.name}</td><td>{c.type}</td>
            <td><select className="input" aria-label={`Generator of ${c.name}`} value={rules[c.name] ?? 'auto'} onChange={(e) => onPick(c.name, e.target.value)}>
              <option value="auto">{rules[c.name] ? 'auto' : `auto (${c.generator})`}</option>
              {GENERATORS.filter((g) => g !== 'auto').map((g) => <option key={g} value={g}>{g}</option>)}
            </select></td>
            <td className="muted">{[c.unique ? 'unique' : '', c.nullable ? '' : 'not null', c.note ?? ''].filter(Boolean).join(', ')}</td></tr>
        ))}</tbody>
      </table></div>
      <p className="muted" data-testid="gen-sample-note">First {preview.sample.length} of {preview.rows.toLocaleString('en-US')} rows, seed {preview.seed}.</p>
      <div className="table-wrap"><table className="grid-table" aria-label="Sample rows">
        <thead><tr>{preview.columns.map((c) => <th key={c.name}>{c.name}</th>)}</tr></thead>
        <tbody>{preview.sample.map((r, i) => <tr key={i}>{r.map((v, ci) => <td key={ci} className={v === null ? 'muted' : ''}>{v ?? 'NULL'}</td>)}</tr>)}</tbody>
      </table></div>
    </div>
  )
}
