// Table and column names for completion. Cached per connection; loaded through the metadata session.
import type { ColumnHint, ForeignKeyHint } from '../features/editor/completion'
import { getApi } from './api'
import { useConnections } from './connections'
import type { ConnectionId } from '../api/types'

const tables = new Map<ConnectionId, readonly string[]>()
const columns = new Map<string, readonly ColumnHint[]>()
const loading = new Map<ConnectionId, Promise<void>>()
const fks = new Map<string, readonly ForeignKeyHint[]>()

export const cachedTables = (id: ConnectionId | null): readonly string[] => (id ? (tables.get(id) ?? []) : [])

/** Opens the connection if needed and loads its table names once. Failures leave completion empty (the explorer shows the error). */
export function prefetchTables(id: ConnectionId): Promise<void> {
  let p = loading.get(id)
  if (!p) {
    p = (async () => {
      const s = await useConnections.getState().open(id)
      if (!s) return
      const api = getApi()
      const out: string[] = []
      for (const schema of await api.listSchemas(s.sessionId)) out.push(...(await api.listObjects(s.sessionId, schema, 'table')).map((r) => r.name))
      tables.set(id, out)
    })().catch(() => { loading.delete(id) })
    loading.set(id, p)
  }
  return p
}

export async function columnsOf(id: ConnectionId | null, table: string): Promise<readonly ColumnHint[]> {
  if (!id) return []
  const key = `${id}:${table}`
  const hit = columns.get(key)
  if (hit) return hit
  const s = useConnections.getState().sessions[id]
  if (!s) return []
  const t = await getApi().getTable(s.sessionId, { schema: s.schema, name: table, kind: 'table' }).catch(() => null)
  const cols = (t?.columns ?? []).map((c) => ({ name: c.name, type: c.typeName }))
  if (t) columns.set(key, cols)
  return cols
}
/** Foreign keys of a table, for the join suggestions. A core without them (or a failure) gives none: completion still works. */
export async function foreignKeysOf(id: ConnectionId | null, table: string): Promise<readonly ForeignKeyHint[]> {
  if (!id) return []
  const key = `${id}:${table}`
  const hit = fks.get(key)
  if (hit) return hit
  const s = useConnections.getState().sessions[id]
  if (!s) return []
  try {
    const meta = await getApi().work.tableMeta(s.sessionId, { schema: s.schema, name: table })
    const list = meta.foreignKeys.map((f) => ({ columns: f.columns, refTable: f.refTable, refColumns: f.refColumns }))
    fks.set(key, list)
    return list
  } catch { return [] }
}
export const resetMetadata = (id: ConnectionId): void => { tables.delete(id); loading.delete(id); for (const k of [...columns.keys(), ...fks.keys()]) if (k.startsWith(`${id}:`)) { columns.delete(k); fks.delete(k) } }
