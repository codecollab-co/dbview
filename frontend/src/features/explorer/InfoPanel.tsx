import { useMemo } from 'react'
import type { ConnectionId, ObjectKind, ObjectRef } from '../../api/types'
import { useExplorer } from '../../state/explorer'
import { DdlSource } from './DdlView'

const KINDS: ReadonlySet<string> = new Set<ObjectKind>(['table', 'view', 'materialized_view', 'function', 'procedure', 'trigger', 'sequence', 'type', 'index'])

/** The object a tree key names (`o|connection|catalog|schema|kind|table|name|args`), or null for any other node. Inverse of `objectNode` in treeModel.ts. */
export function objectFromKey(key: string | null): { readonly connectionId: ConnectionId; readonly ref: ObjectRef } | null {
  if (!key?.startsWith('o|')) return null
  const [, connectionId, catalog, schema, kind, table, name, args] = key.split('|')
  if (!connectionId || !schema || !name || !kind || !KINDS.has(kind)) return null
  return { connectionId: connectionId as ConnectionId, ref: { kind: kind as ObjectKind, schema, name, ...(catalog ? { catalog } : {}), ...(table ? { table } : {}), ...(args ? { args } : {}) } }
}

/** The right dock's Info panel: the definition of the object selected in the explorer. */
export function InfoPanel() {
  const selected = useExplorer((s) => s.selected)
  const target = useMemo(() => objectFromKey(selected), [selected])
  return (
    <div className="info-panel" data-testid="info-panel">
      {target
        ? <><h3 className="info-title">{target.ref.schema}.{target.ref.name}</h3><DdlSource connectionId={target.connectionId} reference={target.ref} /></>
        : <p className="muted pad">Select a table, view or routine in the explorer to see its definition here.</p>}
    </div>
  )
}
