import { create } from 'zustand'
import { errorMessage, isCoreError, ErrorCode, type ConnectionId, type ConnectionSummary, type ObjectKind } from '../api/types'
import { connectionNode, databaseNode, descendantKeys, folderNode, isSystemDatabase, kindsFor, nodeKey, objectNode, schemaNode, type Children, type TreeNode } from '../features/explorer/treeModel'
import { getApi } from './api'
import { useConnections } from './connections'

type ExplorerState = {
  readonly expanded: ReadonlySet<string>
  readonly children: Readonly<Record<string, Children>>
  readonly selected: string | null
  readonly filter: string
  readonly toggle: (node: TreeNode, force?: boolean) => void
  /** Drops what is loaded below `node` and reads it again; whatever was open below stays open. */
  readonly reload: (node: TreeNode) => Promise<void>
  readonly select: (key: string | null) => void
  readonly setFilter: (f: string) => void
  readonly forget: (connectionId: string) => void
  /** After a restart: opens the connections that were open and the nodes that were expanded below them. */
  readonly restoreExpanded: (keys: readonly string[]) => void
}

export { connectionNode }

export const useExplorer = create<ExplorerState>((set, get) => {
  const inflight = new Map<string, Promise<void>>()
  /** Connections whose own database was opened for the person once; after that the tree keeps what they chose. */
  const autoOpened = new Set<string>()
  const setKids = (key: string, c: Children) => set((s) => ({ children: { ...s.children, [key]: c } }))
  const open = (key: string) => set((s) => (s.expanded.has(key) ? s : { expanded: new Set([...s.expanded, key]) }))
  const sessionOf = (id: ConnectionId) => {
    const s = useConnections.getState().sessions[id]
    if (!s) throw new Error('The connection is closed')
    return s
  }
  const typeOf = (id: ConnectionId) => useConnections.getState().items.find((c) => c.id === id)?.typeId ?? ''

  /** Sets a node's children and loads those of them that were expanded before (a refresh or a restart). */
  function ready(parent: TreeNode, nodes: readonly TreeNode[]): void {
    setKids(parent.key, { state: 'ready', nodes })
    const { expanded, children } = get()
    for (const n of nodes) if (expanded.has(n.key) && children[n.key] === undefined) void load(n)
  }

  async function loadKind(connectionId: ConnectionId, catalog: string | undefined, schema: string, kind: ObjectKind): Promise<TreeNode[]> {
    const refs = await getApi().nav.listObjectsIn(sessionOf(connectionId).sessionId, { catalog, schema, kind })
    return refs.map((r) => objectNode(connectionId, { ...r, schema: r.schema || schema, ...(catalog ? { catalog } : {}) }))
  }
  /** The Tables folder opens by itself the first time a schema is looked at, not again after the person closed it. */
  function openTablesFolder(connectionId: ConnectionId, catalog: string | undefined, schema: string): void {
    const table = folderNode(connectionId, catalog, schema, 'table').key
    const prefix = nodeKey('f', connectionId, catalog, schema) + '|'
    if (get().children[table] !== undefined && ![...get().expanded].some((k) => k.startsWith(prefix))) open(table)
  }

  async function loadNode(node: TreeNode): Promise<void> {
    switch (node.kind) {
      case 'connection': {
        const session = await useConnections.getState().open(node.conn.id, () => { void get().reload(node) })
        if (!session) throw new Error(useConnections.getState().openError[node.conn.id] || 'Could not open the connection')
        const nav = getApi().nav
        // A database without catalogs (SQLite) shows its schemas straight under the connection.
        const catalogs = await nav.listCatalogs(session.sessionId).catch((e: unknown) => { if (isCoreError(e) && e.code === ErrorCode.NotSupported) return []; throw e })
        if (catalogs.length === 0) {
          const schemas = await nav.listSchemaItems(session.sessionId)
          const nodes = schemas.map((s) => schemaNode(node.conn.id, undefined, s.name, s.system))
          ready(node, nodes)
          // One user schema (SQLite's `main`): open it, like the database a server connection points at.
          const user = nodes.filter((n) => n.kind === 'schema' && !n.system)
          const only = user.length === 1 ? user[0] : undefined
          if (only && !autoOpened.has(node.conn.id) && ![...get().expanded].some((k) => k.startsWith(nodeKey('s', node.conn.id) + '|'))) { autoOpened.add(node.conn.id); get().toggle(only, true) }
          return
        }
        const dbs = [...catalogs].sort((a, b) => Number(isSystemDatabase(a)) - Number(isSystemDatabase(b)) || a.localeCompare(b))
        const nodes = dbs.map((c) => databaseNode(node.conn.id, c))
        ready(node, nodes)
        // First look at this server: open the database the connection points at, like opening a file.
        const mine = nodes.find((n) => n.kind === 'database' && n.catalog === node.conn.database)
        const touched = [...get().expanded].some((k) => k.startsWith(nodeKey('d', node.conn.id) + '|'))
        if (mine && !touched && !autoOpened.has(node.conn.id)) { autoOpened.add(node.conn.id); get().toggle(mine, true) }
        return
      }
      case 'database': {
        const nav = getApi().nav
        const schemas = await nav.listCatalogSchemas(sessionOf(node.connectionId).sessionId, node.catalog)
        const first = schemas[0]
        // MySQL and MariaDB have one "schema" per database, named like it: no extra level.
        if (schemas.length === 1 && first?.name === node.catalog) {
          ready(node, await loadFolders(node.connectionId, node.catalog, first.name))
          openTablesFolder(node.connectionId, node.catalog, first.name)
          return
        }
        const nodes = schemas.map((s) => schemaNode(node.connectionId, node.catalog, s.name, s.system))
        ready(node, nodes)
        const user = nodes.filter((n) => n.kind === 'schema' && !n.system)
        const only = user.length === 1 ? user[0] : undefined
        if (only && get().children[only.key] === undefined && ![...get().expanded].some((k) => k.startsWith(nodeKey('s', node.connectionId, node.catalog) + '|'))) get().toggle(only, true)
        return
      }
      case 'schema': {
        ready(node, await loadFolders(node.connectionId, node.catalog, node.schema))
        openTablesFolder(node.connectionId, node.catalog, node.schema)
        return
      }
      case 'folder': {
        ready(node, await loadKind(node.connectionId, node.catalog, node.schema, node.objKind))
        return
      }
      case 'object': {
        const t = await getApi().nav.getTableInfo(sessionOf(node.connectionId).sessionId, node.ref)
        const cols: TreeNode[] = t.columns.map((c) => ({ kind: 'column', key: nodeKey(node.key, 'col', c.name), label: c.name, typeName: c.typeName, primaryKey: t.primaryKey.includes(c.name), comment: c.comment }))
        const sections: TreeNode[] = []
        const secKey = (k: string) => nodeKey(node.key, k)
        if (t.indexes.length > 0) {
          const key = secKey('indexes')
          sections.push({ kind: 'section', key, label: `Indexes (${t.indexes.length})`, section: 'indexes' })
          setKids(key, { state: 'ready', nodes: t.indexes.map((info): TreeNode => ({ kind: 'index', key: nodeKey(key, info.name), label: info.name, info })) })
        }
        if (t.foreignKeys.length > 0) {
          const key = secKey('foreign-keys')
          sections.push({ kind: 'section', key, label: `Foreign keys (${t.foreignKeys.length})`, section: 'foreign-keys' })
          setKids(key, { state: 'ready', nodes: t.foreignKeys.map((info): TreeNode => ({ kind: 'foreign-key', key: nodeKey(key, info.name), label: info.name, info })) })
        }
        ready(node, [...cols, ...sections])
        return
      }
      case 'group': case 'section': case 'column': case 'index': case 'foreign-key': return
    }
  }

  /** Looks for every kind of object a schema can hold at once and keeps the folders that have something in them. */
  async function loadFolders(connectionId: ConnectionId, catalog: string | undefined, schema: string): Promise<TreeNode[]> {
    const kinds = kindsFor(typeOf(connectionId))
    const results = await Promise.allSettled(kinds.map((k) => loadKind(connectionId, catalog, schema, k)))
    const folders: TreeNode[] = []
    let firstError: unknown
    results.forEach((r, i) => {
      const k = kinds[i]
      if (!k) return
      if (r.status === 'rejected') { if (!(isCoreError(r.reason) && r.reason.code === ErrorCode.NotSupported)) firstError ??= r.reason; return }
      if (r.value.length === 0) return
      const f = folderNode(connectionId, catalog, schema, k)
      setKids(f.key, { state: 'ready', nodes: r.value })
      folders.push(f)
    })
    if (folders.length === 0 && firstError !== undefined) throw firstError
    return folders
  }

  function load(node: TreeNode): Promise<void> {
    const running = inflight.get(node.key)
    if (running) return running
    setKids(node.key, { state: 'loading' })
    const p = loadNode(node).catch((e: unknown) => setKids(node.key, { state: 'error', message: errorMessage(e) })).finally(() => inflight.delete(node.key))
    inflight.set(node.key, p)
    return p
  }

  return {
    expanded: new Set(),
    children: {},
    selected: null,
    filter: '',
    toggle: (node, force) => {
      const wantOpen = force ?? !get().expanded.has(node.key)
      set((s) => { const next = new Set(s.expanded); if (wantOpen) next.add(node.key); else next.delete(node.key); return { expanded: next } })
      const kids = get().children[node.key]
      if (wantOpen && (kids === undefined || kids.state === 'error')) void load(node) // opening again retries a failed load
    },
    reload: (node) => {
      const gone = new Set(descendantKeys(node, get().children).filter((k) => k !== node.key))
      set((s) => ({ children: Object.fromEntries(Object.entries(s.children).filter(([k]) => !gone.has(k))) }))
      return load(node)
    },
    select: (selected) => set({ selected }),
    setFilter: (filter) => set({ filter }),
    forget: (connectionId) => set((s) => {
      const mine = (k: string) => k.split('|')[1] === connectionId
      return { children: Object.fromEntries(Object.entries(s.children).filter(([k]) => !mine(k))), expanded: new Set([...s.expanded].filter((k) => !mine(k))) }
    }),
    restoreExpanded: (keys) => {
      set({ expanded: new Set(keys) })
      for (const c of useConnections.getState().items) if (keys.includes(nodeKey('c', c.id))) void load(connectionNode(c))
    },
  }
})

/** With a filter typed, folders of open connections are loaded so their objects can match. */
export async function loadForSearch(roots: readonly TreeNode[]): Promise<void> {
  const st = useExplorer.getState()
  for (const r of roots) {
    if (r.kind === 'connection' && st.children[r.key] === undefined && useConnections.getState().sessions[r.conn.id] !== undefined) await st.reload(r)
  }
}

export type { ConnectionSummary }
