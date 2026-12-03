import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Bookmark, Gauge, History, ListVideo, Lock, Play, Settings2, Sparkles, Square, WandSparkles } from 'lucide-react'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { formatBinding, registerCommand } from '../../app/keys'
import { errorMessage } from '../../api/types'
import { Resizer } from '../../components/Resizer'
import { statementAt } from '../../lib/sql'
import { askAi } from '../../state/ai'
import { activeEditor } from '../../state/activeEditor'
import { consoleActions } from '../../state/commands'
import { getApi } from '../../state/api'
import { useEditorSettings } from '../../state/editorSettings'
import { EMPTY_RUN, isRunning, useConsoles } from '../../state/consoles'
import { columnsOf, cachedTables, foreignKeysOf, prefetchTables } from '../../state/metadata'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { useHistory } from '../../state/history'
import { useNavPrefs } from '../../state/navPrefs'
import { useWorkspace, type Tab } from '../../state/workspace'
import { ResultsPanel } from '../results/ResultsPanel'
import { useResults } from '../results/useResult'
import type { ConnectionId } from '../../api/types'
import { monacoOptions } from './options'
import { SqlEditor, type EditorController } from './SqlEditor'
import { ScopePickers } from './ScopePickers'
import { TxnBar } from './TxnBar'
import { useTxnControls } from './txnControls'

type ConsoleTabData = Extract<Tab, { kind: 'console' }>

export function ConsoleTab({ tab, active }: { tab: ConsoleTabData; active: boolean }) {
  const { items } = useConnections()
  const settings = useUi((s) => s.settings)
  const { resultMode, setResultMode, resultsHeight, setLayout } = useUi()
  const consoleRun = useConsoles((s) => s.byTab[tab.id])
  const run = useConsoles((s) => s.run)
  const stop = useConsoles((s) => s.stop)
  const pin = useConsoles((s) => s.pin)
  const { setSql, setTabConnection } = useWorkspace()
  const cursor = useRef({ offset: 0, selection: '' })
  const controller = useRef<EditorController | null>(null)
  const entries = useEditorSettings((s) => s.entries)
  const options = useMemo(() => monacoOptions(entries, settings.editorFontSize), [entries, settings.editorFontSize])
  const [hasSelection, setHasSelection] = useState(false)
  const [menu, setMenu] = useState<{ x: number; y: number; label: string; items: readonly MenuItem[] } | null>(null)
  const [pos, setPos] = useState({ line: 1, col: 1 })
  const txnCtl = useTxnControls(tab.id, tab.connectionId)
  const explain = useConsoles((s) => s.explain)
  const openDialog = useUi((s) => s.openDialog)
  const toast = useUi((s) => s.toast)
  const ensureSession = useConsoles((s) => s.ensureSession)
  const conn = items.find((c) => c.id === tab.connectionId) ?? null
  useResults(consoleRun?.models ?? [])
  const running = isRunning(consoleRun)

  useEffect(() => { if (tab.connectionId) void prefetchTables(tab.connectionId) }, [tab.connectionId])

  const doRun = useCallback((scope: 'statement' | 'all') => {
    const { offset, selection } = cursor.current
    const sql = scope === 'all' ? tab.sql : (selection || statementAt(tab.sql, offset)?.text || tab.sql)
    void run(tab.id, tab.connectionId, selection && scope === 'all' ? selection : sql)
  }, [run, tab.id, tab.connectionId, tab.sql])
  const doStop = useCallback(() => { void stop(tab.id) }, [stop, tab.id])
  useEffect(() => {
    if (!active) return
    const a = { run: doRun, stop: doStop }
    consoleActions.current = a
    return () => { if (consoleActions.current === a) consoleActions.current = null }
  }, [active, doRun, doStop])

  /** The statement the cursor is in, or the selection. */
  const target = useCallback(() => {
    const { offset, selection } = cursor.current
    return selection || statementAt(tab.sql, offset)?.text || tab.sql
  }, [tab.sql])

  const doFormat = useCallback(async () => {
    if (!tab.connectionId) { toast('Pick a connection first: the database decides how its SQL is laid out.'); return }
    const sel = controller.current?.selection()
    const part = sel && sel.from !== sel.to ? sel : null
    const text = part ? part.text : tab.sql
    if (!text.trim()) return
    try {
      const session = await ensureSession(tab.id, tab.connectionId)
      const formatted = await getApi().work.formatSql(session.sessionId, text)
      if (controller.current) controller.current.replace(part ? part.from : 0, part ? part.to : tab.sql.length, formatted)
      else setSql(tab.id, part ? tab.sql.slice(0, part.from) + formatted + tab.sql.slice(part.to) : formatted)
    } catch (e) { toast(errorMessage(e), 'danger') }
  }, [tab.id, tab.connectionId, tab.sql, ensureSession, setSql, toast])

  const doExplain = useCallback((analyze: boolean) => {
    const sql = target()
    if (!sql.trim()) return
    if (!analyze) { void explain(tab.id, tab.connectionId, sql, false); return }
    openDialog({ kind: 'confirm', title: 'Explain with analyze?', action: 'Run and explain', body: `Analyze runs the statement to measure it. Changes it makes are real.\n\n${sql}`, onConfirm: () => { void explain(tab.id, tab.connectionId, sql, true) } })
  }, [target, explain, tab.id, tab.connectionId, openDialog])

  const goToLine = useCallback(() => {
    const c = controller.current
    if (!c) return
    openDialog({ kind: 'prompt', title: 'Go to line', label: `Line number (1 to ${c.lineCount()})`, initial: '', action: 'Go', onSubmit: (v) => { const n = Number.parseInt(v, 10); if (!(n >= 1)) return 'Enter a line number.'; c.goToLine(n); return null } })
  }, [openDialog])

  // What the keyboard and the palette can do on the console in front.
  useEffect(() => {
    if (!active) return
    const when = () => true
    const offs = [
      registerCommand({ id: 'editor.format', title: 'Format SQL', when, run: () => { void doFormat() } }),
      registerCommand({ id: 'editor.caseConvert', title: 'Change the case of the selection', when, run: () => controller.current?.action('upper') }),
      registerCommand({ id: 'editor.explain', title: 'Explain the statement at the cursor', scope: 'editor', when, run: () => doExplain(false) }),
      registerCommand({ id: 'editor.gotoLine', title: 'Go to line…', scope: 'editor', when, run: goToLine }),
      registerCommand({ id: 'results.count', title: 'Count the rows of the result', scope: 'results', when, run: () => { void useConsoles.getState().byTab[tab.id]?.models.find((m) => m.hasRows)?.countRows('auto') } }),
    ]
    const ed = { tabId: tab.id, controller: { selection: () => controller.current?.selection() ?? null, replace: (a: number, b: number, t: string) => controller.current?.replace(a, b, t), action: (n: Parameters<EditorController['action']>[0]) => controller.current?.action(n), goToLine: (n: number) => controller.current?.goToLine(n), lineCount: () => controller.current?.lineCount() ?? 1, focus: () => controller.current?.focus() }, sql: () => tab.sql }
    activeEditor.current = ed
    return () => { offs.forEach((o) => o()); if (activeEditor.current === ed) activeEditor.current = null }
  }, [active, doFormat, doExplain, goToLine, tab.id, tab.sql])

  const host = useMemo(() => ({
    tables: () => cachedTables(tab.connectionId),
    columns: (t: string) => columnsOf(tab.connectionId, t),
    foreignKeys: (t: string) => foreignKeysOf(tab.connectionId, t),
  }), [tab.connectionId])

  const readOnly = conn?.mode === 'read-only'
  const failed = consoleRun?.models.find((m) => m.state.status === 'failed')
  const errText = (e: { code: string; message: string; detail?: string }): string => [`${e.code}: ${e.message}`, e.detail].filter(Boolean).join('\n')
  const lastError = failed?.state.status === 'failed' ? errText(failed.state.error) : consoleRun?.error ? errText(consoleRun.error) : undefined
  const ask = (intent: 'explain_sql' | 'optimize_sql' | 'fix_error') => {
    const { offset, selection } = cursor.current
    void askAi(intent, { sql: selection || statementAt(tab.sql, offset)?.text || tab.sql, connectionId: tab.connectionId, lastError: intent === 'fix_error' ? lastError : undefined })
  }
  const act = (n: Parameters<EditorController['action']>[0]) => () => controller.current?.action(n)
  const hasText = tab.sql.trim() !== ''
  const below = (e: React.MouseEvent) => { const b = e.currentTarget.getBoundingClientRect(); return { x: b.left, y: b.bottom } }
  const aiItems: readonly MenuItem[] = [
    { kind: 'item', label: 'Explain with AI', disabled: hasText ? undefined : 'Write a statement first.', onSelect: () => ask('explain_sql') },
    { kind: 'item', label: 'Optimise with AI', disabled: hasText ? undefined : 'Write a statement first.', onSelect: () => ask('optimize_sql') },
    { kind: 'item', label: 'Fix with AI', disabled: !hasText ? 'Write a statement first.' : !lastError ? 'The last run had no error.' : undefined, onSelect: () => ask('fix_error') },
  ]
  const settingsItems: readonly MenuItem[] = [
    { kind: 'item', label: 'Streamed results', checked: resultMode === 'streamed', onSelect: () => setResultMode('streamed') },
    { kind: 'item', label: 'Paged results', checked: resultMode === 'paged', onSelect: () => setResultMode('paged') },
    { kind: 'separator' },
    { kind: 'item', label: 'Manual transaction', checked: txnCtl.manual, disabled: tab.connectionId ? undefined : 'Pick a connection first.', onSelect: () => void txnCtl.call('setManual', !txnCtl.manual) },
    { kind: 'item', label: 'Begin a transaction', disabled: !tab.connectionId ? 'Pick a connection first.' : txnCtl.open ? 'A transaction is already open.' : undefined, onSelect: () => void txnCtl.call('begin') },
    { kind: 'separator' },
    { kind: 'item', label: 'Explain analyze…', disabled: hasText ? undefined : 'Write a statement first.', onSelect: () => doExplain(true) },
    { kind: 'item', label: 'Comment or uncomment lines', shortcut: 'Mod+/', onSelect: act('comment') },
    { kind: 'item', label: 'UPPERCASE the selection', onSelect: act('upper') },
    { kind: 'item', label: 'lowercase the selection', onSelect: act('lower') },
    { kind: 'item', label: 'Find…', onSelect: act('find') },
    { kind: 'item', label: 'Find and replace…', onSelect: act('replace') },
    { kind: 'item', label: 'Go to line…', onSelect: goToLine },
  ]
  // The History panel, filtered to this console's connection; a row there can be inserted into this console.
  const showHistory = () => {
    useHistory.getState().setFilters({ connectionId: tab.connectionId ?? '' })
    useNavPrefs.getState().setSidebar('history')
    if (!useUi.getState().explorerOpen) useUi.getState().toggleExplorer()
  }
  const icon = 'btn ghost icon'
  return (
    <div className="console">
      {conn?.environment === 'prod' && <div className="envbar" role="note">Production · {conn.name} — changes affect live data</div>}
      <div className="toolbar ctool" role="toolbar" aria-label="Console">
        <button className="btn primary icon" aria-label={hasSelection ? 'Run selection' : 'Run statement'} title={`${hasSelection ? 'Run the selection' : 'Run the statement at the cursor'} (${formatBinding('Mod+Enter')})`} onClick={() => doRun('statement')} aria-describedby={readOnly ? `ro-${tab.id}` : undefined}><Play size={15} aria-hidden /></button>
        <button className={icon} aria-label="Run all" title={`Run all statements (${formatBinding('Mod+R')}, ${formatBinding('Mod+Shift+Enter')})`} onClick={() => doRun('all')}><ListVideo size={16} aria-hidden /></button>
        {running && <button className="btn danger icon" aria-label="Stop" title={`Stop (${formatBinding('Mod+.')})`} onClick={doStop}><Square size={14} aria-hidden /></button>}
        <span className="sep" />
        <button className={icon} aria-label="Explain" title="Show the plan of the statement" disabled={!hasText} onClick={() => doExplain(false)}><Gauge size={15} aria-hidden /></button>
        <button className={icon} aria-label="Save query" title="Save the query" disabled={!hasText} onClick={() => openDialog({ kind: 'save-query', sql: tab.sql, connectionId: tab.connectionId })}><Bookmark size={15} aria-hidden /></button>
        <button className={icon} aria-label="History" title="What ran on this connection" onClick={showHistory}><History size={15} aria-hidden /></button>
        <button className={icon} aria-label="Format" title="Format the SQL" disabled={!hasText} onClick={() => void doFormat()}><WandSparkles size={15} aria-hidden /></button>
        <button className={icon} aria-label="AI actions" aria-haspopup="menu" title="Explain, optimise or fix with AI" onClick={(e) => setMenu({ ...below(e), label: 'AI actions', items: aiItems })}><Sparkles size={15} aria-hidden /></button>
        <button className={icon} aria-label="Console settings" aria-haspopup="menu" title="Result mode, transactions, editing" onClick={(e) => setMenu({ ...below(e), label: 'Console settings', items: settingsItems })}><Settings2 size={15} aria-hidden /></button>
        <TxnBar ctl={txnCtl} />
        <span style={{ flex: 1 }} />
        {conn && <span className={`badge ${conn.environment}`}>{conn.environment}</span>}
        {readOnly && <span id={`ro-${tab.id}`} className="badge" title="Writes are refused by the core"><Lock size={11} aria-hidden /> read-only</span>}
        <label className="sr-only" htmlFor={`conn-${tab.id}`}>Connection</label>
        <select id={`conn-${tab.id}`} className="input console-conn" value={tab.connectionId ?? ''} onChange={(e) => setTabConnection(tab.id, e.target.value as ConnectionId)}>
          <option value="" disabled>Pick a connection…</option>
          {items.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </select>
        <ScopePickers tabId={tab.id} connectionId={tab.connectionId} defaultDatabase={conn?.database ?? ''} />
      </div>
      <div style={{ flex: 1, minHeight: 80, display: 'flex', flexDirection: 'column' }}>
        <SqlEditor value={tab.sql} options={options} controller={controller} readOnlyHint={readOnly} host={host}
          onChange={(sql) => setSql(tab.id, sql)} onRun={(scope, offset, selection) => { cursor.current = { offset, selection }; doRun(scope) }} onStop={doStop}
          onCursor={(offset, selection, at) => { cursor.current = { offset, selection }; setHasSelection(selection !== ''); setPos(at) }} />
        <div className="edfoot" aria-label="Editor status"><span data-testid="cursor-pos">Ln {pos.line}, Col {pos.col}</span></div>
      </div>
      <Resizer orientation="horizontal" invert value={resultsHeight} min={80} max={700} label="Resize results" onChange={(v) => setLayout({ resultsHeight: v })} />
      {menu && <ContextMenu x={menu.x} y={menu.y} label={menu.label} onClose={() => setMenu(null)} items={menu.items} />}
      <div style={{ height: resultsHeight, display: 'flex', flexDirection: 'column' }}>
        <ResultsPanel tabId={tab.id}
          run={consoleRun ?? EMPTY_RUN} ctx={{ tabId: tab.id, connectionId: tab.connectionId }}
          onPin={(id) => pin(tab.id, id)} onUseSql={(sql) => setSql(tab.id, sql)} />
      </div>
    </div>
  )
}
