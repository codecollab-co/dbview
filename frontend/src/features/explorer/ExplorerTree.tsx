import { FolderPlus, Lock, RefreshCw, Search, Eye, EyeOff, ChevronDown, ChevronRight } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { SWATCHES, errorMessage, type ConnectionId } from '../../api/types'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { EmptyState, ErrorState, Skeleton } from '../../components/States'
import { useConnections } from '../../state/connections'
import { loadForSearch, useExplorer } from '../../state/explorer'
import { useGroups } from '../../state/groups'
import { useNavPrefs } from '../../state/navPrefs'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { KIND_LABEL, connectionNode, flatten, treeRoots, type FlatRow, type TreeNode } from './treeModel'
import { menuEntries, openObject, perform, refreshAll } from './explorerActions'
import { MENU_ICON } from './menuIcons'
import { requestComment, useComments } from './tableComments'
import { objectNode } from './treeModel'
import { NewConnectionMenu } from '../connections/NewConnectionMenu'
import { NodeIcon } from './NodeIcon'
import { ServerMatches } from './ServerMatches'

const ROW = 24
type MenuState = { readonly x: number; readonly y: number; readonly node: TreeNode; readonly sub?: 'colour' | 'group' }

/** The comment of a table, read once when its row shows. */
function RowComment({ node }: { node: Extract<TreeNode, { kind: 'object' }> }) {
  const text = useComments((s) => s.byKey[node.key])
  useEffect(() => { requestComment(node.key, node.connectionId, node.ref) }, [node.key, node.connectionId, node.ref])
  return text ? <span className="tree-comment" title={text}>{text}</span> : null
}

export function ExplorerTree() {
  const { items, status, load, sessions, openError, tunnels } = useConnections()
  const groups = useGroups((s) => s.items)
  const ex = useExplorer()
  const showSystem = useNavPrefs((s) => s.showSystem)
  const toggleSystem = useNavPrefs((s) => s.toggleSystem)
  const allPinned = useNavPrefs((s) => s.pinned)
  const pinned = useMemo(() => allPinned.filter((p) => items.some((c) => c.id === p.connectionId)), [allPinned, items])
  const openDialog = useUi((s) => s.openDialog)
  const [menu, setMenu] = useState<MenuState | null>(null)
  const [scrollTop, setScrollTop] = useState(0)
  const [viewH, setViewH] = useState(400)
  const [dropKey, setDropKey] = useState<string | null>(null)
  const treeRef = useRef<HTMLDivElement>(null)
  /** The element that holds focus and the `tree` role; the scroll box around it is `treeRef`. */
  const focusRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)

  const { roots, inGroup } = useMemo(() => treeRoots(groups, items), [groups, items])
  const openGroups = useMemo(() => new Set([...ex.expanded, ...groups.filter((g) => !g.collapsed).map((g) => `g|${g.id}`)]), [ex.expanded, groups])
  const kids = useMemo(() => ({ ...inGroup, ...ex.children }), [inGroup, ex.children])
  const rows = useMemo(() => flatten(roots, kids, openGroups, ex.filter, showSystem), [roots, kids, openGroups, ex.filter, showSystem])
  const nodeRows = useMemo(() => rows.filter((r): r is Extract<FlatRow, { kind: 'node' }> => r.kind === 'node'), [rows])
  const focusKey = ex.selected ?? nodeRows[0]?.node.key ?? null

  useEffect(() => { if (ex.filter) void loadForSearch(items.map(connectionNode)) }, [ex.filter, items, sessions])
  useEffect(() => {
    const el = treeRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setViewH(el.clientHeight))
    ro.observe(el)
    return () => ro.disconnect()
  }, [status.kind])
  useEffect(() => {
    const h = () => searchRef.current?.focus()
    window.addEventListener('dbview:focus-search', h)
    return () => window.removeEventListener('dbview:focus-search', h)
  }, [])

  const activate = (node: TreeNode, sticky: boolean) => {
    if (node.kind === 'group') void useGroups.getState().setCollapsed(node.group.id, !node.group.collapsed)
    else if (node.kind === 'object') openObject(node.connectionId, node.ref, sticky)
    else if (node.kind === 'foreign-key') followForeignKey(node)
    else if (node.kind === 'connection' || node.kind === 'database' || node.kind === 'schema' || node.kind === 'folder' || node.kind === 'section') ex.toggle(node)
  }
  /** A foreign key row opens the table it points to. The key's own table is the parent in the key path. */
  const followForeignKey = (node: Extract<TreeNode, { kind: 'foreign-key' }>) => {
    const parts = node.key.split('|')
    const connectionId = parts[1] as ConnectionId | undefined
    const catalog = parts[2] || undefined
    if (connectionId) openObject(connectionId, { kind: 'table', name: node.info.refTable, schema: node.info.refSchema, ...(catalog ? { catalog } : {}) }, true)
  }

  const closeMenu = () => { setMenu(null); focusRef.current?.focus() }
  const itemsFor = (m: MenuState): readonly MenuItem[] => {
    const { node } = m
    if (m.sub === 'colour') {
      const current = node.kind === 'connection' ? node.conn.color : node.kind === 'group' ? node.group.color : ''
      return SWATCHES.map((c) => ({ kind: 'item', label: c, swatch: c, checked: c === current, onSelect: () => { void setColour(node, c) } }))
    }
    if (m.sub === 'group' && node.kind === 'connection') {
      const id = node.conn.id
      return [
        ...groups.map((g): MenuItem => ({ kind: 'item', label: g.name, checked: g.id === node.conn.groupId, onSelect: () => { void useGroups.getState().move({ ids: [id], groupId: g.id }) } })),
        { kind: 'item', label: 'No group', checked: node.conn.groupId === '', onSelect: () => { void useGroups.getState().move({ ids: [id], groupId: '' }) } },
        { kind: 'separator' },
        { kind: 'item', label: 'New group…', onSelect: () => newGroup(id) },
      ]
    }
    const { entries, extra } = menuEntries(node, ex.expanded.has(node.key))
    const list: MenuItem[] = entries.map((e): MenuItem => {
      if (e.kind === 'separator') return e
      const sub = e.action === 'colour' ? 'colour' : e.action === 'move-to-group' ? 'group' : undefined
      return { kind: 'item', label: e.label, ...(MENU_ICON[e.action] ? { icon: MENU_ICON[e.action] } : {}), ...(e.danger ? { danger: true } : {}), ...(e.disabled ? { disabled: e.disabled } : {}), onSelect: sub ? () => setMenu({ ...m, sub }) : () => perform(e.action, node) }
    })
    if (extra.length > 0) list.push({ kind: 'separator' }, ...extra.map((x): MenuItem => ({ kind: 'item', label: x.label, danger: x.danger, onSelect: x.run })))
    return list
  }
  const setColour = async (node: TreeNode, color: string) => {
    try {
      if (node.kind === 'connection') { await getApi().nav.setConnectionColor(node.conn.id, color); await useConnections.getState().load() }
      else if (node.kind === 'group') await useGroups.getState().save({ id: node.group.id, name: node.group.name, color })
    } catch (e) { useUi.getState().toast(errorMessage(e), 'danger') }
  }
  const newGroup = (moveId?: ConnectionId) => openDialog({
    kind: 'prompt', title: 'New group', label: 'Group name', initial: '', action: 'Create',
    onSubmit: async (v) => {
      const g = await useGroups.getState().save({ name: v })
      if (!g) return 'Could not create the group.'
      if (moveId) await useGroups.getState().move({ ids: [moveId], groupId: g.id })
      return null
    },
  })

  const onDrop = (target: TreeNode | null, e: React.DragEvent) => {
    e.preventDefault()
    setDropKey(null)
    const dragged = e.dataTransfer.getData('text/dbview-node')
    const [kind, id] = dragged.split(':')
    if (!kind || !id || (target && target.key === `${kind === 'group' ? 'g' : 'c'}|${id}`)) return
    const move = useGroups.getState().move
    if (kind === 'connection') {
      if (!target) void move({ ids: [id], groupId: '' })
      else if (target.kind === 'group') void move({ ids: [id], groupId: target.group.id })
      else if (target.kind === 'connection') void move({ ids: [id], groupId: target.conn.groupId, beforeId: target.conn.id })
    } else if (kind === 'group' && target?.kind === 'group') void move({ ids: [id], beforeId: target.group.id })
  }
  const draggable = (n: TreeNode) => (n.kind === 'group' || n.kind === 'connection') && !ex.filter
  const canDrop = (n: TreeNode) => n.kind === 'group' || n.kind === 'connection'

  const onKeyDown = (e: React.KeyboardEvent) => {
    const i = nodeRows.findIndex((r) => r.node.key === focusKey)
    const cur = nodeRows[i]
    const go = (j: number) => { const n = nodeRows[Math.max(0, Math.min(nodeRows.length - 1, j))]; if (n) { ex.select(n.node.key); scrollInto(n.node.key) } }
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') { e.preventDefault(); searchRef.current?.focus(); return } // Cmd+F in the tree searches the tree
    switch (e.key) {
      case 'ArrowDown': e.preventDefault(); go(i + 1); break
      case 'ArrowUp': e.preventDefault(); go(i - 1); break
      case 'Home': e.preventDefault(); go(0); break
      case 'End': e.preventDefault(); go(nodeRows.length - 1); break
      case 'PageDown': e.preventDefault(); go(i + Math.floor(viewH / ROW)); break
      case 'PageUp': e.preventDefault(); go(i - Math.floor(viewH / ROW)); break
      case 'ArrowRight': if (cur?.expandable) { e.preventDefault(); if (!cur.expanded) activate(cur.node, false); else go(i + 1) } break
      case 'ArrowLeft': if (cur) {
        e.preventDefault()
        if (cur.expanded) activate(cur.node, false)
        else { for (let j = i - 1; j >= 0; j--) if ((nodeRows[j]?.depth ?? 0) < cur.depth) { go(j); break } }
      } break
      case 'Enter': if (cur) { e.preventDefault(); activate(cur.node, true) } break
      case 'F5': if (cur) { e.preventDefault(); perform('refresh', cur.node) } break
      case 'ContextMenu': case 'F10': if (cur && (e.key === 'ContextMenu' || e.shiftKey)) {
        e.preventDefault()
        const r = treeRef.current?.querySelector(`[data-key="${CSS.escape(cur.node.key)}"]`)?.getBoundingClientRect()
        setMenu({ x: (r?.left ?? 0) + 24, y: (r?.bottom ?? 0), node: cur.node })
      } break
    }
  }
  const scrollInto = (key: string) => {
    const idx = rows.findIndex((r) => r.kind === 'node' && r.node.key === key)
    const el = treeRef.current
    if (!el || idx < 0) return
    if (idx * ROW < el.scrollTop) el.scrollTop = idx * ROW
    else if ((idx + 1) * ROW > el.scrollTop + el.clientHeight) el.scrollTop = (idx + 1) * ROW - el.clientHeight
  }

  const first = Math.max(0, Math.floor(scrollTop / ROW) - 5)
  const last = Math.min(rows.length, Math.ceil((scrollTop + viewH) / ROW) + 5)

  const asTree = status.kind === 'ready' && rows.length > 0
  let body: React.ReactNode
  if (status.kind === 'loading') body = <Skeleton />
  else if (status.kind === 'error') body = <ErrorState error={{ message: 'Could not load connections', hint: status.message }} onRetry={() => void load()} />
  else if (items.length === 0 && groups.length === 0) body = <EmptyState title="No connections yet" hint="Add your first connection to browse tables and run queries." action={{ label: 'New connection', onClick: () => openDialog({ kind: 'connection', editId: null }) }} />
  else if (rows.length === 0) body = <EmptyState title={`Nothing matches “${ex.filter}”`} hint="The tree only searches what you have opened. The matches below come from the server." />
  else body = (
    <div style={{ height: rows.length * ROW, position: 'relative' }}>
      {rows.slice(first, last).map((r, k) => {
        const top = (first + k) * ROW
        if (r.kind === 'status') {
          return <div key={r.key} className="tree-row" style={{ position: 'absolute', top, left: 0, right: 0, paddingLeft: 12 + r.depth * 16 + 18, color: r.tone === 'error' ? 'var(--danger)' : 'var(--muted)' }} role="treeitem" aria-level={r.depth + 1} aria-disabled aria-live="polite">{r.text}</div>
        }
        const n = r.node
        const tunnel = n.kind === 'connection' ? tunnels[n.conn.id] : undefined
        return (
          <div
            key={n.key} id={`tn-${n.key}`} data-key={n.key} data-kind={n.kind} role="treeitem" aria-level={r.depth + 1} aria-selected={ex.selected === n.key} aria-expanded={r.expandable ? r.expanded : undefined}
            className={`tree-row${dropKey === n.key ? ' drop' : ''}`} style={{ position: 'absolute', top, left: 0, right: 0, paddingLeft: 8 + r.depth * 16 }}
            draggable={draggable(n)}
            onDragStart={(e) => { e.dataTransfer.setData('text/dbview-node', `${n.kind}:${n.kind === 'group' ? n.group.id : n.kind === 'connection' ? n.conn.id : ''}`); e.dataTransfer.effectAllowed = 'move' }}
            onDragOver={(e) => { if (canDrop(n)) { e.preventDefault(); setDropKey(n.key) } }}
            onDragLeave={() => setDropKey((k) => (k === n.key ? null : k))}
            onDrop={(e) => onDrop(n, e)}
            onClick={() => { ex.select(n.key); focusRef.current?.focus(); activate(n, false) }}
            onDoubleClick={() => { if (n.kind === 'object') activate(n, true); else if (n.kind === 'folder' && (n.objKind === 'table' || n.objKind === 'view')) perform('open-list', n) }}
            onContextMenu={(e) => { e.preventDefault(); ex.select(n.key); setMenu({ x: e.clientX, y: e.clientY, node: n }) }}
          >
            <span style={{ width: 16, display: 'inline-flex' }} aria-hidden>
              {r.expandable && (r.expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />)}
            </span>
            <NodeIcon node={n} open={r.expanded} />
            <span className={n.kind === 'database' || n.kind === 'schema' ? (n.system ? 'muted' : undefined) : undefined} style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', minWidth: 0, ...(n.kind === 'column' ? { flex: '0 1 auto', maxWidth: '65%' } : n.kind === 'object' && n.ref.kind === 'table' ? { flex: '0 1 auto' } : { flex: 1 }) }} title={n.kind === 'column' ? n.comment : undefined}>{n.label}</span>
            {n.kind === 'object' && n.ref.kind === 'table' && <RowComment node={n} />}
            {r.count !== undefined && (n.kind === 'folder'
              ? <span className="muted" style={{ fontSize: 11 }} aria-label={`${r.count} ${KIND_LABEL[n.objKind]}`}>{r.count}</span>
              // On connection and database rows the count is a visual extra: it must not change the row's accessible name.
              : <span className="muted" style={{ fontSize: 11 }} aria-hidden title={`${r.count}${r.total !== undefined ? ` of ${r.total}` : ''} ${n.kind === 'connection' ? 'databases' : 'schemas'}${r.total !== undefined ? ' (system ones hidden)' : ''}`} data-testid="tree-count">{r.total !== undefined ? `${r.count} of ${r.total}` : r.count}</span>)}
            {n.kind === 'column' && <span className="muted mono" style={{ fontSize: 11, flex: '1 1 0', minWidth: 0, textAlign: 'right', overflow: 'hidden', textOverflow: 'ellipsis' }} title={n.typeName}>{n.typeName}{n.primaryKey ? ' · key' : ''}</span>}
            {n.kind === 'index' && <span className="muted mono" style={{ fontSize: 11 }}>{n.info.primary ? 'primary' : n.info.unique ? 'unique' : ''}</span>}
            {n.kind === 'foreign-key' && <span className="muted mono" style={{ fontSize: 11, overflow: 'hidden', textOverflow: 'ellipsis' }}>→ {n.info.refTable}</span>}
            {n.kind === 'group' && <span className="muted" style={{ fontSize: 11 }}>{n.group.connections}</span>}
            {n.kind === 'connection' && <>
              {n.conn.mode === 'read-only' && <Lock size={12} aria-label="read-only" />}
              {tunnel && tunnel.state !== 'closed' && <span className={`tdot ${tunnel.state}`} role="img" aria-label={`Tunnel ${tunnel.state}${tunnel.message ? `: ${tunnel.message}` : ''}`} title={`Tunnel ${tunnel.state}`} />}
              <span className={`badge ${n.conn.environment}`}>{n.conn.environment}</span>
              {openError[n.conn.id] ? <span className="badge prod">failed</span> : sessions[n.conn.id] ? <span className="sr-only">open</span> : null}
            </>}
          </div>
        )
      })}
    </div>
  )

  return (
    <>
      <div className="explorer-head">
        <h2 style={{ fontSize: 13 }} id="explorer-title">Explorer</h2>
        <span style={{ display: 'flex', gap: 2 }}>
          <button className="btn ghost icon" aria-label={showSystem ? 'Hide system databases' : 'Show system databases'} aria-pressed={showSystem} title={showSystem ? 'Hide system databases and schemas' : 'Show system databases and schemas'} onClick={toggleSystem}>{showSystem ? <Eye size={16} /> : <EyeOff size={16} />}</button>
          <button className="btn ghost icon" aria-label="Refresh all" title="Refresh all open connections" onClick={refreshAll}><RefreshCw size={16} /></button>
          <button className="btn ghost icon" aria-label="New group" title="New group" onClick={() => newGroup()}><FolderPlus size={16} /></button>
          <NewConnectionMenu />
        </span>
      </div>
      <div className="explorer-search">
        <label className="sr-only" htmlFor="tree-search">Filter explorer</label>
        <div style={{ position: 'relative' }}>
          <Search size={14} aria-hidden style={{ position: 'absolute', left: 8, top: 7, color: 'var(--muted)' }} />
          <input id="tree-search" ref={searchRef} className="input" style={{ paddingLeft: 28 }} placeholder="Filter…" value={ex.filter}
            onChange={(e) => ex.setFilter(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Escape') ex.setFilter(''); if (e.key === 'ArrowDown') { e.preventDefault(); focusRef.current?.focus() } }} />
        </div>
      </div>
      {pinned.length > 0 && !ex.filter && (
        <div className="pinned" role="group" aria-label="Pinned tables">
          <div className="pinned-head" aria-hidden>Pinned</div>
          {pinned.map((p) => {
            const c = items.find((x) => x.id === p.connectionId)
            const node = objectNode(p.connectionId as ConnectionId, p.ref)
            return (
              <button key={node.key} className="pinned-row" onClick={() => openObject(p.connectionId as ConnectionId, p.ref, true)} onContextMenu={(e) => { e.preventDefault(); setMenu({ x: e.clientX, y: e.clientY, node }) }}>
                <NodeIcon node={node} open={false} /><span>{p.ref.name}</span>{c && <span className="muted">{c.name}</span>}
              </button>
            )
          })}
        </div>
      )}
      <div ref={treeRef} className="tree" onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
        onDragOver={(e) => e.preventDefault()} onDrop={(e) => { if (e.target === e.currentTarget) onDrop(null, e) }}>
        {/* The `tree` role needs tree items inside it: only when there are rows (an empty or error state is not a tree). */}
        <div ref={focusRef} className="tree-focus" role={asTree ? 'tree' : undefined} aria-labelledby={asTree ? 'explorer-title' : undefined} tabIndex={asTree ? 0 : undefined} onKeyDown={onKeyDown}
          aria-activedescendant={asTree && focusKey ? `tn-${focusKey}` : undefined}>
          {body}
        </div>
        {ex.filter.trim().length >= 2 && <ServerMatches text={ex.filter.trim()} />}
      </div>
      {menu && <ContextMenu key={menu.sub ?? 'main'} x={menu.x} y={menu.y} label={`${menu.node.label} actions`} items={itemsFor(menu)} onClose={closeMenu} />}
    </>
  )
}
