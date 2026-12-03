import { useMemo, useRef, useState } from 'react'
import { CircleAlert, CircleCheck } from 'lucide-react'
import { Dialog } from '../../components/Dialog'
import { errorMessage, isCoreError, SWATCHES, type ConnectionId, type DatabaseType, type TestReport } from '../../api/types'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useGroups } from '../../state/groups'
import { useNavPrefs } from '../../state/navPrefs'
import { useUi } from '../../state/ui'
import { hostKeyOf } from '../../lib/hostKey'
import { emptyForm, formOf, nextColor, validate, type ConnectionForm, type FormErrors } from './schema'
import { CREDENTIAL_KINDS, credentialOf, kindOf, TUNNEL_KINDS, tunnelChanged } from './tunnel'
import { TrustPrompt } from './TrustPrompt'
import { formatConnectionUrl, parseConnectionUrl } from './connectionUrl'
import { openAndExpand } from './openAfterSave'
import { DRIVER_COMMAND, JDBC_IDS } from './typeCatalog'
import { TypeList } from './TypeList'

type Test = { readonly kind: 'idle' } | { readonly kind: 'running' } | { readonly kind: 'done'; readonly report: TestReport } | { readonly kind: 'error'; readonly message: string }

function Field({ id, label, error, children }: { id: string; label: string; error?: string; children: React.ReactNode }) {
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children}
      {error && <span id={`${id}-err`} className="field-error">{error}</span>}
    </div>
  )
}

/** The core names the field it refused (`detail: "field: tunnelSecret"`); this maps that to the form's keys. */
const FIELD_OF: Readonly<Record<string, keyof ConnectionForm>> = { tunnelSecret: 'tunnelSecret', password: 'secret', user: 'user', host: 'host', port: 'port', database: 'database', name: 'name', options: 'options' }
export const fieldOf = (e: unknown): keyof ConnectionForm | undefined => { const m = isCoreError(e) && e.detail ? /^field: ([\w.]+)/.exec(e.detail) : null; return m?.[1] ? FIELD_OF[m[1]] : undefined }

export function ConnectionDialog({ editId, copyOf, groupId, database, typeId }: { editId: ConnectionId | null; copyOf: ConnectionId | null; groupId?: string; database?: string; typeId?: string }) {
  const { types, items, save } = useConnections()
  const close = useUi((s) => s.closeDialog)
  const toast = useUi((s) => s.toast)
  const editing = useMemo(() => items.find((c) => c.id === editId) ?? null, [items, editId])
  const source = useMemo(() => editing ?? items.find((c) => c.id === copyOf) ?? null, [editing, items, copyOf])
  const [type, setType] = useState<DatabaseType | null>(() => (source ? (types.find((t) => t.id === source.typeId) ?? null) : (types.find((t) => t.id === typeId) ?? null)))
  const formFor = (t: DatabaseType): ConnectionForm => {
    const used = items.map((c) => c.color)
    if (editing) return formOf(editing)
    // A copy keeps the settings but gets its own id, name and colour. Secrets are not readable here, so they are typed again.
    if (source) return { ...formOf(source), id: '', name: `${source.name} copy`, color: nextColor(used), groupId: groupId ?? source.groupId, database: database ?? source.database }
    return { ...emptyForm(t, used), groupId: groupId ?? '' }
  }
  const [form, setForm] = useState<ConnectionForm | null>(() => (type ? formFor(type) : null))
  const pick = (t: DatabaseType) => { setType(t); setForm(formFor(t)) }
  const [errors, setErrors] = useState<FormErrors>({})
  const [test, setTest] = useState<Test>({ kind: 'idle' })
  const [saving, setSaving] = useState(false)
  const groups = useGroups((s) => s.items)
  const [watermark, setWatermark] = useState(() => (editing ? (useNavPrefs.getState().watermarks[editing.id] ?? '') : ''))
  /** What is typed in the URL field while it has focus or does not parse; null shows the URL built from the fields. */
  const [urlDraft, setUrlDraft] = useState<string | null>(null)
  const [urlNote, setUrlNote] = useState<{ readonly tone: 'error' | 'info'; readonly text: string } | null>(null)
  const [open, setOpen] = useState<Readonly<Record<string, boolean>>>(() => ({ ssh: !!form?.tunnelKind }))
  const reportRef = useRef<HTMLDivElement>(null)
  // A saved password is never carried to a different server: the core refuses the save without a new one.
  const saved = editing ? formOf(editing) : null
  const targetChanged = !!(saved && form && editing?.hasSecret && !form.secret
    && (saved.host !== form.host || saved.port !== form.port || saved.user !== form.user || saved.database !== form.database))

  // The same rule for the tunnel password: changed tunnel settings never reuse the saved one (contract, F8 rule).
  const tunnelNeedsSecret = !!(editing && form && kindOf(form.tunnelKind)?.secretLabel && !form.tunnelSecret && tunnelChanged(editing.options, form.tunnelKind, form.tunnel) && editing.options['tunnel.kind'])

  const set = <K extends keyof ConnectionForm>(k: K, v: ConnectionForm[K]) => { setForm((f) => (f ? { ...f, [k]: v } : f)); setTest({ kind: 'idle' }); setUrlDraft(null); setUrlNote(null) }
  const show = (id: string) => setOpen((o) => ({ ...o, [id]: true }))

  /** Typing or pasting a connection string fills the fields; the text stays as typed until the person leaves the field. */
  const onUrl = (text: string) => {
    if (!type || !form) return
    setUrlDraft(text)
    const r = parseConnectionUrl(text, type.fileBased)
    if (!r.ok) { setUrlNote({ tone: 'error', text: r.reason }); return }
    const v = r.value
    const target = v.typeId && v.typeId !== type.id ? types.find((t) => t.id === v.typeId) : type
    if (!target) { setUrlNote({ tone: 'error', text: `That is a ${v.typeId} URL and DBView cannot open it here yet.` }); return }
    const base = target === type ? form : { ...emptyForm(target, items.map((c) => c.color)), id: form.id, name: form.name, groupId: form.groupId, environment: form.environment, mode: form.mode, color: form.color, tunnelKind: form.tunnelKind, tunnel: form.tunnel }
    if (target !== type) setType(target)
    setForm({
      ...base, database: v.database,
      ...(target.fileBased ? {} : { host: v.host, port: v.port || (target.defaultPort ? String(target.defaultPort) : '') }),
      ...(v.user !== undefined ? { user: v.user } : {}), ...(v.secret !== undefined ? { secret: v.secret } : {}), ...(v.tls ? { tls: v.tls } : {}),
    })
    setTest({ kind: 'idle' })
    setUrlNote(v.ignored.length > 0 ? { tone: 'info', text: `Not used by DBView: ${v.ignored.join(', ')}. Add them under Advanced options if the driver needs them.` } : target !== type ? { tone: 'info', text: `Switched to ${target.name}.` } : null)
  }
  const check = () => {
    if (!form || !type) return null
    const v = validate(form, type)
    setErrors(v.ok ? {} : v.errors)
    if (!v.ok && Object.keys(v.errors).some((k) => k.startsWith('tunnel.'))) show('ssh')
    return v.ok ? v.value : null
  }
  /** A field the core refused is marked in the form and its section opens. */
  const showField = (e: unknown) => {
    const f = fieldOf(e)
    if (!f) return
    setErrors((cur) => ({ ...cur, [f]: errorMessage(e) }))
    if (f === 'tunnelSecret') show('ssh')
    else if (f === 'options') show('advanced')
  }
  const reveal = () => setTimeout(() => reportRef.current?.scrollIntoView({ block: 'nearest' }), 0)
  const runTest = async () => {
    const input = check()
    if (!input) return
    setTest({ kind: 'running' })
    reveal()
    try {
      // The typed tunnel password travels with the test and is not saved.
      const report = await getApi().testConnection({ ...input, ...(form?.tunnelSecret ? { tunnelSecret: form.tunnelSecret } : {}) })
      setTest({ kind: 'done', report })
      showField(report.error)
    } catch (e) { setTest({ kind: 'error', message: errorMessage(e) }); showField(e) }
    reveal()
  }
  const submit = async () => {
    const input = check()
    if (!input) return
    setSaving(true)
    try {
      const wasOpen = editing !== null && useConnections.getState().sessions[editing.id] !== undefined
      const c = await save(input)
      if (form?.tunnelSecret && kindOf(form.tunnelKind)?.secretLabel) await getApi().setTunnelSecret(c.id, form.tunnelSecret)
      if (editing && form && form.groupId !== editing.groupId) await useGroups.getState().move({ ids: [c.id], groupId: form.groupId })
      else if (!editing) await useGroups.getState().load()
      useNavPrefs.getState().setWatermark(c.id, watermark.trim())
      toast(`Saved ${c.name}`); close()
      // Saving opens the connection and shows its tree, like opening a file.
      void openAndExpand(c, wasOpen)
    } catch (e) { setTest({ kind: 'error', message: errorMessage(e) }); showField(e); reveal() } finally { setSaving(false) }
  }

  if (!type || !form) {
    return <Dialog title="New connection" onClose={close} footer={<button className="btn" onClick={close}>Cancel</button>}><TypeList types={types} onPick={pick} /></Dialog>
  }
  const err = (k: keyof ConnectionForm) => errors[k]
  const inv = (k: keyof ConnectionForm) => ({ 'aria-invalid': err(k) ? true : undefined, 'aria-describedby': err(k) ? `cf-${k}-err` : undefined })
  const urlShown = urlDraft ?? formatConnectionUrl(type.id, form)
  const section = (id: string, title: string, body: React.ReactNode, hint?: string) => (
    <details className="cf-section" open={open[id] === true} onToggle={(e) => { const o = e.currentTarget.open; setOpen((cur) => (cur[id] === o ? cur : { ...cur, [id]: o })) }}>
      <summary>{title}{hint && <span className="muted"> {hint}</span>}</summary>
      <div className="cf-section-body">{body}</div>
    </details>
  )
  return (
    <Dialog
      className="cf-dialog" title={editing ? `Edit ${editing.name}` : source ? `Copy of ${source.name}` : `New ${type.name} connection`} onClose={close}
      footer={<>
        <button className="btn" onClick={() => void runTest()} disabled={test.kind === 'running'}>{test.kind === 'running' ? 'Testing…' : 'Test connection'}</button>
        <span style={{ flex: 1 }} />
        <button className="btn" onClick={close}>Cancel</button>
        <button className="btn primary" onClick={() => void submit()} disabled={saving}>Save connection</button>
      </>}
    >
      <form id="cf-panel" className="cf-form" noValidate onSubmit={(e) => { e.preventDefault(); void submit() }} aria-label="Connection settings">
        <Field id="cf-name" label="Name" error={err('name')}><input id="cf-name" className="input" autoFocus value={form.name} onChange={(e) => set('name', e.target.value)} {...inv('name')} /></Field>
        <div className="cf-row">
          <Field id="cf-env" label="Environment">
            <select id="cf-env" className="input" value={form.environment} onChange={(e) => set('environment', e.target.value as ConnectionForm['environment'])}>
              <option value="dev">Development</option><option value="test">Test</option><option value="prod">Production</option>
            </select>
          </Field>
          <Field id="cf-mode" label="Access mode">
            <select id="cf-mode" className="input" value={form.mode} onChange={(e) => set('mode', e.target.value as ConnectionForm['mode'])}>
              <option value="read-only">Read-only: writes are blocked</option><option value="ask">Ask: writes need approval</option><option value="full">Full access</option>
            </select>
          </Field>
          <Field id="cf-group" label="Group">
            <select id="cf-group" className="input" value={form.groupId} onChange={(e) => set('groupId', e.target.value)}>
              <option value="">No group</option>{groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
            </select>
          </Field>
        </div>
        {type.fileBased
          ? <Field id="cf-database" label="Database file" error={err('database')}><input id="cf-database" className="input" value={form.database} placeholder="/path/to/file.db, or :memory:" onChange={(e) => set('database', e.target.value)} {...inv('database')} /></Field>
          : <>
            <div className="cf-row cf-host-row">
              <Field id="cf-host" label="Host" error={err('host')}><input id="cf-host" className="input" value={form.host} onChange={(e) => set('host', e.target.value)} {...inv('host')} /></Field>
              <Field id="cf-port" label="Port" error={err('port')}><input id="cf-port" className="input" inputMode="numeric" value={form.port} onChange={(e) => set('port', e.target.value)} {...inv('port')} /></Field>
            </div>
            <Field id="cf-cred" label="Authentication">
              <select id="cf-cred" className="input" value={form.credKind} onChange={(e) => set('credKind', e.target.value)}>
                {CREDENTIAL_KINDS.map((k) => <option key={k.id} value={k.id}>{k.id === '' ? 'User and password' : k.label}</option>)}
              </select>
            </Field>
            {credentialOf(form.credKind)?.fields.map((f) => (
              <Field key={f.key} id={`cf-c-${f.key}`} label={`${f.label} (optional)`}>
                <input id={`cf-c-${f.key}`} className="input" value={form.cred[f.key] ?? ''} placeholder={f.hint} onChange={(e) => set('cred', { ...form.cred, [f.key]: e.target.value })} />
              </Field>
            ))}
            <div className="cf-row">
              <Field id="cf-user" label="User"><input id="cf-user" className="input" value={form.user} onChange={(e) => set('user', e.target.value)} autoComplete="off" /></Field>
              <Field id="cf-secret" label={editing?.hasSecret && !targetChanged ? 'Password (leave empty to keep the saved one)' : 'Password'} error={targetChanged ? 'The server changed, so the saved password is not sent to it. Enter the password again.' : err('secret')}>
                <input id="cf-secret" className="input" type="password" value={form.secret} onChange={(e) => set('secret', e.target.value)} autoComplete="new-password" />
              </Field>
            </div>
            <Field id="cf-database" label={type.id === 'oracle' ? 'Service name' : 'Database'}><input id="cf-database" className="input" value={form.database} onChange={(e) => set('database', e.target.value)} /></Field>
          </>}
        <div className="field">
          <label htmlFor="cf-url">URL</label>
          <input id="cf-url" className="input mono" spellCheck={false} autoComplete="off" value={urlShown} placeholder="postgresql://user:password@host:5432/database" onChange={(e) => onUrl(e.target.value)}
            onBlur={() => { if (urlNote?.tone !== 'error') setUrlDraft(null) }} aria-invalid={urlNote?.tone === 'error' ? true : undefined} aria-describedby="cf-url-hint" />
          <span id="cf-url-hint" className={urlNote?.tone === 'error' ? 'field-error' : 'muted'} role={urlNote ? 'status' : undefined} style={{ fontSize: 12 }}>
            {urlNote ? urlNote.text : 'Paste a connection string (postgres://, mysql://, jdbc:…, a SQLite path) and the fields above fill in. The password is never shown here.'}
          </span>
        </div>

        {section('driver', 'Driver', JDBC_IDS.includes(type.id)
          ? <p className="muted">{type.name} uses a JDBC driver jar. Install or check it with the CLI: <code>{DRIVER_COMMAND} {type.id}</code> and <code>dbview drivers list</code>.</p>
          : <p className="muted">{type.name} is built in. No driver to download.</p>)}
        {!type.fileBased && section('ssh', 'SSH tunnel and cloud tunnels', <TunnelPanel form={form} errors={errors} set={set} hasSaved={editing !== null} needsSecret={tunnelNeedsSecret} />, form.tunnelKind ? '(on)' : undefined)}
        {section('security', 'TLS', (
          <Field id="cf-tls" label="Encrypt the connection">
            <select id="cf-tls" className="input" value={form.tls} onChange={(e) => set('tls', e.target.value as ConnectionForm['tls'])} disabled={type.fileBased}>
              <option value="disable">Off</option><option value="prefer">Prefer</option><option value="require">Require</option><option value="verify-full">Verify certificate</option>
            </select>
          </Field>
        ))}
        {section('appearance', 'Colour and watermark', <>
          <Field id="cf-watermark" label="Watermark text (optional)">
            <input id="cf-watermark" className="input" value={watermark} maxLength={40} placeholder="PRODUCTION" onChange={(e) => setWatermark(e.target.value)} />
            <span className="muted" style={{ fontSize: 12 }}>Shown faintly behind every tab of this connection, so you never forget which one you are in. Kept on this computer.</span>
          </Field>
          <div className="field"><span className="label" id="cf-color-label">Colour</span>
            <div className="swatches" role="radiogroup" aria-labelledby="cf-color-label">
              {SWATCHES.map((s) => <button key={s} type="button" role="radio" aria-checked={form.color === s} aria-label={s} className="swatch" style={{ background: `var(--swatch-${s})` }} onClick={() => set('color', s)} />)}
            </div>
          </div>
        </>)}
        {!type.fileBased && section('advanced', 'Advanced options', <DriverOptions form={form} set={set} error={err('options')} />, form.options && Object.keys(form.options).length > 0 ? `(${Object.keys(form.options).length})` : undefined)}
      </form>
      <div ref={reportRef}><TestResult test={test} onTrusted={() => void runTest()} /></div>
    </Dialog>
  )
}

function TestResult({ test, onTrusted }: { test: Test; onTrusted: () => void }) {
  if (test.kind === 'idle') return null
  if (test.kind === 'running') return <div role="status" style={{ marginTop: 12 }}><div className="skeleton" style={{ width: '70%' }} /></div>
  if (test.kind === 'error') return <div className="banner danger" role="alert" style={{ marginTop: 12 }}>{test.message}</div>
  const { report } = test
  return (
    <div style={{ marginTop: 16 }} aria-live="polite" data-testid="test-report">
      <h3>{report.ok ? `Connected${report.server ? ` to ${report.server}` : ''}` : 'Connection test failed'}</h3>
      <ol className="steps" aria-label="Test steps">
        {report.steps.map((s) => (
          <li key={s.name} className={s.ok ? 'ok' : 'failed'}>
            {s.ok ? <CircleCheck size={16} aria-label="passed" /> : <CircleAlert size={16} aria-label="failed" />}
            <span style={{ color: 'var(--text)' }}>{s.name}{s.message ? `: ${s.message}` : ''} <span className="muted">{s.durationMs} ms</span></span>
          </li>
        ))}
      </ol>
      {!report.ok && (() => {
        const hostKey = hostKeyOf(report.error)
        return hostKey ? <TrustPrompt hostKey={hostKey} connectionId={null} onTrusted={onTrusted} /> : report.error?.hint ? <p className="banner warn">{report.error.hint}</p> : null
      })()}
    </div>
  )
}

type TunnelPanelProps = { form: ConnectionForm; errors: FormErrors; set: <K extends keyof ConnectionForm>(k: K, v: ConnectionForm[K]) => void; hasSaved: boolean; needsSecret: boolean }

function TunnelPanel({ form, errors, set, hasSaved, needsSecret }: TunnelPanelProps) {
  const kind = kindOf(form.tunnelKind)
  const setField = (key: string, v: string) => set('tunnel', { ...form.tunnel, [key]: v })
  return (
    <>
      <div className="wide"><Field id="cf-tunnel-kind" label="Connect through">
        <select id="cf-tunnel-kind" className="input" value={form.tunnelKind} onChange={(e) => set('tunnelKind', e.target.value)}>
          <option value="">Directly, no tunnel</option>
          {TUNNEL_KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}
        </select>
      </Field></div>
      {kind?.fields.map((f) => {
        const id = `cf-t-${f.key}`
        const err = errors[`tunnel.${f.key}`]
        const v = form.tunnel[f.key] ?? ''
        return (
          <Field key={f.key} id={id} label={f.required ? f.label : `${f.label} (optional)`} error={err}>
            {f.input === 'bool'
              ? <label className="check"><input id={id} type="checkbox" checked={v === 'true'} onChange={(e) => setField(f.key, e.target.checked ? 'true' : '')} /> {f.label}</label>
              : typeof f.input === 'object'
                ? <select id={id} className="input" value={v} onChange={(e) => setField(f.key, e.target.value)} aria-invalid={err ? true : undefined}><option value="">Choose…</option>{f.input.choices.map((c) => <option key={c} value={c}>{c}</option>)}</select>
                : <input id={id} className="input" inputMode={f.input === 'port' ? 'numeric' : undefined} value={v} onChange={(e) => setField(f.key, e.target.value)} aria-invalid={err ? true : undefined} aria-describedby={err ? `${id}-err` : undefined} placeholder={f.hint} />}
          </Field>
        )
      })}
      {kind?.secretLabel && (
        <div className="wide"><Field id="cf-tunnel-secret" label={`${kind.secretLabel} (write-only)`} error={errors.tunnelSecret ?? (needsSecret ? 'The tunnel settings changed, so the saved tunnel password is not used. Enter it again.' : undefined)}>
          <input id="cf-tunnel-secret" className="input" type="password" autoComplete="new-password" value={form.tunnelSecret} onChange={(e) => set('tunnelSecret', e.target.value)}
            placeholder={hasSaved ? 'Leave empty to keep the saved one' : 'Stored when you save'} />
          {!hasSaved && <span className="muted">The core stores it per saved connection, so save first to test a login that needs it.</span>}
        </Field></div>
      )}
    </>
  )
}

/** Driver properties as key and value rows. Only the SQL Server and Oracle drivers read them; the core names the option it refuses. */
function DriverOptions({ form, set, error }: { form: ConnectionForm; set: <K extends keyof ConnectionForm>(k: K, v: ConnectionForm[K]) => void; error: string | undefined }) {
  const rows = Object.entries(form.options)
  const write = (next: readonly (readonly [string, string])[]) => set('options', Object.fromEntries(next.filter(([k]) => k !== '')))
  return (
    <fieldset className="wide driver-options">
      <legend className="sr-only">Driver options</legend>
      <span className="muted" style={{ fontSize: 12 }}>Only SQL Server and Oracle connections accept driver options. Other types refuse them.</span>
      {rows.map(([k, v], i) => (
        <div key={i} style={{ display: 'flex', gap: 8, marginTop: 6 }}>
          <input className="input" aria-label={`Option name ${i + 1}`} value={k} onChange={(e) => write(rows.map((r, j) => (j === i ? [e.target.value, r[1]] : r)))} />
          <input className="input" aria-label={`Option value ${i + 1}`} value={v} onChange={(e) => write(rows.map((r, j) => (j === i ? [r[0], e.target.value] : r)))} />
          <button type="button" className="btn ghost" aria-label={`Remove option ${k}`} onClick={() => write(rows.filter((_, j) => j !== i))}>Remove</button>
        </div>
      ))}
      <button type="button" className="btn" style={{ marginTop: 6 }} onClick={() => set('options', { ...form.options, [`option${rows.length + 1}`]: '' })}>Add an option</button>
      {error && <span className="field-error" role="alert">{error}</span>}
    </fieldset>
  )
}
