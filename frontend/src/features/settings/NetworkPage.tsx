import { useEffect, useId, useState } from 'react'
import type { ProxyConfig, ProxyInput, ProxyMode, ProxyTestResult } from '../../api/ext'
import { errorMessage, isCoreError } from '../../api/types'
import { Skeleton } from '../../components/States'
import { getApi } from '../../state/api'

export type ProxyForm = { mode: ProxyMode; host: string; port: string; user: string; password: string; clearPassword: boolean; bypass: string }
export type ProxyField = 'mode' | 'host' | 'port' | 'user' | 'password' | 'bypass'
export type ProxyInputResult = { readonly ok: true; readonly input: ProxyInput } | { readonly ok: false; readonly field: ProxyField; readonly error: string }

export const formOf = (c: ProxyConfig): ProxyForm => ({ mode: c.mode, host: c.host, port: c.port === 0 ? '' : String(c.port), user: c.user, password: '', clearPassword: false, bypass: c.bypass })

/** Pure: the form to what the core takes, or the first field that is wrong. The core checks the merged result again; this only saves a round trip. */
export function proxyInput(f: ProxyForm): ProxyInputResult {
  if (new TextEncoder().encode(f.bypass).length > 2000) return { ok: false, field: 'bypass', error: 'The bypass list is at most 2000 bytes.' }
  const base: ProxyInput = { mode: f.mode, bypass: f.bypass.trim(), ...(f.clearPassword ? { clearPassword: true } : f.password !== '' ? { password: f.password } : {}) }
  if (f.mode !== 'manual') return { ok: true, input: base }
  const host = f.host.trim()
  if (host === '') return { ok: false, field: 'host', error: 'A manual proxy needs a host.' }
  if (/\s|\/|@/.test(host)) return { ok: false, field: 'host', error: 'The host is a name or an address, without a scheme, path or user.' }
  const port = Number(f.port.trim())
  if (f.port.trim() === '' || !Number.isInteger(port) || port < 1 || port > 65535) return { ok: false, field: 'port', error: 'The port is a number from 1 to 65535.' }
  const user = f.user.trim()
  if (f.password !== '' && !f.clearPassword && user === '') return { ok: false, field: 'user', error: 'A password needs a user.' }
  return { ok: true, input: { ...base, host, port, user } }
}

/** The field a core error names (`detail: "field: proxy.port"`), if it is one this form has. */
export function fieldOfError(e: unknown): ProxyField | null {
  if (!isCoreError(e)) return null
  const m = /field:\s*(?:proxy\.)?(\w+)/.exec(e.detail ?? '')
  const name = m?.[1]
  return name === 'mode' || name === 'host' || name === 'port' || name === 'user' || name === 'password' || name === 'bypass' ? name : null
}

/** One sentence for a test answer: what was reached and how, or the core's own reason. */
export function testText(r: ProxyTestResult): string {
  if (!r.ok) return r.message
  const how = r.viaProxy ? `through the proxy${r.proxy ? ` ${r.proxy}` : ''}` : 'directly (no proxy used for it)'
  return `Reached ${r.target}${r.status ? ` (HTTP ${r.status})` : ''} ${how} in ${r.durationMs} ms.`
}

type Load = { readonly kind: 'loading' } | { readonly kind: 'missing'; readonly message: string } | { readonly kind: 'ready'; readonly config: ProxyConfig }
const MODES: readonly { readonly id: ProxyMode; readonly label: string }[] = [{ id: 'system', label: 'Follow the system (HTTP_PROXY variables)' }, { id: 'manual', label: 'Use this proxy' }, { id: 'off', label: 'No proxy' }]

export function NetworkPage() {
  const id = useId()
  const ext = getApi().ext
  const [load, setLoad] = useState<Load>(ext ? { kind: 'loading' } : { kind: 'missing', message: 'This adapter has no proxy service.' })
  const [f, setF] = useState<ProxyForm>({ mode: 'system', host: '', port: '', user: '', password: '', clearPassword: false, bypass: '' })
  const [err, setErr] = useState<{ readonly field: ProxyField | null; readonly text: string } | null>(null)
  const [saved, setSaved] = useState(false)
  const [test, setTest] = useState<ProxyTestResult | 'running' | null>(null)
  useEffect(() => {
    if (!ext) return
    ext.getProxy().then(
      (config) => { setF(formOf(config)); setLoad({ kind: 'ready', config }) },
      (e: unknown) => setLoad({ kind: 'missing', message: errorMessage(e) }),
    )
  }, [ext])
  if (load.kind === 'loading') return <Skeleton rows={4} />
  if (load.kind === 'missing' || !ext) return <p className="muted" role="status">The proxy setting is not available ({load.kind === 'missing' ? load.message : 'no service'}).</p>
  const set = (p: Partial<ProxyForm>) => { setF({ ...f, ...p }); setTest(null); setErr(null); setSaved(false) }
  const parsed = proxyInput(f)
  const fail = (e: unknown) => setErr({ field: fieldOfError(e), text: errorMessage(e) })
  const save = async () => {
    if (!parsed.ok) { setErr({ field: parsed.field, text: parsed.error }); return }
    try {
      const config = await ext.setProxy(parsed.input)
      setLoad({ kind: 'ready', config }); setF(formOf(config)); setErr(null); setSaved(true)
    } catch (e) { fail(e) }
  }
  const runTest = async () => {
    if (!parsed.ok) { setErr({ field: parsed.field, text: parsed.error }); return }
    setTest('running'); setErr(null)
    try { setTest(await ext.testProxy(parsed.input)) } catch (e) { setTest(null); fail(e) }
  }
  const manual = f.mode === 'manual'
  const sys = load.config.system
  const fieldError = (field: ProxyField) => (err?.field === field ? <span className="field-error" role="alert">{err.text}</span> : null)
  return (
    <div className="form-grid">
      <p className="muted" style={{ fontSize: 12 }}>DBView sends its own web traffic through this proxy: driver downloads and the AI providers. Database connections do not use it (they use the SSH or cloud tunnel of the connection), and local addresses such as localhost never do. It must be an HTTP proxy; SOCKS and PAC files are not supported.</p>
      <div className="field">
        <label htmlFor={`${id}-m`}>Proxy</label>
        <select id={`${id}-m`} className="input" value={f.mode} onChange={(e) => set({ mode: e.target.value as ProxyMode })}>
          {MODES.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
        </select>
        {fieldError('mode')}
        {f.mode === 'system' && <span className="muted" style={{ fontSize: 12 }} data-testid="proxy-system">{sys.http || sys.https ? `This process sees HTTP_PROXY ${sys.http || '(not set)'}, HTTPS_PROXY ${sys.https || '(not set)'}${sys.noProxy ? `, NO_PROXY ${sys.noProxy}` : ''}.` : 'This process sees no proxy variable, so requests go direct. An app started from the Dock does not see the variables of a shell.'}</span>}
      </div>
      <div className="field"><label htmlFor={`${id}-h`}>Proxy host</label><input id={`${id}-h`} className="input" value={f.host} disabled={!manual} placeholder="proxy.example.com" onChange={(e) => set({ host: e.target.value })} />{fieldError('host')}</div>
      <div className="field"><label htmlFor={`${id}-p`}>Port</label><input id={`${id}-p`} className="input" inputMode="numeric" value={f.port} disabled={!manual} placeholder="3128" onChange={(e) => set({ port: e.target.value })} />{fieldError('port')}</div>
      <div className="field"><label htmlFor={`${id}-u`}>User (optional)</label><input id={`${id}-u`} className="input" autoComplete="off" value={f.user} disabled={!manual} onChange={(e) => set({ user: e.target.value })} />{fieldError('user')}</div>
      <div className="field">
        <label htmlFor={`${id}-w`}>Password (optional)</label>
        <input id={`${id}-w`} className="input" type="password" autoComplete="new-password" value={f.password} disabled={!manual || f.clearPassword} placeholder={load.config.hasPassword ? 'Leave empty to keep the saved one' : ''} onChange={(e) => set({ password: e.target.value })} />
        <span className="muted" style={{ fontSize: 12 }}>Kept in the system keychain, never in a file, and never shown again.</span>
        {fieldError('password')}
        {load.config.hasPassword && <label style={{ display: 'flex', gap: 6, fontWeight: 400 }}><input type="checkbox" checked={f.clearPassword} disabled={!manual} onChange={(e) => set({ clearPassword: e.target.checked, password: '' })} />Remove the saved password</label>}
      </div>
      <div className="field">
        <label htmlFor={`${id}-b`}>Hosts that skip the proxy</label>
        <textarea id={`${id}-b`} className="input" rows={3} value={f.bypass} placeholder={'example.com, *.internal, 10.0.0.0/8'} onChange={(e) => set({ bypass: e.target.value })} />
        <span className="muted" style={{ fontSize: 12 }}>Separated by commas or spaces. <code>example.com</code> covers its subdomains, <code>*.example.com</code> only the subdomains, <code>*</code> everything.</span>
        {fieldError('bypass')}
      </div>
      <span style={{ display: 'flex', gap: 8 }}>
        <button className="btn" onClick={() => void runTest()} disabled={test === 'running'}>Test proxy</button>
        <button className="btn primary" onClick={() => void save()}>Save</button>
      </span>
      <span className="muted" style={{ fontSize: 12 }}>The test sends one HEAD request to Maven Central with the values above and saves nothing.</span>
      {test === 'running' && <p className="muted" role="status">Testing (up to 15 seconds)…</p>}
      {test !== null && test !== 'running' && <p role="status" className={test.ok ? '' : 'field-error'} data-testid="proxy-test" data-stage={test.stage}>{testText(test)}</p>}
      {saved && <p role="status" className="muted">Saved. The next request uses it.</p>}
      {err && err.field === null && <p role="alert" className="field-error">{err.text}</p>}
    </div>
  )
}
