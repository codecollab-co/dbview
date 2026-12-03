// What the tree's menu items and double clicks do. The pure menu lists are in nodeMenu.ts; the node types in treeModel.ts.
import { mcpConfigText } from '../../api/ext'
import { ErrorCode, errorMessage, isCoreError, type ConnectionId, type ObjectRef } from '../../api/types'
import { data, ddl, exportResult, useRegistry, type NodeContext, type NodeKind, type PlanSpec } from '../../app/registry'
import { qualifiedName } from '../../lib/names'
import { selectAllSql } from '../../lib/sql'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import { useExplorer } from '../../state/explorer'
import { useGroups } from '../../state/groups'
import { resetMetadata } from '../../state/metadata'
import { isPinned, useNavPrefs } from '../../state/navPrefs'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { menuFor, openActionFor, type MenuAction, type MenuEntry, type MenuInput } from './nodeMenu'
import { clearComments } from './tableComments'
import { connectionNode, isRelation, reachesOtherDatabase, type TreeNode } from './treeModel'

const conn = (id: ConnectionId) => useConnections.getState().items.find((c) => c.id === id)
const toast = (text: string, tone: 'info' | 'danger' = 'info') => useUi.getState().toast(text, tone)

/** The registry's view of a node (for actions other features add), or null for rows that have no actions of their own. */
export function nodeContext(node: TreeNode): NodeContext | null {
  const session = (id: ConnectionId) => useConnections.getState().sessions[id]?.sessionId ?? null
  switch (node.kind) {
    case 'group': return null
    case 'connection': return { kind: 'connection', connectionId: node.conn.id, sessionId: session(node.conn.id) }
    case 'database': return { kind: 'database', connectionId: node.connectionId, sessionId: session(node.connectionId), catalog: node.catalog }
    case 'schema': return { kind: 'schema', connectionId: node.connectionId, sessionId: session(node.connectionId), ...(node.catalog ? { catalog: node.catalog } : {}), schema: node.schema }
    case 'folder': return { kind: 'folder', connectionId: node.connectionId, sessionId: session(node.connectionId), ...(node.catalog ? { catalog: node.catalog } : {}), schema: node.schema }
    case 'object': return { kind: node.ref.kind, connectionId: node.connectionId, sessionId: session(node.connectionId), ...(node.ref.catalog ? { catalog: node.ref.catalog } : {}), schema: node.ref.schema, ref: node.ref }
    default: return null
  }
}

/** A console or SELECT can reach this node's database: always on the connection's own, and on MySQL and MariaDB on any (names are qualified with the database). */
export function reachable(connectionId: ConnectionId, catalog: string | undefined): boolean {
  const c = conn(connectionId)
  if (!c || !catalog || c.database === '' || catalog === c.database) return true
  return reachesOtherDatabase(c.typeId)
}

const catalogOf = (n: TreeNode): string | undefined => (n.kind === 'database' ? n.catalog : n.kind === 'schema' || n.kind === 'folder' ? n.catalog : n.kind === 'object' ? n.ref.catalog : undefined)
const connectionIdOf = (n: TreeNode): ConnectionId | null => (n.kind === 'connection' ? n.conn.id : n.kind === 'database' || n.kind === 'schema' || n.kind === 'folder' || n.kind === 'object' ? n.connectionId : null)

export function menuInput(node: TreeNode, expanded: boolean): MenuInput | null {
  const id = connectionIdOf(node)
  const c = id ? conn(id) : undefined
  const base = { open: id ? useConnections.getState().sessions[id] !== undefined : false, readOnly: c?.mode === 'read-only', reachable: id ? reachable(id, catalogOf(node)) : true, expanded, pinned: node.kind === 'object' && id ? isPinned(useNavPrefs.getState().pinned, { connectionId: id, ref: node.ref }) : false }
  switch (node.kind) {
    case 'group': return { ...base, kind: 'group' }
    case 'connection': return { ...base, kind: 'connection' }
    case 'database': return { ...base, kind: 'database' }
    case 'schema': return { ...base, kind: 'schema' }
    case 'folder': return { ...base, kind: 'folder', objKind: node.objKind }
    case 'object': return { ...base, kind: node.ref.kind }
    default: return null
  }
}

/** The menu of a node: the built-in entries, then what other features registered for its kind. */
export function menuEntries(node: TreeNode, expanded: boolean): { readonly entries: readonly MenuEntry[]; readonly extra: readonly { readonly label: string; readonly danger: boolean; readonly run: () => void }[] } {
  const input = menuInput(node, expanded)
  if (!input) return { entries: [], extra: [] }
  const ctx = nodeContext(node)
  const kind: NodeKind = input.kind
  const extra = ctx ? useRegistry.getState().nodeActions.filter((a) => a.kinds.includes(kind) && (a.when?.(ctx) ?? true)).sort((a, b) => a.order - b.order).map((a) => ({ label: a.label, danger: a.danger ?? false, run: () => a.run(ctx) })) : []
  const entries = menuFor(input)
  // "Show columns" keeps its old place for tables and views: it expands the node.
  return { entries: node.kind === 'object' && (node.ref.kind === 'table' || node.ref.kind === 'view' || node.ref.kind === 'materialized_view') ? withShowColumns(entries) : entries, extra }
}

const withShowColumns = (entries: readonly MenuEntry[]): readonly MenuEntry[] => {
  const i = entries.findIndex((e) => e.kind === 'item' && e.action === 'properties')
  return i < 0 ? entries : [...entries.slice(0, i), { kind: 'item', action: 'show-columns' as MenuAction, label: 'Show columns' }, ...entries.slice(i)]
}

const refParams = (r: ObjectRef): Record<string, string> => ({ schema: r.schema, name: r.name, kind: r.kind, ...(r.catalog ? { catalog: r.catalog } : {}), ...(r.table ? { table: r.table } : {}), ...(r.args ? { args: r.args } : {}) })
export const refFromParams = (p: Readonly<Record<string, string>>): ObjectRef => ({
  schema: p['schema'] ?? '', name: p['name'] ?? '', kind: (p['kind'] ?? 'table') as ObjectRef['kind'],
  ...(p['catalog'] ? { catalog: p['catalog'] } : {}), ...(p['table'] ? { table: p['table'] } : {}), ...(p['args'] ? { args: p['args'] } : {}),
})

export function openDdl(connectionId: ConnectionId, ref: ObjectRef): void {
  useWorkspace.getState().openView({ view: 'ddl', title: `${ref.name} · DDL`, connectionId, params: refParams(ref) })
}
export function openDetail(connectionId: ConnectionId, ref: ObjectRef): void {
  useWorkspace.getState().openView({ view: 'table-detail', title: `${ref.name} · info`, connectionId, params: refParams(ref) })
}

/** Double click and Enter: relations open their rows, everything else shows its DDL. */
export function openObject(connectionId: ConnectionId, ref: ObjectRef, sticky: boolean): void {
  if (openActionFor(ref.kind) === 'ddl') { openDdl(connectionId, ref); return }
  if (!reachable(connectionId, ref.catalog)) { openDetail(connectionId, ref); return } // PostgreSQL cannot read another database through this connection
  useWorkspace.getState().openTable(connectionId, ref, sticky)
  useNavPrefs.getState().addRecent({ kind: 'table', connectionId, ref })
}

/** "Copy MCP config": the snippet for Claude Code and Codex that points at the MCP endpoint the app is running. */
export async function copyMcpConfig(): Promise<void> {
  const ext = getApi().ext
  if (!ext) { toast('This adapter cannot say where the MCP endpoint is.', 'danger'); return }
  try {
    const mcp = await ext.mcpEndpoint()
    if (!mcp.running || !mcp.url) { toast('The MCP endpoint is not running, so there is nothing to point a tool at.', 'danger'); return }
    await navigator.clipboard.writeText(mcpConfigText(mcp.url))
    toast('Copied the MCP config for Claude Code and Codex')
  } catch (e) { toast(`Could not read the MCP endpoint: ${errorMessage(e)}`, 'danger') }
}

export function refreshAll(): void {
  const ex = useExplorer.getState()
  for (const c of useConnections.getState().items) {
    const node = connectionNode(c)
    if (ex.children[node.key] !== undefined) void ex.reload(node)
  }
}

const planFor = (n: Extract<TreeNode, { kind: 'object' }>, over: Partial<PlanSpec> & Pick<PlanSpec, 'action'>): void =>
  ddl.openPlan({ connectionId: n.connectionId, spec: { ...(n.ref.catalog ? { database: n.ref.catalog } : {}), schema: n.ref.schema, name: n.ref.name, ...over } })

/** Runs a menu action that needs no menu of its own. Group and colour actions are in the component (they open sub-menus). */
export function perform(action: MenuAction | 'show-columns', node: TreeNode): void {
  const ex = useExplorer.getState()
  const ws = useWorkspace.getState()
  const ui = useUi.getState()
  const id = connectionIdOf(node)
  const c = id ? conn(id) : undefined
  const catalog = catalogOf(node)
  const typeId = c?.typeId ?? ''
  switch (action) {
    case 'open': ex.toggle(node); return
    case 'show-columns': ex.toggle(node, true); return
    case 'refresh': { if (node.kind === 'connection') resetMetadata(node.conn.id); if (id) clearComments(id); void ex.reload(node); return }
    case 'open-data': if (node.kind === 'object' && id) openObject(id, node.ref, true); return
    case 'properties': if (node.kind === 'object' && id) openDetail(id, node.ref); return
    case 'ddl': if (node.kind === 'object' && id) openDdl(id, node.ref); return
    case 'new-console': if (id) ws.newConsole(id); return
    case 'select-console': if (node.kind === 'object' && id) ws.newConsole(id, selectAllSql(typeId, node.ref, 100)); return
    case 'pin': case 'unpin': if (node.kind === 'object' && id) useNavPrefs.getState().togglePin({ connectionId: id, ref: node.ref }); return
    case 'export-sql': if (node.kind === 'object' && id) exportResult({ connectionId: id, ...(node.ref.catalog ? { catalog: node.ref.catalog } : {}), schema: node.ref.schema, sql: selectAllSql(typeId, node.ref), table: node.ref, format: 'sql' }); return
    case 'open-list': if (node.kind === 'folder') ws.openView({ view: 'object-list', title: `${node.schema || node.catalog || ''} · ${node.label}`.replace(/^ · /, ''), connectionId: node.connectionId, params: { kind: node.objKind, schema: node.schema, ...(node.catalog ? { catalog: node.catalog } : {}) } }); return
    case 'copy-mcp': void copyMcpConfig(); return
    case 'generate-data': if (node.kind === 'object' && id) data.openGenerate(node.ref, id); return
    case 'copy-name': { const text = node.kind === 'object' ? node.ref.name : node.label; void navigator.clipboard.writeText(text).then(() => toast(`Copied ${text}`), () => toast('Could not copy', 'danger')); return }
    case 'copy-qualified': if (node.kind === 'object') { const q = qualifiedName(typeId, node.ref); void navigator.clipboard.writeText(q).then(() => toast(`Copied ${q}`), () => toast('Could not copy', 'danger')) } return
    case 'edit-connection': if (node.kind === 'connection') ui.openDialog({ kind: 'connection', editId: node.conn.id }); return
    case 'duplicate': if (node.kind === 'connection') void duplicate(node.conn.id); return
    case 'close-connection': if (node.kind === 'connection') { const n = node.conn; void useConnections.getState().close(n.id).then(() => { ex.forget(n.id); toast(`Closed ${n.name}`) }, (e: unknown) => toast(errorMessage(e), 'danger')) } return
    case 'delete-connection': if (node.kind === 'connection') {
      const n = node.conn
      ui.openDialog({ kind: 'confirm', title: `Delete ${n.name}?`, body: 'The connection and its saved password are removed. Your database is not touched.', action: `Delete ${n.name}`, onConfirm: () => { void useConnections.getState().remove(n.id).then(() => { ex.forget(n.id); void useGroups.getState().load(); toast(`Deleted ${n.name}`) }, (e: unknown) => toast(errorMessage(e), 'danger')) } })
    } return
    case 'watermark': if (node.kind === 'connection') {
      const n = node.conn
      ui.openDialog({ kind: 'prompt', title: `Watermark for ${n.name}`, label: 'Text shown faintly behind every tab of this connection', initial: useNavPrefs.getState().watermarks[n.id] ?? '', action: 'Save', optional: true, hint: 'For example PRODUCTION or CUSTOMER DATA. Empty removes it.', onSubmit: (v) => { useNavPrefs.getState().setWatermark(n.id, v); return null } })
    } return
    case 'new-connection-here': if (node.kind === 'group') ui.openDialog({ kind: 'connection', editId: null, groupId: node.group.id }); return
    case 'add-connection-for-db': if (node.kind === 'database') ui.openDialog({ kind: 'connection', editId: null, copyOf: node.connectionId, database: node.catalog }); return
    case 'rename-group': if (node.kind === 'group') {
      const g = node.group
      ui.openDialog({ kind: 'prompt', title: 'Rename group', label: 'Group name', initial: g.name, action: 'Rename', onSubmit: async (v) => ((await useGroups.getState().save({ id: g.id, name: v })) ? null : 'Could not rename the group.') })
    } return
    case 'delete-group': if (node.kind === 'group') {
      const g = node.group
      ui.openDialog({ kind: 'confirm', title: `Delete group ${g.name}?`, body: `Its ${g.connections} connection${g.connections === 1 ? '' : 's'} stay and move out of the group.`, action: 'Delete group', onConfirm: () => { void useGroups.getState().remove(g.id) } })
    } return
    case 'design': if (node.kind === 'object' && id) ddl.openDesigner({ connectionId: id, ...(node.ref.catalog ? { catalog: node.ref.catalog } : {}), schema: node.ref.schema, name: node.ref.name }); return
    case 'create-table': if (id && (node.kind === 'schema' || node.kind === 'folder')) ddl.openDesigner({ connectionId: id, ...(catalog ? { catalog } : {}), schema: node.schema }); return
    case 'rename': if (node.kind === 'object') {
      const n = node
      ui.openDialog({ kind: 'prompt', title: `Rename ${n.ref.name}`, label: 'New name', initial: n.ref.name, action: 'Review the change', onSubmit: (v) => { planFor(n, { action: 'rename_table', newName: v }); return null } })
    } return
    case 'copy-table': if (node.kind === 'object') {
      const n = node
      ui.openDialog({ kind: 'prompt', title: `Copy ${n.ref.name}`, label: 'Name of the copy', initial: `${n.ref.name}_copy`, action: 'Review the change', flag: { label: 'Copy the rows too', initial: false }, onSubmit: (v, withData) => { planFor(n, { action: 'copy_table', newName: v, withData }); return null } })
    } return
    case 'truncate': if (node.kind === 'object') planFor(node, { action: 'truncate_table' }); return
    case 'drop': if (node.kind === 'object') {
      const k = node.ref.kind
      if (k === 'table') planFor(node, { action: 'drop_table' })
      else if (k === 'view') planFor(node, { action: 'drop_view' })
      else if (k === 'function' || k === 'procedure' || k === 'trigger') planFor(node, { action: 'drop_routine', routine: k, ...(node.ref.table ? { onTable: node.ref.table } : {}), ...(node.ref.args ? { arguments: node.ref.args } : {}) })
    } return
    case 'create-schema': if (id && node.kind === 'database') {
      const n = node
      ui.openDialog({ kind: 'prompt', title: `Create schema in ${n.catalog}`, label: 'Schema name', initial: '', action: 'Review the change', onSubmit: (v) => { ddl.openPlan({ connectionId: n.connectionId, spec: { action: 'create_schema', database: n.catalog, name: v } }); return null } })
    } return
    case 'drop-schema': if (id && node.kind === 'schema') ddl.openPlan({ connectionId: id, spec: { action: 'drop_schema', ...(node.catalog ? { database: node.catalog } : {}), name: node.schema } }); return
    case 'drop-database': if (id && node.kind === 'database') ddl.openPlan({ connectionId: id, spec: { action: 'drop_database', name: node.catalog } }); return
    case 'colour': case 'move-to-group': case 'new-group': return
  }
}

/** Duplicates through the core (the saved password and tunnel password are copied), then opens the copy so it can be renamed. */
async function duplicate(id: ConnectionId): Promise<void> {
  try {
    const copy = await getApi().nav.duplicateConnection(id)
    await useConnections.getState().load()
    const wm = useNavPrefs.getState().watermarks[id]
    if (wm) useNavPrefs.getState().setWatermark(copy.id, wm)
    useUi.getState().toast(`Created ${copy.name}`)
    useUi.getState().openDialog({ kind: 'connection', editId: copy.id })
  } catch (e) {
    useUi.getState().toast(isCoreError(e) && e.code === ErrorCode.Conflict ? `${e.message}` : errorMessage(e), 'danger')
  }
}

export { isRelation }
