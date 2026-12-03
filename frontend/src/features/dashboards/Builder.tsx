import { ArrowLeft, Play, Sparkles, Square } from 'lucide-react'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { CHART_TYPES, dashboardsApi, type Aggregate, type ChartDraft, type ChartOptions, type ChartResult, type ChartType, type Mapping, type ParamType, type ParamValues, type Suggestion } from '../../api/dashboards'
import { CoreError, errorMessage, type Provider } from '../../api/types'
import { ErrorState } from '../../components/States'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { ChartBody } from './ChartBody'
import { CHART_LABEL, guessMapping } from './model'
import { Filters } from './Filters'
import { initialValues, missing, syncParams } from './params'
import { useDash, type Screen } from './store'

const AGGREGATES: readonly Aggregate[] = ['first', 'last', 'sum', 'avg', 'min', 'max', 'count']
const PARAM_TYPES: readonly ParamType[] = ['text', 'number', 'date', 'bool', 'daterange']

const columnsOf = (r: ChartResult | null) => r?.columns.map((c) => c.name) ?? []

/** A label and its control as siblings, so the control's accessible name is the label alone. */
function Field({ label, children }: { label: string; children: (id: string) => React.ReactNode }) {
  const id = useId()
  return <div className="field"><label htmlFor={id}>{label}</label>{children(id)}</div>
}

function Pick({ label, value, options, onChange, none }: { label: string; value: string | undefined; options: readonly string[]; onChange: (v: string) => void; none?: string }) {
  const list = value && !options.includes(value) ? [value, ...options] : options
  return (
    <Field label={label}>
      {(id) => (
        <select id={id} className="input" value={value ?? ''} onChange={(e) => onChange(e.target.value)}>
          {none !== undefined ? <option value="">{none}</option> : value === undefined || value === '' ? <option value="">Choose…</option> : null}
          {list.map((c) => <option key={c} value={c}>{c}</option>)}
        </select>
      )}
    </Field>
  )
}

function Checks({ label, picked, options, onChange }: { label: string; picked: readonly string[]; options: readonly string[]; onChange: (v: readonly string[]) => void }) {
  return (
    <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
      <legend className="label">{label}</legend>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px 12px' }}>
        {options.map((c) => (
          <label key={c} style={{ display: 'inline-flex', gap: 4, alignItems: 'center' }}>
            <input type="checkbox" checked={picked.includes(c)} onChange={(e) => onChange(e.target.checked ? [...picked, c] : picked.filter((x) => x !== c))} />{c}
          </label>
        ))}
      </div>
    </fieldset>
  )
}

export function Builder({ draft: initial, then }: { draft: ChartDraft; then: Extract<Screen, { kind: 'builder' }>['then'] }) {
  const connections = useConnections((s) => s.items)
  const go = useDash((s) => s.go)
  const putChart = useDash((s) => s.putChart)
  const reload = useDash((s) => s.reload)
  const toast = useUi((s) => s.toast)
  const [chart, setChart] = useState<ChartDraft>(initial)
  const [values, setValues] = useState<ParamValues>(() => initialValues(syncParams(initial.sql, initial.params)))
  const [result, setResult] = useState<ChartResult | null>(null)
  const [state, setState] = useState<{ kind: 'idle' } | { kind: 'running' } | { kind: 'error'; error: Error }>({ kind: 'idle' })
  const [saving, setSaving] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const [providers, setProviders] = useState<readonly Provider[]>([])
  const [providerId, setProviderId] = useState('')
  const [suggesting, setSuggesting] = useState(false)
  const [suggestion, setSuggestion] = useState<Suggestion | null>(null)
  const runId = useRef('')
  const abort = useRef<AbortController | null>(null)
  const cols = columnsOf(result)
  const params = useMemo(() => syncParams(chart.sql, chart.params), [chart.sql, chart.params])
  const patch = (p: Partial<ChartDraft>) => setChart((c) => ({ ...c, ...p }))
  const setOpt = (p: Partial<ChartOptions>) => setChart((c) => ({ ...c, options: { ...c.options, ...p } }))
  const setMap = (p: Partial<Mapping>) => setChart((c) => ({ ...c, mapping: { ...c.mapping, ...p } }))
  const type = chart.type
  const m = chart.mapping

  useEffect(() => { void getApi().listProviders().then((p) => { setProviders(p); setProviderId((id) => id || p[0]?.id || '') }).catch(() => undefined) }, [])
  useEffect(() => () => { abort.current?.abort() }, [])

  const run = async () => {
    const need = missing(params, values)
    if (need.length > 0) { setState({ kind: 'error', error: new Error(`Fill in the variable${need.length > 1 ? 's' : ''} ${need.join(', ')} first.`) }); return }
    if (!chart.connectionId) { setState({ kind: 'error', error: new Error('Choose a connection first.') }); return }
    abort.current?.abort()
    const a = new AbortController()
    abort.current = a
    runId.current = `b-${Date.now().toString(36)}`
    setState({ kind: 'running' })
    try {
      const api = await dashboardsApi()
      const r = await api.previewChart({ chart: { ...chart, params }, params: values, rowLimit: 2000, runId: runId.current, signal: a.signal })
      setResult(r)
      setState({ kind: 'idle' })
      setChart((c) => {
        const have = Object.keys(c.mapping).length > 0 && [c.mapping.x, ...(c.mapping.y ?? [])].every((n) => !n || r.columns.some((col) => col.name === n))
        return have ? { ...c, params } : { ...c, params, mapping: guessMapping(c.type, r) }
      })
    } catch (e) {
      if (a.signal.aborted) { setState({ kind: 'idle' }); return }
      setState({ kind: 'error', error: e instanceof Error ? e : new Error(String(e)) })
    }
  }
  const stop = () => {
    abort.current?.abort()
    void dashboardsApi().then((api) => api.cancelRun(runId.current)).catch(() => undefined)
    setState({ kind: 'idle' })
  }

  const pickType = (t: ChartType) => setChart((c) => ({ ...c, type: t, mapping: result ? guessMapping(t, result) : {}, options: { ...c.options, stacked: t === 'bar' || t === 'area' ? c.options.stacked : false } }))

  const save = async () => {
    setProblem(null)
    if (chart.name.trim() === '') { setProblem('Give the chart a name.'); return }
    setSaving(true)
    try {
      const api = await dashboardsApi()
      const saved = await api.saveChart({ ...chart, name: chart.name.trim(), params })
      putChart(saved)
      void reload()
      toast(`Saved the chart "${saved.name}".`)
      go(then.kind === 'dashboard' ? { kind: 'dashboard', id: then.id, edit: true, addChartId: chart.id ? undefined : saved.id } as Screen : { kind: 'list' })
    } catch (e) { setProblem(errorMessage(e)) } finally { setSaving(false) }
  }

  const suggest = async () => {
    const conn = connections.find((c) => c.id === chart.connectionId)
    if (!result || !conn) return
    setSuggesting(true)
    setSuggestion(null)
    try {
      const api = await dashboardsApi()
      setSuggestion(await api.suggestChart({ providerId, connection: conn.name, sql: chart.sql, columns: result.columns, rows: result.rows }))
    } catch (e) { toast(errorMessage(e), 'danger') } finally { setSuggesting(false) }
  }
  const apply = (s: Suggestion) => {
    setChart((c) => ({ ...c, type: s.type, mapping: s.mapping, options: { ...c.options, ...s.options }, ...(c.name === '' ? { name: s.name } : {}), ...(s.sql ? { sql: s.sql } : {}) }))
    if (s.sql) setResult(null) // the SQL changed: run it again before trusting the columns
    setSuggestion(null)
  }

  const showTable = type === 'table'
  return (
    <div className="dash" data-testid="builder">
      <div className="dash-bar">
        <button className="btn ghost" onClick={() => go(then)}><ArrowLeft size={14} aria-hidden /> Back</button>
        <h2>{chart.id ? 'Edit chart' : 'New chart'}</h2>
        <span className="grow" />
        {problem && <span className="field-error" role="alert">{problem}</span>}
        <button className="btn primary" disabled={saving} onClick={() => void save()}>Save chart</button>
      </div>
      <div className="builder">
        <div className="builder-side">
          <div className="field"><label htmlFor="c-name">Name</label><input id="c-name" className="input" value={chart.name} maxLength={120} onChange={(e) => patch({ name: e.target.value })} /></div>
          <div className="field">
            <label htmlFor="c-conn">Connection</label>
            <select id="c-conn" className="input" value={chart.connectionId} onChange={(e) => { patch({ connectionId: e.target.value }); setResult(null) }}>
              <option value="">Choose…</option>
              {connections.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </div>
          {(chart.database || chart.schema) && <p className="muted" style={{ margin: 0 }}>Runs in {[chart.database, chart.schema].filter(Boolean).join(' / ')}.</p>}
          <div className="field">
            <label htmlFor="c-sql">SQL (a read; use {'{{name}}'} for a variable)</label>
            <textarea id="c-sql" className="sql" spellCheck={false} value={chart.sql} onChange={(e) => patch({ sql: e.target.value })} onBlur={() => patch({ params })} />
          </div>
          {params.length > 0 && (
            <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
              <legend className="label">Variables</legend>
              {params.map((p) => (
                <div key={p.name} className="row2" style={{ marginBottom: 4 }}>
                  <span className="mono" style={{ alignSelf: 'center' }}>{p.name}</span>
                  <select className="input" aria-label={`Type of ${p.name}`} value={p.type} onChange={(e) => setChart((c) => ({ ...c, params: params.map((d) => (d.name === p.name ? { ...d, type: e.target.value as ParamType, default: undefined } : d)) }))}>
                    {PARAM_TYPES.map((t) => <option key={t} value={t}>{t === 'daterange' ? 'date range' : t}</option>)}
                  </select>
                </div>
              ))}
              <Filters defs={params} values={values} idPrefix="b" onChange={(n, v) => setValues((c) => ({ ...c, [n]: v }))} />
            </fieldset>
          )}
          <div style={{ display: 'flex', gap: 8 }}>
            {state.kind === 'running'
              ? <button className="btn" onClick={stop}><Square size={14} aria-hidden /> Stop</button>
              : <button className="btn primary" onClick={() => void run()} disabled={chart.sql.trim() === ''}><Play size={14} aria-hidden /> Run</button>}
            <div className="field" style={{ flex: 1 }}>
              <label className="sr-only" htmlFor="c-limit">Row limit</label>
              <input id="c-limit" className="input" type="number" min={1} max={50000} placeholder="Row limit (5000)" value={chart.rowLimit ?? ''} onChange={(e) => patch({ rowLimit: e.target.value === '' ? undefined : Number(e.target.value) })} />
            </div>
          </div>

          <div role="group" aria-label="Chart type">
            <span className="label" style={{ fontWeight: 600 }}>Type</span>
            <div className="type-grid" style={{ marginTop: 4 }}>
              {CHART_TYPES.map((t) => <button key={t} aria-pressed={type === t} onClick={() => pickType(t)}>{CHART_LABEL[t]}</button>)}
            </div>
          </div>

          {cols.length === 0 && <p className="muted">Run the query to choose the columns.</p>}
          {cols.length > 0 && (
            <>
              {(type === 'bar' || type === 'line' || type === 'area') && (
                <>
                  <Pick label="X axis" value={m.x} options={cols} onChange={(v) => setMap({ x: v })} />
                  <Checks label="Y values" picked={m.y ?? []} options={cols} onChange={(y) => setMap({ y, y2: (m.y2 ?? []).filter((c) => y.includes(c)) })} />
                  <Pick label="Split into series by" value={m.series} options={cols} none="No split" onChange={(v) => setMap({ series: v || undefined })} />
                  {(m.y ?? []).length >= 2 && !m.series && !chart.options.stacked && (
                    <Checks label="Draw on the right axis (a second scale; use with care)" picked={m.y2 ?? []} options={m.y ?? []} onChange={(y2) => setMap({ y2 })} />
                  )}
                </>
              )}
              {(type === 'pie' || type === 'donut') && (
                <>
                  <Pick label="Slice label" value={m.x} options={cols} onChange={(v) => setMap({ x: v })} />
                  <Pick label="Slice size" value={m.y?.[0]} options={cols} onChange={(v) => setMap({ y: [v] })} />
                </>
              )}
              {type === 'scatter' && (
                <>
                  <Pick label="X" value={m.x} options={cols} onChange={(v) => setMap({ x: v })} />
                  <Pick label="Y" value={m.y?.[0]} options={cols} onChange={(v) => setMap({ y: [v] })} />
                  <Pick label="Colour by" value={m.series} options={cols} none="Nothing" onChange={(v) => setMap({ series: v || undefined })} />
                </>
              )}
              {type === 'heatmap' && (
                <>
                  <Pick label="Columns of the grid" value={m.x} options={cols} onChange={(v) => setMap({ x: v })} />
                  <Pick label="Rows of the grid" value={m.series} options={cols} onChange={(v) => setMap({ series: v })} />
                  <Pick label="Cell value" value={m.y?.[0]} options={cols} onChange={(v) => setMap({ y: [v] })} />
                </>
              )}
              {type === 'number' && (
                <>
                  <Pick label="Value" value={m.y?.[0]} options={cols} onChange={(v) => setMap({ y: [v] })} />
                  <Field label="Of all rows, show the">
                    {(id) => <select id={id} className="input" value={chart.options.aggregate ?? 'first'} onChange={(e) => setOpt({ aggregate: e.target.value as Aggregate })}>{AGGREGATES.map((a) => <option key={a} value={a}>{a === 'first' ? 'first value' : a === 'last' ? 'last value' : a}</option>)}</select>}
                  </Field>
                </>
              )}
              {showTable && <Checks label="Columns (none selected: all)" picked={m.y ?? []} options={cols} onChange={(y) => setMap({ y })} />}
            </>
          )}

          <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
            <legend className="label">Look</legend>
            <div className="row2">
              <Field label="Colours">{(id) => <select id={id} className="input" value={chart.options.palette ?? 'default'} onChange={(e) => setOpt({ palette: e.target.value === 'warm' ? 'warm' : 'default' })}><option value="default">Default</option><option value="warm">Warm</option></select>}</Field>
              <Field label="Legend">{(id) => <select id={id} className="input" value={chart.options.legend ?? 'bottom'} onChange={(e) => setOpt({ legend: e.target.value as ChartOptions['legend'] })}><option value="bottom">Bottom</option><option value="right">Right</option><option value="top">Top</option><option value="none">Hidden</option></select>}</Field>
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px 14px', margin: '6px 0' }}>
              {(type === 'bar' || type === 'area') && <label><input type="checkbox" checked={Boolean(chart.options.stacked)} onChange={(e) => { setOpt({ stacked: e.target.checked }); if (e.target.checked) setMap({ y2: [] }) }} /> Stacked</label>}
              {(type === 'line' || type === 'area') && <label><input type="checkbox" checked={Boolean(chart.options.smooth)} onChange={(e) => setOpt({ smooth: e.target.checked })} /> Smooth lines</label>}
              <label><input type="checkbox" checked={Boolean(chart.options.labels)} onChange={(e) => setOpt({ labels: e.target.checked })} /> Value labels</label>
            </div>
            <div className="row2">
              <Field label="Prefix">{(id) => <input id={id} className="input" value={chart.options.prefix ?? ''} maxLength={12} onChange={(e) => setOpt({ prefix: e.target.value })} />}</Field>
              <Field label="Suffix">{(id) => <input id={id} className="input" value={chart.options.suffix ?? ''} maxLength={12} onChange={(e) => setOpt({ suffix: e.target.value })} />}</Field>
              <Field label="X title">{(id) => <input id={id} className="input" value={chart.options.xTitle ?? ''} maxLength={60} onChange={(e) => setOpt({ xTitle: e.target.value })} />}</Field>
              <Field label="Y title">{(id) => <input id={id} className="input" value={chart.options.yTitle ?? ''} maxLength={60} onChange={(e) => setOpt({ yTitle: e.target.value })} />}</Field>
              <Field label="Decimals">{(id) => <input id={id} className="input" type="number" min={0} max={8} value={chart.options.decimals ?? ''} onChange={(e) => setOpt({ decimals: e.target.value === '' ? undefined : Number(e.target.value) })} />}</Field>
            </div>
          </fieldset>

          <div className="callout">
            <strong>Suggest a chart</strong>
            <p className="muted" style={{ margin: '4px 0' }}>The AI sees the column names and a few rows (if the connection allows it) and proposes a chart. Nothing runs until you press Run.</p>
            {providers.length === 0 ? <span className="muted">Add an AI provider in the settings to use this.</span> : (
              <div style={{ display: 'flex', gap: 8 }}>
                <select className="input" aria-label="AI provider" value={providerId} onChange={(e) => setProviderId(e.target.value)}>{providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select>
                <button className="btn" disabled={!result || suggesting} title={result ? undefined : 'Run the query first.'} onClick={() => void suggest()}><Sparkles size={14} aria-hidden /> {suggesting ? 'Thinking…' : 'Suggest'}</button>
              </div>
            )}
            {suggestion && (
              <div role="status" style={{ marginTop: 8 }} data-testid="suggestion">
                <p style={{ margin: 0 }}><strong>{suggestion.name}</strong>: a {CHART_LABEL[suggestion.type].toLowerCase()} chart. {suggestion.notes.join(' ')}</p>
                {suggestion.sql && <pre className="mono" style={{ whiteSpace: 'pre-wrap', margin: '4px 0' }}>{suggestion.sql}</pre>}
                <button className="btn primary" onClick={() => apply(suggestion)}>Use this</button>
              </div>
            )}
          </div>
        </div>
        <div className="builder-main">
          <div className="preview" aria-label="Preview" aria-busy={state.kind === 'running'}>
            {state.kind === 'running' && <div className="viz-msg" role="status"><strong>Running…</strong></div>}
            {state.kind === 'error' && <ErrorState error={state.error instanceof CoreError ? state.error : { message: state.error.message }} onRetry={() => void run()} />}
            {state.kind === 'idle' && !result && <div className="viz-msg"><strong>No preview yet</strong><span>Write a query and press Run.</span></div>}
            {state.kind === 'idle' && result && <ChartBody chart={chart} result={result} />}
          </div>
          {result && <span className="muted" role="status">{result.rowCount.toLocaleString()} row{result.rowCount === 1 ? '' : 's'}{result.truncated ? ` (preview limited to ${result.rowLimit.toLocaleString()})` : ''}, {result.durationMs} ms. {result.warnings.join(' ')}</span>}
        </div>
      </div>
    </div>
  )
}
