import { ChevronDown, Pin, Plus, X } from 'lucide-react'
import { useState } from 'react'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { qualifiedName } from '../../lib/names'
import { useConnections } from '../../state/connections'
import { useUi } from '../../state/ui'
import { paneOf, useWorkspace, type Pane, type Tab } from '../../state/workspace'
import { runCommand } from '../keys'

type TabMenu = { readonly x: number; readonly y: number; readonly id: string }

/** The tab's text: its own title, then the connection in brackets, so the same table on two connections reads differently. */
export const tabLabel = (title: string, connectionName: string | undefined): string => (connectionName ? `${title}[${connectionName}]` : title)

type TabActions = {
  rename: () => void; togglePin: () => void; duplicate: () => void; copyReference: () => void
  close: () => void; closeOthers: () => void; closeToLeft: () => void; closeToRight: () => void; closeAll: () => void
  splitRight: () => void; splitDown: () => void
}

/** The tab menu: pin, rename, the close family, duplicate, copy reference and split. Pure, so the order is tested. */
export function tabMenuItems(tab: Tab, index: number, count: number, act: TabActions): readonly MenuItem[] {
  return [
    { kind: 'item', label: tab.pinned ? 'Unpin' : 'Pin', onSelect: act.togglePin },
    { kind: 'item', label: 'Rename…', onSelect: act.rename },
    { kind: 'separator' },
    { kind: 'item', label: 'Close', shortcut: '⌘W', onSelect: act.close },
    { kind: 'item', label: 'Close others', onSelect: act.closeOthers },
    ...(index > 0 ? [{ kind: 'item', label: 'Close to the left', onSelect: act.closeToLeft } as const] : []),
    ...(index < count - 1 ? [{ kind: 'item', label: 'Close to the right', onSelect: act.closeToRight } as const] : []),
    { kind: 'item', label: 'Close all', onSelect: act.closeAll },
    { kind: 'separator' },
    { kind: 'item', label: 'Duplicate', onSelect: act.duplicate },
    { kind: 'item', label: 'Copy reference', onSelect: act.copyReference },
    { kind: 'separator' },
    { kind: 'item', label: 'Split right', onSelect: act.splitRight },
    { kind: 'item', label: 'Split down', onSelect: act.splitDown },
  ]
}

/** One pane's tab bar: the tabs of that pane only. The first pane also carries the buttons that act on the whole work area. */
export function TabStrip({ pane, shownId }: { pane: Pane; shownId: string | null }) {
  const { tabs: all, activeId, split, activate, close, closeOthers, closeToLeft, closeToRight, closeAll, rename, togglePin, duplicate, splitTab, moveToPane } = useWorkspace()
  const conns = useConnections((s) => s.items)
  const openDialog = useUi((s) => s.openDialog)
  const toast = useUi((s) => s.toast)
  const [menu, setMenu] = useState<TabMenu | null>(null)
  const [list, setList] = useState<{ readonly x: number; readonly y: number } | null>(null)
  const [dropping, setDropping] = useState(false)
  const tabs = all.filter((t) => paneOf(split, t.id) === pane)
  const menuIdx = menu ? tabs.findIndex((t) => t.id === menu.id) : -1
  const menuTab = tabs[menuIdx]
  const nameOf = (t: Tab) => conns.find((c) => c.id === t.connectionId)?.name
  const onKey = (e: React.KeyboardEvent) => {
    const i = tabs.findIndex((t) => t.id === shownId)
    const j = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : -1
    const t = tabs[j]
    if (t) { e.preventDefault(); activate(t.id); document.getElementById(`tab-${t.id}`)?.focus() }
    else if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && shownId) {
      e.preventDefault()
      const r = document.getElementById(`tab-${shownId}`)?.getBoundingClientRect()
      setMenu({ x: r?.left ?? 0, y: r?.bottom ?? 0, id: shownId })
    }
  }
  const prod = (t: Tab) => conns.find((c) => c.id === t.connectionId)?.environment === 'prod'
  const copyReference = (t: Tab) => {
    const c = conns.find((x) => x.id === t.connectionId)
    const text = t.kind === 'table' ? qualifiedName(c?.typeId ?? '', t.ref) : tabLabel(t.title, c?.name)
    void navigator.clipboard.writeText(text).then(() => toast(`Copied ${text}`), () => toast('Could not copy', 'danger'))
  }
  return (
    <div className={`tabbar${dropping ? ' drop' : ''}`}
      onDragOver={(e) => { if (split && e.dataTransfer.types.includes('text/dbview-tab')) { e.preventDefault(); setDropping(true) } }}
      onDragLeave={() => setDropping(false)}
      onDrop={(e) => { setDropping(false); const id = e.dataTransfer.getData('text/dbview-tab'); if (id) { e.preventDefault(); moveToPane(id, pane) } }}>
      <div className="tabs" role="tablist" aria-label={pane === 'first' ? 'Open tabs' : 'Open tabs, second pane'} onKeyDown={onKey}>
        {tabs.map((t) => (
          <button key={t.id} id={`tab-${t.id}`} role="tab" aria-selected={t.id === shownId} aria-controls={`panel-${t.id}`} tabIndex={t.id === shownId ? 0 : -1}
            className={`tab ${t.kind === 'table' && t.preview ? 'preview' : ''} ${prod(t) ? 'prod' : ''}`} onClick={() => activate(t.id)} title={tabLabel(t.title, nameOf(t))}
            draggable={split !== null} onDragStart={(e) => { e.dataTransfer.setData('text/dbview-tab', t.id); e.dataTransfer.effectAllowed = 'move' }}
            onAuxClick={(e) => { if (e.button === 1) close(t.id) }}
            onContextMenu={(e) => { e.preventDefault(); setMenu({ x: e.clientX, y: e.clientY, id: t.id }) }}>
            {t.pinned && <Pin size={11} aria-label="pinned" />}
            <span className="tab-title">{tabLabel(t.title, nameOf(t))}</span>
            {prod(t) && <span className="badge prod">prod</span>}
            <span className="tab-close" aria-hidden onClick={(e) => { e.stopPropagation(); close(t.id) }}><X size={12} /></span>
          </button>
        ))}
      </div>
      {menu && menuTab && (
        <ContextMenu x={menu.x} y={menu.y} label="Tab actions" onClose={() => setMenu(null)} items={tabMenuItems(menuTab, menuIdx, tabs.length, {
          rename: () => openDialog({ kind: 'prompt', title: 'Rename tab', label: 'Tab name', initial: menuTab.title, action: 'Rename', onSubmit: (v) => { rename(menu.id, v); return null } }),
          togglePin: () => togglePin(menu.id), duplicate: () => duplicate(menu.id), copyReference: () => copyReference(menuTab), close: () => close(menu.id),
          closeOthers: () => closeOthers(menu.id), closeToLeft: () => closeToLeft(menu.id), closeToRight: () => closeToRight(menu.id), closeAll,
          splitRight: () => splitTab(menu.id, 'right'), splitDown: () => splitTab(menu.id, 'down'),
        })} />
      )}
      {list && (
        <ContextMenu x={list.x} y={list.y} label="All open tabs" onClose={() => setList(null)}
          items={all.map((t): MenuItem => ({ kind: 'item', label: tabLabel(t.title, nameOf(t)), checked: t.id === activeId, onSelect: () => activate(t.id) }))} />
      )}
      <button className="btn ghost icon" aria-label="All open tabs" title="All open tabs" disabled={all.length === 0} aria-haspopup="menu"
        onClick={(e) => { const r = e.currentTarget.getBoundingClientRect(); setList({ x: r.right - 220, y: r.bottom }) }}><ChevronDown size={16} /></button>
      {pane === 'first' && <>
        <button className="btn ghost icon tabbar-extra" aria-label="Close tab" title="Close tab" disabled={!activeId} onClick={() => activeId && close(activeId)}><X size={16} /></button>
        <button className="btn ghost icon" aria-label="New console" title="New console" onClick={() => runCommand('console.new')}><Plus size={16} /></button>
        <button className="btn ghost tabbar-extra" onClick={() => runCommand('palette')} aria-label="Search commands">⌘K<span className="tabbar-search-text"> search</span></button>
      </>}
    </div>
  )
}
