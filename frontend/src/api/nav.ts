// The navigation side of the contract (_design_docs/09-e2e-adapter-contract.md): catalogs and object lists,
// table detail, DDL text, search, connection groups, saved queries, history filters, shortcuts and editor
// settings. It sits next to core.ts so the larger mapper stays small; core.ts mounts it as `api.nav`.
import type { ConnectionId, ObjectKind, ObjectRef, SessionId } from './types'

export type CallFn = (method: string, request: object) => Promise<unknown>

export type SchemaItem = { readonly name: string; readonly system: boolean }

export type IndexInfo = { readonly name: string; readonly columns: readonly string[]; readonly unique: boolean; readonly primary: boolean; readonly method?: string; readonly where?: string; readonly include: readonly string[]; readonly visible?: boolean }
export type ForeignKeyInfo = {
  readonly name: string; readonly columns: readonly string[]; readonly refSchema: string; readonly refTable: string; readonly refColumns: readonly string[]
  readonly onUpdate?: string; readonly onDelete?: string; readonly deferrable: boolean; readonly initiallyDeferred: boolean
}
export type DetailColumn = {
  readonly position: number; readonly name: string; readonly typeName: string; readonly nullable: boolean; readonly default?: string; readonly comment?: string
  readonly autoIncrement?: boolean; readonly identity?: 'always' | 'by default'; readonly generated?: { readonly expression: string; readonly stored: boolean }
}
export type TableStats = { readonly rowEstimate?: number; readonly dataBytes?: number; readonly indexBytes?: number; readonly created?: string; readonly updated?: string }
export type TableInfo = {
  readonly ref: ObjectRef
  readonly columns: readonly DetailColumn[]
  readonly primaryKey: readonly string[]
  readonly indexes: readonly IndexInfo[]
  readonly foreignKeys: readonly ForeignKeyInfo[]
  readonly uniques: readonly { readonly name: string; readonly columns: readonly string[] }[]
  readonly checks: readonly { readonly name: string; readonly expression: string }[]
  readonly comment?: string; readonly owner?: string; readonly engine?: string; readonly charset?: string; readonly collation?: string
  readonly stats?: TableStats
}

export type DdlText = { readonly ref: ObjectRef; readonly sql: string; readonly source: 'server' | 'catalog' }
export type SearchMatch = ObjectRef & { readonly column?: string }
export type SearchResult = { readonly matches: readonly SearchMatch[]; readonly truncated: boolean }
export type SearchRequest = { readonly catalog?: string; readonly schema?: string; readonly text: string; readonly kinds?: readonly ObjectKind[]; readonly columns?: boolean; readonly limit?: number }
export type ListRequest = { readonly catalog?: string; readonly schema?: string; readonly kind: ObjectKind; readonly search?: string }

export type GroupView = { readonly id: string; readonly name: string; readonly color: string; readonly collapsed: boolean; readonly position: number; readonly connections: number }
export type GroupInput = { readonly id?: string; readonly name: string; readonly color?: string; readonly collapsed?: boolean }

export type SavedQuery = { readonly id: string; readonly connectionId?: string; readonly connectionName?: string; readonly folder?: string; readonly name: string; readonly sql: string; readonly createdAt: string; readonly updatedAt: string }
export type SavedScope = 'all' | 'connection' | 'global' | 'available'
export type SaveQueryInput = { readonly id?: string; readonly connectionId?: string; readonly folder?: string; readonly name: string; readonly sql: string; readonly overwrite?: boolean }

export type HistoryStatus = 'ok' | 'failed' | 'cancelled' | 'blocked'
export type HistoryKind = 'query' | 'admin' | 'task' | 'agent'
export type HistoryRow = {
  readonly id: string; readonly at: string; readonly connectionId: string; readonly connectionName: string; readonly catalog?: string; readonly schema?: string
  readonly kind: HistoryKind; readonly sql: string; readonly status: HistoryStatus; readonly durationMs: number; readonly rows?: number
  readonly errorCode?: string; readonly errorMessage?: string; readonly caller: string
}
export type HistoryFilter = { readonly connectionId?: string; readonly search?: string; readonly status?: HistoryStatus; readonly kind?: HistoryKind; readonly since?: string; readonly until?: string; readonly cursor?: string; readonly limit?: number }
export type HistoryPage = { readonly items: readonly HistoryRow[]; readonly nextCursor?: string }

export type ShortcutEntry = { readonly id: string; readonly title: string; readonly scope: 'global' | 'workspace' | 'editor' | 'results'; readonly default: string; readonly binding: string; readonly custom: boolean }
export type SettingEntry = {
  readonly key: string; readonly kind: 'int' | 'float' | 'bool' | 'enum' | 'text' | 'duration' | 'shortcut'; readonly default: string; readonly value: string
  readonly source: 'default' | 'stored'; readonly group?: string; readonly title?: string; readonly description: string; readonly choices?: readonly string[]
}
export type SetShortcutResult = { readonly shortcut: ShortcutEntry; readonly unbound: readonly string[] }

export type AppInfo = { readonly version: string; readonly commit: string; readonly contractVersion: string; readonly os: string; readonly arch: string; readonly dataDir: string }

export type NavApi = {
  readonly listCatalogs: (s: SessionId) => Promise<readonly string[]>
  /** Schemas of the session's own database, with the system flag. */
  readonly listSchemaItems: (s: SessionId) => Promise<readonly SchemaItem[]>
  readonly listCatalogSchemas: (s: SessionId, catalog: string) => Promise<readonly SchemaItem[]>
  readonly listObjectsIn: (s: SessionId, req: ListRequest) => Promise<readonly ObjectRef[]>
  readonly getTableInfo: (s: SessionId, ref: ObjectRef) => Promise<TableInfo>
  readonly getDdl: (s: SessionId, ref: ObjectRef) => Promise<DdlText>
  readonly searchObjects: (s: SessionId, req: SearchRequest) => Promise<SearchResult>
  readonly listGroups: () => Promise<readonly GroupView[]>
  readonly saveGroup: (g: GroupInput) => Promise<GroupView>
  readonly deleteGroup: (id: string) => Promise<void>
  readonly setGroupCollapsed: (id: string, collapsed: boolean) => Promise<GroupView>
  /** `ids` are all connections or all groups; `beforeId` empty puts them last; `groupId` empty means no group. */
  readonly moveItems: (req: { ids: readonly string[]; groupId?: string; beforeId?: string }) => Promise<void>
  readonly setConnectionColor: (id: ConnectionId, color: string) => Promise<void>
  readonly duplicateConnection: (id: ConnectionId, name?: string) => Promise<{ readonly id: ConnectionId; readonly name: string }>
  readonly listSavedQueries: (req: { connectionId?: string; scope?: SavedScope }) => Promise<readonly SavedQuery[]>
  readonly saveQuery: (q: SaveQueryInput) => Promise<SavedQuery>
  readonly renameSavedQuery: (id: string, name: string) => Promise<SavedQuery>
  readonly moveSavedQuery: (id: string, folder: string) => Promise<SavedQuery>
  readonly deleteSavedQuery: (id: string) => Promise<void>
  readonly searchHistory: (f: HistoryFilter) => Promise<HistoryPage>
  readonly listShortcuts: () => Promise<readonly ShortcutEntry[]>
  readonly setShortcut: (id: string, binding: string, force?: boolean) => Promise<SetShortcutResult>
  readonly resetShortcuts: (id?: string) => Promise<readonly ShortcutEntry[]>
  readonly listEditorSettings: () => Promise<readonly SettingEntry[]>
  readonly setEditorSetting: (key: string, value: string) => Promise<readonly SettingEntry[]>
  readonly resetEditorSettings: (key?: string) => Promise<readonly SettingEntry[]>
  readonly pageSizeOptions: () => Promise<readonly number[]>
  readonly getAppInfo: () => Promise<AppInfo>
}

const items = <T>(r: unknown): readonly T[] => (r as { items: readonly T[] }).items

/** Requests drop empty strings and undefined: the core rejects nothing it does not know, but an empty `catalog` means "the session's own". */
const clean = <T extends object>(o: T): object => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== ''))

export function createNavApi(call: CallFn): NavApi {
  const refOf = (r: ObjectRef) => clean(r)
  return {
    listCatalogs: async (s) => items<{ name: string }>(await call('SchemaService.ListCatalogs', { sessionId: s })).map((x) => x.name),
    listSchemaItems: async (s) => items<{ name: string; system?: boolean }>(await call('SchemaService.ListSchemas', { sessionId: s })).map((x) => ({ name: x.name, system: Boolean(x.system) })),
    listCatalogSchemas: async (s, catalog) => items<{ name: string; system?: boolean }>(await call('SchemaService.ListCatalogSchemas', { sessionId: s, catalog })).map((x) => ({ name: x.name, system: Boolean(x.system) })),
    listObjectsIn: async (s, req) => items<ObjectRef>(await call('SchemaService.ListObjects', { sessionId: s, ...clean(req) })),
    getTableInfo: async (s, ref) => {
      const t = (await call('SchemaService.GetTable', { sessionId: s, ref: refOf(ref) })) as Partial<TableInfo> & { ref: ObjectRef; columns: TableInfo['columns'] }
      // Go leaves empty lists out of the JSON: fill every list the screens read.
      return {
        ...t, primaryKey: t.primaryKey ?? [], uniques: (t.uniques ?? []).map((u) => ({ ...u, columns: u.columns ?? [] })), checks: t.checks ?? [],
        indexes: (t.indexes ?? []).map((x) => ({ ...x, columns: x.columns ?? [], include: x.include ?? [] })),
        foreignKeys: (t.foreignKeys ?? []).map((f) => ({ ...f, columns: f.columns ?? [], refColumns: f.refColumns ?? [] })),
      }
    },
    getDdl: async (s, ref) => (await call('SchemaService.GetDDL', { sessionId: s, ref: refOf(ref) })) as DdlText,
    searchObjects: async (s, req) => {
      const r = (await call('SchemaService.SearchObjects', { sessionId: s, ...clean(req) })) as { matches?: SearchMatch[]; truncated?: boolean }
      return { matches: r.matches ?? [], truncated: Boolean(r.truncated) }
    },
    listGroups: async () => items<GroupView>(await call('ConnectionService.ListGroups', {})),
    saveGroup: async (g) => (await call('ConnectionService.SaveGroup', clean(g))) as GroupView,
    deleteGroup: async (id) => { await call('ConnectionService.DeleteGroup', { id }) },
    setGroupCollapsed: async (id, collapsed) => (await call('ConnectionService.SetGroupCollapsed', { id, collapsed })) as GroupView,
    moveItems: async (req) => { await call('ConnectionService.MoveItems', { ids: req.ids, ...clean({ groupId: req.groupId, beforeId: req.beforeId }) }) },
    setConnectionColor: async (id, color) => { await call('ConnectionService.SetConnectionColor', { id, color }) },
    duplicateConnection: async (id, name) => {
      const r = (await call('ConnectionService.DuplicateConnection', { id, ...(name ? { name } : {}) })) as { id: string; name: string }
      return { id: r.id as ConnectionId, name: r.name }
    },
    listSavedQueries: async (req) => items<SavedQuery>(await call('QueryService.ListSavedQueries', clean(req))),
    saveQuery: async (q) => (await call('QueryService.SaveQuery', clean(q))) as SavedQuery,
    renameSavedQuery: async (id, name) => (await call('QueryService.RenameSavedQuery', { id, name })) as SavedQuery,
    moveSavedQuery: async (id, folder) => (await call('QueryService.MoveSavedQuery', { id, folder })) as SavedQuery,
    deleteSavedQuery: async (id) => { await call('QueryService.DeleteQuery', { id }) },
    searchHistory: async (f) => {
      const r = (await call('QueryService.ListHistory', clean({ limit: 50, ...f }))) as { items?: HistoryRow[]; nextCursor?: string }
      return { items: r.items ?? [], nextCursor: r.nextCursor }
    },
    listShortcuts: async () => items<ShortcutEntry>(await call('SettingsService.ListShortcuts', {})),
    setShortcut: async (id, binding, force) => {
      const r = (await call('SettingsService.SetShortcut', { id, binding, ...(force ? { force: true } : {}) })) as { shortcut: ShortcutEntry; unbound?: string[] }
      return { shortcut: r.shortcut, unbound: r.unbound ?? [] }
    },
    resetShortcuts: async (id) => items<ShortcutEntry>(await call('SettingsService.ResetShortcuts', id ? { id } : {})),
    listEditorSettings: async () => items<SettingEntry>(await call('SettingsService.ListEditorSettings', {})),
    setEditorSetting: async (key, value) => items<SettingEntry>(await call('SettingsService.SetEditorSetting', { key, value })),
    resetEditorSettings: async (key) => items<SettingEntry>(await call('SettingsService.ResetEditorSettings', key ? { key } : {})),
    pageSizeOptions: async () => ((await call('SettingsService.Get', {})) as { pageSizeOptions?: number[] }).pageSizeOptions ?? [50, 100, 200, 500, 1000, 2000, 5000],
    getAppInfo: async () => (await call('SystemService.GetAppInfo', {})) as AppInfo,
  }
}
