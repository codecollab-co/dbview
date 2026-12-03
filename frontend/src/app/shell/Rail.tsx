import { Bookmark, ChevronDown, ChevronRight, Command, Ellipsis, FolderTree, History, PanelLeftClose, PanelLeftOpen, Settings, ShieldCheck, Sparkles } from 'lucide-react'
import { pendingCount, useApprovals } from '../../state/approvals'
import { runCommand, useBinding, withHint } from '../keys'
import { useNavPrefs, type Sidebar } from '../../state/navPrefs'
import { useUi } from '../../state/ui'
import { registerRailItem, useRegistry, type RailItem } from '../registry'

/** Opens a left panel; pressing the button of the panel that is already open hides the sidebar. */
function showSidebar(which: Sidebar): void {
  const { explorerOpen } = useUi.getState()
  const { sidebar, setSidebar } = useNavPrefs.getState()
  if (explorerOpen && sidebar === which) useUi.getState().toggleExplorer()
  else setSidebar(which)
}
/** The rail button of a left panel is pressed while that panel shows. */
function sidebarActive(which: Sidebar) {
  return function useActive(): boolean {
    const open = useUi((s) => s.explorerOpen)
    const current = useNavPrefs((s) => s.sidebar)
    return open && current === which
  }
}

function ApprovalsBadge() {
  const waiting = useApprovals((s) => pendingCount(s.items))
  return waiting > 0 ? <span className="count" aria-hidden>{waiting}</span> : null
}

const BUILT_IN: readonly RailItem[] = [
  { id: 'explorer', label: 'Explorer', icon: FolderTree, order: 100, run: () => showSidebar('explorer'), useActive: sidebarActive('explorer') },
  { id: 'saved', label: 'Saved queries', icon: Bookmark, order: 200, run: () => showSidebar('saved'), useActive: sidebarActive('saved') },
  { id: 'history', label: 'History', icon: History, order: 300, run: () => showSidebar('history'), useActive: sidebarActive('history') },
  { id: 'ai', label: 'AI assistant', icon: Sparkles, order: 400, run: () => useUi.getState().toggleAi(), useActive: () => useUi((s) => s.aiOpen) },
  { id: 'approvals', label: 'Approvals', icon: ShieldCheck, order: 500, run: () => useUi.getState().openDialog({ kind: 'approvals' }), Badge: ApprovalsBadge },
  { id: 'palette', label: 'Command palette', icon: Command, order: 900, run: () => runCommand('palette') },
]

for (const item of BUILT_IN) registerRailItem(item)

/** The command whose shortcut a rail tooltip shows. */
const RAIL_COMMAND: Readonly<Record<string, string>> = { explorer: 'view.workspace', ai: 'ai.toggle', dashboards: 'view.dashboard', tasks: 'view.tasks', palette: 'palette' }

/** The few tools used all day sit at the top of the rail; the rest are under "More tools", which can be folded away. */
const PRIMARY: ReadonlySet<string> = new Set(['explorer', 'ai', 'dashboards'])

export function Rail() {
  const items = useRegistry((s) => s.rail)
  const sorted = [...items].sort((a, b) => a.order - b.order)
  const wide = useNavPrefs((s) => s.railWide)
  const toggle = useNavPrefs((s) => s.toggleRail)
  const more = useNavPrefs((s) => s.railMore)
  const toggleMore = useNavPrefs((s) => s.toggleRailMore)
  const MoreIcon = more ? ChevronDown : ChevronRight
  // A request waiting for approval must not hide in the folded group.
  const waiting = useApprovals((s) => pendingCount(s.items))
  const hidden = !more && waiting > 0
  return (
    <nav className="rail" aria-label="Main">
      <button className="btn ghost" aria-label={wide ? 'Collapse the rail' : 'Show rail labels'} title={wide ? 'Collapse the rail' : 'Show rail labels'} aria-expanded={wide} onClick={toggle}>{wide ? <PanelLeftClose size={18} /> : <PanelLeftOpen size={18} />}</button>
      {sorted.filter((it) => PRIMARY.has(it.id)).map((it) => <RailButton key={it.id} item={it} />)}
      <button className="btn ghost" aria-label={hidden ? `More tools, ${waiting} approval${waiting === 1 ? '' : 's'} waiting` : 'More tools'} title={more ? 'Hide more tools' : 'Show more tools'} aria-expanded={more} aria-controls="rail-more" onClick={toggleMore}>
        <Ellipsis size={18} /><span className="rail-label" aria-hidden>More tools</span>{wide && <MoreIcon size={12} aria-hidden />}{hidden && <span className="count" aria-hidden>{waiting}</span>}
      </button>
      <div id="rail-more" role="group" aria-label="More tools" className="rail-more" hidden={!more}>
        {sorted.filter((it) => !PRIMARY.has(it.id)).map((it) => <RailButton key={it.id} item={it} />)}
      </div>
      <span className="spacer" />
      <button className="btn ghost" aria-label="Settings" title="Settings (⌘,)" onClick={() => runCommand('app.settings')}><Settings size={18} /><span className="rail-label" aria-hidden>Settings</span></button>
    </nav>
  )
}

function RailButton({ item }: { item: RailItem }) {
  const active = item.useActive?.() ?? false
  const Icon = item.icon
  const Badge = item.Badge
  // An approvals badge changes the accessible name, as the first release did: "Approvals, 1 waiting".
  const waiting = useApprovals((s) => (item.id === 'approvals' ? pendingCount(s.items) : 0))
  const hint = useBinding(RAIL_COMMAND[item.id] ?? '')
  return (
    <button className="btn ghost" aria-label={waiting > 0 ? `${item.label}, ${waiting} waiting` : item.label} title={withHint(item.label, hint)} aria-pressed={item.useActive ? active : undefined} onClick={item.run}>
      <Icon size={18} /><span className="rail-label" aria-hidden>{item.label}</span>{Badge && <Badge />}
    </button>
  )
}
