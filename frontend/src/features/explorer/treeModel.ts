import type { ConnectionId, ConnectionSummary, ObjectKind, ObjectRef } from '../../api/types'
import type { ForeignKeyInfo, GroupView, IndexInfo } from '../../api/nav'

export type SectionKind = 'indexes' | 'foreign-keys'

export type TreeNode =
  | { readonly kind: 'group'; readonly key: string; readonly label: string; readonly group: GroupView }
  | { readonly kind: 'connection'; readonly key: string; readonly label: string; readonly conn: ConnectionSummary }
  | { readonly kind: 'database'; readonly key: string; readonly label: string; readonly connectionId: ConnectionId; readonly catalog: string; readonly system: boolean }
  | { readonly kind: 'schema'; readonly key: string; readonly label: string; readonly connectionId: ConnectionId; readonly catalog: string | undefined; readonly schema: string; readonly system: boolean }
  | { readonly kind: 'folder'; readonly key: string; readonly label: string; readonly connectionId: ConnectionId; readonly catalog: string | undefined; readonly schema: string; readonly objKind: ObjectKind }
  | { readonly kind: 'object'; readonly key: string; readonly label: string; readonly connectionId: ConnectionId; readonly ref: ObjectRef }
  | { readonly kind: 'section'; readonly key: string; readonly label: string; readonly section: SectionKind }
  | { readonly kind: 'column'; readonly key: string; readonly label: string; readonly typeName: string; readonly primaryKey: boolean; readonly comment: string | undefined }
  | { readonly kind: 'index'; readonly key: string; readonly label: string; readonly info: IndexInfo }
  | { readonly kind: 'foreign-key'; readonly key: string; readonly label: string; readonly info: ForeignKeyInfo }

export type Children =
  | { readonly state: 'loading' }
  | { readonly state: 'error'; readonly message: string }
  | { readonly state: 'ready'; readonly nodes: readonly TreeNode[] }

export type FlatRow =
  | { readonly kind: 'node'; readonly node: TreeNode; readonly depth: number; readonly expanded: boolean; readonly expandable: boolean; readonly count: number | undefined; /** Set when system databases or schemas are hidden: the count is then "count of total". */ readonly total?: number }
  | { readonly kind: 'status'; readonly key: string; readonly depth: number; readonly tone: 'loading' | 'error' | 'empty'; readonly text: string }

/** Folder order and names in the tree. */
export const FOLDER_ORDER: readonly ObjectKind[] = ['table', 'view', 'materialized_view', 'function', 'procedure', 'trigger', 'sequence', 'type', 'index']
export const FOLDER_LABEL: Readonly<Record<ObjectKind, string>> = {
  table: 'Tables', view: 'Views', materialized_view: 'Materialized views', function: 'Functions', procedure: 'Procedures', trigger: 'Triggers', sequence: 'Sequences', type: 'Types', index: 'Indexes',
}
export const KIND_LABEL: Readonly<Record<ObjectKind, string>> = {
  table: 'table', view: 'view', materialized_view: 'materialized view', function: 'function', procedure: 'procedure', trigger: 'trigger', sequence: 'sequence', type: 'type', index: 'index',
}

const ALL: readonly ObjectKind[] = ['table', 'view', 'materialized_view', 'function', 'procedure', 'trigger', 'sequence', 'type']
const KINDS_BY_TYPE: Readonly<Record<string, readonly ObjectKind[]>> = {
  postgres: ALL,
  mysql: ['table', 'view', 'function', 'procedure', 'trigger'],
  mariadb: ['table', 'view', 'function', 'procedure', 'trigger', 'sequence'],
  sqlite: ['table', 'view', 'trigger'],
  mssql: ['table', 'view', 'function', 'procedure', 'trigger', 'sequence'],
  oracle: ['table', 'view', 'materialized_view', 'function', 'procedure', 'trigger', 'sequence', 'type'],
}
/** The folders to look for under a schema of this database type; a kind the database lacks would only be an empty list. */
export const kindsFor = (typeId: string): readonly ObjectKind[] => KINDS_BY_TYPE[typeId] ?? ['table', 'view']

/** True for kinds that open as data in a grid. */
export const isRelation = (k: ObjectKind): boolean => k === 'table' || k === 'view' || k === 'materialized_view'

const SYSTEM_DATABASES = new Set(['information_schema', 'mysql', 'performance_schema', 'sys', 'template0', 'template1', 'master', 'model', 'msdb', 'tempdb'])
export const isSystemDatabase = (name: string): boolean => SYSTEM_DATABASES.has(name.toLowerCase())

/** Whether a SELECT or a console can reach another database of the same connection: MySQL and MariaDB qualify the table name with it, PostgreSQL cannot. */
export const reachesOtherDatabase = (typeId: string): boolean => typeId === 'mysql' || typeId === 'mariadb'

export const nodeKey = (...parts: readonly (string | undefined)[]): string => parts.map((p) => p ?? '').join('|')

export const groupNode = (g: GroupView): TreeNode => ({ kind: 'group', key: nodeKey('g', g.id), label: g.name, group: g })
export const connectionNode = (conn: ConnectionSummary): TreeNode => ({ kind: 'connection', key: nodeKey('c', conn.id), label: conn.name, conn })
export const databaseNode = (connectionId: ConnectionId, catalog: string): TreeNode => ({ kind: 'database', key: nodeKey('d', connectionId, catalog), label: catalog, connectionId, catalog, system: isSystemDatabase(catalog) })
export const schemaNode = (connectionId: ConnectionId, catalog: string | undefined, schema: string, system: boolean): TreeNode => ({ kind: 'schema', key: nodeKey('s', connectionId, catalog, schema), label: schema, connectionId, catalog, schema, system })
export const folderNode = (connectionId: ConnectionId, catalog: string | undefined, schema: string, objKind: ObjectKind): TreeNode => ({ kind: 'folder', key: nodeKey('f', connectionId, catalog, schema, objKind), label: FOLDER_LABEL[objKind], connectionId, catalog, schema, objKind })
export const objectNode = (connectionId: ConnectionId, ref: ObjectRef): TreeNode => ({ kind: 'object', key: nodeKey('o', connectionId, ref.catalog, ref.schema, ref.kind, ref.table, ref.name, ref.args), label: ref.name, connectionId, ref })

export const isExpandable = (n: TreeNode): boolean => {
  switch (n.kind) {
    case 'column': case 'index': case 'foreign-key': return false
    case 'object': return n.ref.kind === 'table' || n.ref.kind === 'view' || n.ref.kind === 'materialized_view'
    default: return true
  }
}

/**
 * The visible rows of the tree, top to bottom. With a filter typed, a node stays when its name matches or a loaded
 * descendant does (unloaded nodes cannot be searched here; the server search covers them). One output array and no
 * spreading, so 100 000 rows cost one pass and cannot overflow the call stack.
 */
export function flatten(roots: readonly TreeNode[], children: Readonly<Record<string, Children>>, expanded: ReadonlySet<string>, filter: string, showSystem = true): readonly FlatRow[] {
  const q = filter.trim().toLowerCase()
  const out: FlatRow[] = []
  const visit = (n: TreeNode, depth: number): boolean => {
    const kids = children[n.key]
    const open = q ? kids !== undefined : expanded.has(n.key)
    const at = out.length
    const counted = kids?.state === 'ready' && (n.kind === 'folder' || n.kind === 'connection' || (n.kind === 'database' && kids.nodes.some((k) => k.kind === 'schema'))) ? kids.nodes : undefined
    const hidden = counted && !showSystem ? counted.filter((k) => (k.kind === 'database' || k.kind === 'schema') && k.system).length : 0
    out.push({ kind: 'node', node: n, depth, expanded: open, expandable: isExpandable(n), count: counted ? counted.length - hidden : undefined, ...(counted && hidden > 0 ? { total: counted.length } : {}) })
    let any = false
    if (open && kids) {
      if (kids.state === 'loading') { if (!q) out.push({ kind: 'status', key: `${n.key}:st`, depth: depth + 1, tone: 'loading', text: 'Loading…' }) }
      else if (kids.state === 'error') out.push({ kind: 'status', key: `${n.key}:st`, depth: depth + 1, tone: 'error', text: kids.message })
      else if (kids.nodes.length === 0) { if (!q) out.push({ kind: 'status', key: `${n.key}:st`, depth: depth + 1, tone: 'empty', text: n.kind === 'folder' ? `No ${n.label.toLowerCase()}` : n.kind === 'group' ? 'No connections in this group' : 'Nothing here' }) }
      else for (const k of kids.nodes) { if (!showSystem && (k.kind === 'database' || k.kind === 'schema') && k.system) continue; if (visit(k, depth + 1)) any = true }
    }
    if (q && !n.label.toLowerCase().includes(q) && !any) { out.length = at; return false }
    return true
  }
  for (const r of roots) visit(r, 0)
  return out
}

/** Every key below `node` that has loaded children, so a refresh can drop them. */
export function descendantKeys(node: TreeNode, children: Readonly<Record<string, Children>>): readonly string[] {
  const out: string[] = []
  const walk = (n: TreeNode) => {
    const kids = children[n.key]
    if (!kids) return
    out.push(n.key)
    if (kids.state === 'ready') for (const k of kids.nodes) walk(k)
  }
  walk(node)
  return out
}

/** Groups first (their connections inside), then the connections that belong to no group; each in stored order. */
export function treeRoots(groups: readonly GroupView[], conns: readonly ConnectionSummary[]): { readonly roots: readonly TreeNode[]; readonly inGroup: Readonly<Record<string, Children>> } {
  const byGroup = new Map<string, TreeNode[]>()
  const loose: TreeNode[] = []
  const known = new Set(groups.map((g) => g.id))
  for (const c of [...conns].sort((a, b) => a.position - b.position)) {
    if (c.groupId && known.has(c.groupId)) { const l = byGroup.get(c.groupId) ?? []; l.push(connectionNode(c)); byGroup.set(c.groupId, l) } else loose.push(connectionNode(c))
  }
  const sorted = [...groups].sort((a, b) => a.position - b.position)
  const inGroup: Record<string, Children> = {}
  for (const g of sorted) inGroup[nodeKey('g', g.id)] = { state: 'ready', nodes: byGroup.get(g.id) ?? [] }
  return { roots: [...sorted.map(groupNode), ...loose], inGroup }
}
