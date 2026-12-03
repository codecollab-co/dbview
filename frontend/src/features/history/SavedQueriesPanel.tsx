import { MoreHorizontal, Search } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { SavedQuery } from '../../api/nav'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { groupByFolder, linkConsole, useSaved } from '../../state/saved'
import { useConnections } from '../../state/connections'
import { useNavPrefs } from '../../state/navPrefs'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'

type Menu = { readonly x: number; readonly y: number; readonly q: SavedQuery }

/** Saved queries of every connection and the global ones: open, rename, move to a folder, copy, delete. */
export function SavedQueriesPanel() {
  const { status, items, load } = useSaved()
  const conns = useConnections((s) => s.items)
  const ws = useWorkspace()
  const openDialog = useUi((s) => s.openDialog)
  const toast = useUi((s) => s.toast)
  const [text, setText] = useState('')
  const [scope, setScope] = useState<'all' | 'global' | 'here'>('all')
  const [menu, setMenu] = useState<Menu | null>(null)
  useEffect(() => { void load() }, [load])

  const active = ws.tabs.find((t) => t.id === ws.activeId)?.connectionId ?? null
  const scoped = useMemo(() => items.filter((s) => (scope === 'all' ? true : scope === 'global' ? !s.connectionId : s.connectionId === active || !s.connectionId)), [items, scope, active])
  const groups = useMemo(() => groupByFolder(scoped, text), [scoped, text])

  const open = (q: SavedQuery) => {
    const own = conns.find((c) => c.id === q.connectionId)
    const target = own?.id ?? active
    linkConsole(ws.newConsole(target, q.sql), q)
    useNavPrefs.getState().addRecent({ kind: 'query', connectionId: target, name: q.name, sql: q.sql })
  }
  const fail = (e: string | null) => { if (e) toast(e, 'danger') }
  const items2 = (q: SavedQuery): readonly MenuItem[] => [
    { kind: 'item', label: 'Open in a new console', onSelect: () => open(q) },
    { kind: 'item', label: 'Copy SQL', onSelect: () => { void navigator.clipboard.writeText(q.sql).then(() => toast('Copied the SQL'), () => toast('Could not copy', 'danger')) } },
    { kind: 'separator' },
    { kind: 'item', label: 'Rename…', onSelect: () => openDialog({ kind: 'prompt', title: 'Rename saved query', label: 'Name', initial: q.name, action: 'Rename', onSubmit: async (v) => useSaved.getState().rename(q.id, v) }) },
    { kind: 'item', label: 'Move to folder…', onSelect: () => openDialog({ kind: 'prompt', title: 'Move saved query', label: 'Folder', initial: q.folder ?? '', action: 'Move', optional: true, hint: 'Empty puts it at the top level.', onSubmit: async (v) => useSaved.getState().move(q.id, v) }) },
    { kind: 'item', label: 'Edit and save again…', onSelect: () => openDialog({ kind: 'save-query', sql: q.sql, connectionId: conns.find((c) => c.id === q.connectionId)?.id ?? null, query: { id: q.id, name: q.name, folder: q.folder ?? '' } }) },
    { kind: 'separator' },
    { kind: 'item', label: 'Delete…', danger: true, onSelect: () => openDialog({ kind: 'confirm', title: `Delete ${q.name}?`, body: 'The saved query is removed. Queries already opened from it are not touched.', action: 'Delete', onConfirm: () => { void useSaved.getState().remove(q.id).then(fail) } }) },
  ]

  let body: React.ReactNode
  if (status.kind === 'loading') body = <Skeleton />
  else if (status.kind === 'error') body = <ErrorState error={{ message: 'Could not load saved queries', hint: status.message }} onRetry={() => void load()} />
  else if (items.length === 0) body = <EmptyState title="No saved queries yet" hint="Write a query in a console and press Save query (the editor's save shortcut) to keep it here." />
  else if (groups.length === 0) body = <EmptyState title="No saved query matches" hint="Try a shorter text or another scope." />
  else body = (
    <div className="saved-list" role="list" aria-label="Saved queries">
      {groups.map((g) => (
        <div key={g.folder} role="listitem">
          {g.folder !== '' && <h3 className="saved-folder">{g.folder}</h3>}
          <ul style={{ listStyle: 'none', margin: 0, padding: 0 }}>
            {g.items.map((q) => (
              <li key={q.id} className="saved-row" data-testid="saved-row">
                <button className="saved-open" onClick={() => open(q)} onContextMenu={(e) => { e.preventDefault(); setMenu({ x: e.clientX, y: e.clientY, q }) }}
                  onKeyDown={(e) => { if (e.key === 'F2') { e.preventDefault(); setMenu({ x: 0, y: 0, q }) } }} title={q.sql}>
                  <span className="saved-name">{q.name}</span>
                  <span className="muted saved-scope">{q.connectionName ?? 'Global'}</span>
                </button>
                <button className="btn ghost icon" aria-label={`Actions for ${q.name}`} onClick={(e) => { const r = e.currentTarget.getBoundingClientRect(); setMenu({ x: r.left, y: r.bottom, q }) }}><MoreHorizontal size={14} /></button>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  )
  return (
    <>
      <div className="explorer-head"><h2 style={{ fontSize: 13 }} id="saved-title">Saved queries</h2></div>
      <div className="explorer-search panel-filters">
        <label className="sr-only" htmlFor="saved-search">Search saved queries</label>
        <div style={{ position: 'relative' }}>
          <Search size={14} aria-hidden style={{ position: 'absolute', left: 8, top: 7, color: 'var(--muted)' }} />
          <input id="saved-search" className="input" style={{ paddingLeft: 28 }} placeholder="Search…" value={text} onChange={(e) => setText(e.target.value)} />
        </div>
        <label className="sr-only" htmlFor="saved-scope">Which saved queries</label>
        <select id="saved-scope" className="input" value={scope} onChange={(e) => setScope(e.target.value === 'global' ? 'global' : e.target.value === 'here' ? 'here' : 'all')}>
          <option value="all">All connections</option><option value="here">This connection and global</option><option value="global">Global only</option>
        </select>
      </div>
      <div className="panel-body" aria-labelledby="saved-title">{body}</div>
      {menu && <ContextMenu x={menu.x} y={menu.y} label={`${menu.q.name} actions`} items={items2(menu.q)} onClose={() => setMenu(null)} />}
    </>
  )
}
