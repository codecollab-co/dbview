import { Info, X } from 'lucide-react'
import { EmptyState } from '../../components/States'
import { Resizer } from '../../components/Resizer'
import { Toasts } from '../../components/Toasts'
import { useBinding, withHint } from '../keys'
import { AiPanel } from '../../features/ai/AiPanel'
import { ConsoleTab } from '../../features/editor/ConsoleTab'
import '../../features/dashboards/register'
import '../../features/explorer/register'
import { ExplorerTree } from '../../features/explorer/ExplorerTree'
import { InfoPanel } from '../../features/explorer/InfoPanel'
import { HistorySidebar } from '../../features/history/HistoryPanel'
import { SavedQueriesPanel } from '../../features/history/SavedQueriesPanel'
import { TableTab } from '../../features/results/TableTab'
import { TaskStrip } from '../../features/tasks/TaskCenter'
import { useConnections } from '../../state/connections'
import { useCurrentConnectionId } from '../../state/currentConnection'
import { useNavPrefs } from '../../state/navPrefs'
import { useUi } from '../../state/ui'
import { paneOf, useWorkspace, type Pane, type Tab } from '../../state/workspace'
import { DataHost } from '../DataHost'
import { Dialogs } from '../Dialogs'
import { registerDock, registerStatusItem, useRegistry } from '../registry'
import { Rail } from './Rail'
import { StatusBar } from './StatusBar'
import { TabStrip } from './TabStrip'

// The running-tasks count lives in the status bar's `tasks` slot (the task center is ui-data's).
registerStatusItem({ id: 'tasks', order: 100, Component: TaskStrip })

// The AI chat sits in the right-hand dock slot. The panel is the AI feature's; the shell only mounts it.
registerDock(AiPanel)

export function Shell() {
  const { explorerOpen, aiOpen, infoOpen, explorerWidth, setLayout } = useUi()
  const sidebar = useNavPrefs((s) => s.sidebar)
  const railWide = useNavPrefs((s) => s.railWide)
  const split = useWorkspace((s) => s.split)
  const Dock = useRegistry((s) => s.dock)
  return (
    <div className={`app${railWide ? ' rail-wide' : ''}`}>
      <Rail />
      <div className="main">
        {explorerOpen && <>
          <aside className="explorer" style={{ width: explorerWidth }} aria-label="Explorer">
            {sidebar === 'explorer' && <ExplorerTree />}
            {sidebar === 'saved' && <SavedQueriesPanel />}
            {sidebar === 'history' && <HistorySidebar />}
          </aside>
          <Resizer orientation="vertical" value={explorerWidth} min={160} max={520} label="Resize explorer" onChange={(v) => setLayout({ explorerWidth: v })} />
        </>}
        <main className="work">
          <div className={`panes${split ? ` split-${split.dir}` : ''}`}>
            <PaneView pane="first" />
            {split && <PaneView pane="second" />}
          </div>
        </main>
        {infoOpen && <InfoDock />}
        {aiOpen && Dock && <ChatDock><Dock /></ChatDock>}
        <SideStrip />
      </div>
      <StatusBar />
      <Dialogs />
      <DataHost />
      <Toasts />
    </div>
  )
}

/** The thin strip at the right edge: one button per dock panel that is not the chat (the chat opens from the rail). */
function SideStrip() {
  const infoOpen = useUi((s) => s.infoOpen)
  const toggleInfo = useUi((s) => s.toggleInfo)
  return (
    <div className="side-strip" role="toolbar" aria-label="Side panels" aria-orientation="vertical">
      <button className="btn ghost icon" aria-label="Info" title="Info: the definition of the selected object" aria-pressed={infoOpen} onClick={toggleInfo}><Info size={16} /></button>
    </div>
  )
}

function InfoDock() {
  const toggleInfo = useUi((s) => s.toggleInfo)
  return (
    <div className="dock info-dock" role="complementary" aria-label="Info">
      <div className="dock-head"><span>Info</span><button className="btn ghost icon" aria-label="Close info" title="Close info" onClick={toggleInfo}><X size={14} /></button></div>
      <InfoPanel />
    </div>
  )
}

function ChatDock({ children }: { children: React.ReactNode }) {
  const toggleAi = useUi((s) => s.toggleAi)
  const hint = useBinding('ai.toggle')
  return (
    <div className="dock">
      <div className="dock-head"><span>Chat</span><button className="btn ghost icon" aria-label="Close chat" title={withHint('Close chat', hint)} onClick={toggleAi}><X size={14} /></button></div>
      {children}
    </div>
  )
}

/** One pane of the work area: its tab bar and the panels of its tabs. Only the pane's shown tab is visible. */
function PaneView({ pane }: { pane: Pane }) {
  const { tabs, activeId, split, activate } = useWorkspace()
  const mine = tabs.filter((t) => paneOf(split, t.id) === pane)
  const shownId = split ? split.active[pane] : activeId
  const shown = mine.find((t) => t.id === shownId)
  const watermark = useNavPrefs((s) => (shown?.connectionId ? s.watermarks[shown.connectionId] : undefined))
  return (
    <section className="pane" aria-label={split ? (pane === 'first' ? 'First pane' : 'Second pane') : undefined} onPointerDownCapture={() => { if (shownId && shownId !== activeId) activate(shownId) }}>
      <TabStrip pane={pane} shownId={shownId} />
      <div className="tab-panel">
        {tabs.length === 0 && <Welcome />}
        {mine.map((t) => (
          <div key={t.id} role="tabpanel" id={`panel-${t.id}`} aria-labelledby={`tab-${t.id}`} hidden={t.id !== shownId} style={{ display: t.id === shownId ? 'flex' : 'none', flex: 1, minHeight: 0, flexDirection: 'column' }}>
            <TabBody tab={t} active={t.id === activeId} />
          </div>
        ))}
        {watermark && <div className="watermark" aria-hidden data-testid="watermark">{watermark}</div>}
      </div>
    </section>
  )
}

function TabBody({ tab, active }: { tab: Tab; active: boolean }) {
  const views = useRegistry((s) => s.views)
  switch (tab.kind) {
    case 'console': return <ConsoleTab tab={tab} active={active} />
    case 'table': return <TableTab tab={tab} />
    case 'view': {
      const View = views[tab.view]
      return View ? <View tab={tab} /> : <EmptyState title="This view is not available" hint={`Nothing in this build draws “${tab.view}”. Close the tab.`} />
    }
  }
}

function Welcome() {
  const items = useConnections((s) => s.items)
  const openDialog = useUi((s) => s.openDialog)
  const newConsole = useWorkspace((s) => s.newConsole)
  const current = useCurrentConnectionId()
  return items.length === 0
    ? <EmptyState title="Welcome to DBView" hint="Add a connection, then open a table or write SQL." action={{ label: 'New connection', onClick: () => openDialog({ kind: 'connection', editId: null }) }} />
    : <EmptyState title="Nothing open" hint="Open a table from the explorer or start a console." action={{ label: 'New console', onClick: () => newConsole(current) }} />
}
