import { useEffect, useId, useState } from 'react'
import type { AppInfo } from '../../api/nav'
import { DEFAULT_SETTINGS, errorMessage, type Settings, type ThemeChoice } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { ErrorState, Skeleton } from '../../components/States'
import { runCommand } from '../../app/keys'
import { ACCENTS, FONTS, LANGUAGES, type Accent, type FontId, type LanguageId } from '../../lib/appearance'
import { applyTheme } from '../../lib/tokens'
import { useNavPrefs, type StartPage } from '../../state/navPrefs'
import { getApi } from '../../state/api'
import { useUi, type Dialog as DialogState } from '../../state/ui'
import { EditorPage } from './EditorPage'
import { DriversPage } from './DriversPage'
import { NetworkPage } from './NetworkPage'
import { ShortcutsPage } from './ShortcutsPage'

type Page = NonNullable<Extract<DialogState, { kind: 'settings' }>['page']>
const PAGES: readonly { readonly id: Page; readonly label: string }[] = [
  { id: 'general', label: 'Appearance' }, { id: 'editor', label: 'Editor' }, { id: 'shortcuts', label: 'Shortcuts' }, { id: 'data', label: 'Data' }, { id: 'network', label: 'Network' }, { id: 'drivers', label: 'Drivers' }, { id: 'about', label: 'About' },
]

export function SettingsDialog({ page: first }: { page: Page | undefined }) {
  const close = useUi((s) => s.closeDialog)
  const [page, setPage] = useState<Page>(first ?? 'general')
  const onKey = (e: React.KeyboardEvent) => {
    const step = e.key === 'ArrowDown' || e.key === 'ArrowRight' ? 1 : e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? -1 : 0
    if (step === 0) return
    const i = PAGES.findIndex((p) => p.id === page)
    const next = PAGES[(i + step + PAGES.length) % PAGES.length]
    if (next) { e.preventDefault(); setPage(next.id); document.getElementById(`set-tab-${next.id}`)?.focus() }
  }
  return (
    <Dialog title="Settings" onClose={close} className="big settings" footer={<button className="btn primary" onClick={close}>Done</button>}>
      <div className="settings-layout">
        <div role="tablist" aria-label="Settings pages" aria-orientation="vertical" className="settings-tabs" onKeyDown={onKey}>
          {PAGES.map((p) => <button key={p.id} id={`set-tab-${p.id}`} role="tab" aria-selected={p.id === page} aria-controls="set-panel" tabIndex={p.id === page ? 0 : -1} className="settings-tab" onClick={() => setPage(p.id)}>{p.label}</button>)}
        </div>
        <div id="set-panel" role="tabpanel" aria-labelledby={`set-tab-${page}`} className="settings-panel">
          {page === 'general' && <AppearancePage />}
          {page === 'editor' && <EditorPage />}
          {page === 'shortcuts' && <ShortcutsPage />}
          {page === 'data' && <DataPage />}
          {page === 'network' && <NetworkPage />}
          {page === 'drivers' && <DriversPage />}
          {page === 'about' && <AboutPage />}
        </div>
      </div>
    </Dialog>
  )
}

/** Saves a patch; the core does not take `defaultRowLimit`, so that value is kept by the UI (state/persist.ts). */
async function update(patch: Partial<Settings>): Promise<string | null> {
  const ui = useUi.getState()
  try {
    const { defaultRowLimit, ...rest } = patch
    const next = Object.keys(rest).length > 0 ? await getApi().updateSettings(rest) : ui.settings
    ui.setSettings({ ...next, defaultRowLimit: defaultRowLimit ?? ui.settings.defaultRowLimit })
    if (rest.theme) applyTheme(next.theme)
    return null
  } catch (e) { return errorMessage(e) }
}

function AppearancePage() {
  const settings = useUi((s) => s.settings)
  const appearance = useNavPrefs((s) => s.appearance)
  const setAppearance = useNavPrefs((s) => s.setAppearance)
  const startPage = useNavPrefs((s) => s.startPage)
  const setStartPage = useNavPrefs((s) => s.setStartPage)
  const [error, setError] = useState('')
  const id = useId()
  return (
    <div className="form-grid">
      <div className="field">
        <label htmlFor={`${id}-t`}>Theme</label>
        <select id={`${id}-t`} className="input" value={settings.theme} onChange={(e) => void update({ theme: e.target.value as ThemeChoice }).then((m) => setError(m ?? ''))}>
          <option value="system">Follow the system</option><option value="light">Light</option><option value="dark">Dark</option>
        </select>
      </div>
      <div className="field">
        <label style={{ display: 'flex', gap: 6, fontWeight: 600 }}><input type="checkbox" checked={appearance.dim} onChange={(e) => setAppearance({ dim: e.target.checked })} />Dimmed dark</label>
        <span className="muted" style={{ fontSize: 12 }}>Softer surfaces and text for the dark theme. Has no effect in the light theme.</span>
      </div>
      <div className="field">
        <label htmlFor={`${id}-s`}>Start page</label>
        <select id={`${id}-s`} className="input" value={startPage} onChange={(e) => setStartPage(e.target.value as StartPage)}>
          <option value="explorer">Explorer</option><option value="chat">AI chat open</option>
        </select>
        <span className="muted" style={{ fontSize: 12 }}>What you see when DBView starts. The explorer is always there; the chat opens beside your work.</span>
      </div>
      <div className="field">
        <span className="label" id={`${id}-a`}>Accent colour</span>
        <div className="swatches" role="radiogroup" aria-labelledby={`${id}-a`}>
          {ACCENTS.map((a) => <button key={a} type="button" role="radio" aria-checked={appearance.accent === a} aria-label={a} title={a} className="swatch" style={{ background: `var(--swatch-${a})` }} onClick={() => setAppearance({ accent: a satisfies Accent })} />)}
        </div>
        <span className="muted" style={{ fontSize: 12 }}>Buttons, selection and focus rings. Each colour is tuned for the light and the dark theme.</span>
      </div>
      <div className="field">
        <label htmlFor={`${id}-f`}>Interface font</label>
        <select id={`${id}-f`} className="input" value={appearance.font} onChange={(e) => setAppearance({ font: e.target.value as FontId })}>
          {(Object.keys(FONTS) as FontId[]).map((f) => <option key={f} value={f}>{FONTS[f].label}</option>)}
        </select>
        <span className="muted" style={{ fontSize: 12 }}>The editor has its own font under Editor.</span>
      </div>
      <div className="field">
        <label htmlFor={`${id}-l`}>Language</label>
        <select id={`${id}-l`} className="input" value={appearance.language} onChange={(e) => setAppearance({ language: e.target.value as LanguageId })}>
          {(Object.keys(LANGUAGES) as LanguageId[]).map((l) => <option key={l} value={l}>{LANGUAGES[l]}</option>)}
        </select>
        <span className="muted" style={{ fontSize: 12 }}>English is the only language built so far; more need translations.</span>
      </div>
      <div className="field">
        <span className="label">Zoom the whole window</span>
        <span style={{ display: 'flex', gap: 8 }}>
          <button className="btn" onClick={() => runCommand('view.zoomOut')}>Smaller</button>
          <button className="btn" onClick={() => runCommand('view.zoomReset')}>Reset</button>
          <button className="btn" onClick={() => runCommand('view.zoomIn')}>Larger</button>
        </span>
        <span className="muted" style={{ fontSize: 12 }}>The same as the zoom shortcuts.</span>
      </div>
      {error && <p className="field-error" role="alert">{error}</p>}
    </div>
  )
}

function DataPage() {
  const settings = useUi((s) => s.settings)
  const [error, setError] = useState('')
  const [page, setPage] = useState(String(settings.defaultPageSize))
  const [limit, setLimit] = useState(String(settings.defaultRowLimit))
  const [options, setOptions] = useState<readonly number[]>(settings.pageSizeOptions ?? [])
  useEffect(() => { void getApi().nav.pageSizeOptions().then(setOptions, () => undefined) }, [])
  const save = async (patch: Partial<Settings>, back: () => void) => { const m = await update(patch); setError(m ?? ''); if (m) back() }
  const num = (v: string, lo: number, hi: number): number | null => { const n = Number(v); return Number.isInteger(n) && n >= lo && n <= hi ? n : null }
  return (
    <div className="form-grid">
      <div className="field">
        <label htmlFor="set-page">Rows per page (paged results)</label>
        <input id="set-page" className="input" type="number" min={1} max={5000} value={page} aria-invalid={num(page, 1, 5000) === null}
          onChange={(e) => setPage(e.target.value)} onBlur={() => { const n = num(page, 1, 5000); if (n === null) setPage(String(settings.defaultPageSize)); else if (n !== settings.defaultPageSize) void save({ defaultPageSize: n }, () => setPage(String(settings.defaultPageSize))) }} />
        <span className="muted" style={{ fontSize: 12 }}>Any size from 1 to 5000. The result toolbar offers {options.length > 0 ? options.join(', ') : 'the standard sizes'}.</span>
      </div>
      <div className="field">
        <label htmlFor="set-limit">Row limit for table previews</label>
        <input id="set-limit" className="input" type="number" min={1} max={100000} value={limit} aria-invalid={num(limit, 1, 100000) === null}
          onChange={(e) => setLimit(e.target.value)} onBlur={() => { const n = num(limit, 1, 100000); if (n === null) setLimit(String(settings.defaultRowLimit)); else if (n !== settings.defaultRowLimit) void save({ defaultRowLimit: n }, () => setLimit(String(settings.defaultRowLimit))) }} />
        <span className="muted" style={{ fontSize: 12 }}>How many rows a table tab loads when you open it. Kept on this computer.</span>
      </div>
      {error && <p className="field-error" role="alert">{error}</p>}
      <p className="muted" style={{ fontSize: 12 }}>Defaults: {DEFAULT_SETTINGS.defaultPageSize} rows per page, {DEFAULT_SETTINGS.defaultRowLimit} rows in a preview.</p>
    </div>
  )
}

type Info = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready'; readonly info: AppInfo }
function AboutPage() {
  const [s, setS] = useState<Info>({ kind: 'loading' })
  const [attempt, setAttempt] = useState(0)
  useEffect(() => { getApi().nav.getAppInfo().then((info) => setS({ kind: 'ready', info }), (e: unknown) => setS({ kind: 'error', message: errorMessage(e) })) }, [attempt])
  if (s.kind === 'loading') return <Skeleton rows={4} />
  if (s.kind === 'error') return <ErrorState error={{ message: 'Could not read the app information', hint: s.message }} onRetry={() => { setS({ kind: 'loading' }); setAttempt(attempt + 1) }} />
  const rows: readonly (readonly [string, string])[] = [['Version', s.info.version], ['Build', s.info.commit], ['Core contract', s.info.contractVersion], ['System', `${s.info.os} ${s.info.arch}`], ['Data folder', s.info.dataDir]]
  return (
    <>
      <dl className="about" aria-label="About DBView">
        {rows.map(([k, v]) => <div key={k} className="list-row"><dt style={{ width: 120 }} className="muted">{k}</dt><dd style={{ margin: 0 }} className="mono">{v}</dd></div>)}
      </dl>
      <UpdateCheck version={s.info.version} />
    </>
  )
}

/** DBView never asks the network for updates by itself. "Check" only shows the version you run and where releases are listed. */
export const RELEASES_URL = 'https://github.com/dbview-app/dbview/releases'
function UpdateCheck({ version }: { version: string }) {
  const [shown, setShown] = useState(false)
  return (
    <div className="field" style={{ marginTop: 12 }}>
      <span className="label">Updates</span>
      <span style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
        <button className="btn" aria-expanded={shown} onClick={() => setShown(true)}>Check for updates</button>
        <span className="muted" style={{ fontSize: 12 }}>DBView makes no network call to look for updates.</span>
      </span>
      {shown && <p role="status" data-testid="update-check">You run version {version}. Newer versions are listed at <a href={RELEASES_URL} target="_blank" rel="noreferrer noopener">{RELEASES_URL}</a>.</p>}
    </div>
  )
}
