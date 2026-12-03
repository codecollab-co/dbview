// What the tree's context menu offers for each kind of node. Pure: the component turns an action id into a call.
import type { ObjectKind } from '../../api/types'
import type { NodeKind } from '../../app/registry'
import { isRelation, KIND_LABEL } from './treeModel'

export type MenuAction =
  | 'open' | 'open-data' | 'new-console' | 'select-console' | 'refresh' | 'properties' | 'ddl' | 'copy-name' | 'copy-qualified'
  | 'edit-connection' | 'duplicate' | 'close-connection' | 'delete-connection' | 'watermark' | 'new-connection-here'
  | 'rename-group' | 'delete-group' | 'colour' | 'move-to-group' | 'add-connection-for-db'
  | 'pin' | 'unpin' | 'export-sql' | 'generate-data' | 'copy-mcp' | 'open-list'
  | 'design' | 'create-table' | 'rename' | 'copy-table' | 'truncate' | 'drop' | 'create-schema' | 'drop-schema' | 'drop-database' | 'new-group'

export type MenuEntry =
  | { readonly kind: 'item'; readonly action: MenuAction; readonly label: string; readonly danger?: boolean; readonly disabled?: string }
  | { readonly kind: 'separator' }

export type MenuInput = {
  readonly kind: NodeKind
  /** The connection is open (a metadata session exists). */
  readonly open: boolean
  /** The connection's mode is read-only: schema changes are listed but disabled, with the reason. */
  readonly readOnly: boolean
  /** A console or a SELECT can reach this node's database (false for another database on PostgreSQL). */
  readonly reachable: boolean
  readonly expanded: boolean
  readonly objKind?: ObjectKind
  /** The object is pinned to the top of the explorer. */
  readonly pinned?: boolean
}

const sep: MenuEntry = { kind: 'separator' }
const item = (action: MenuAction, label: string, extra: { danger?: boolean; disabled?: string } = {}): MenuEntry => ({ kind: 'item', action, label, ...extra })

const pin = (i: MenuInput): MenuEntry => (i.pinned ? item('unpin', 'Unpin') : item('pin', 'Pin'))

/** Drops separators that would sit at an edge or twice in a row. */
const tidy = (list: readonly MenuEntry[]): readonly MenuEntry[] => {
  const out: MenuEntry[] = []
  for (const e of list) {
    if (e.kind === 'separator' && (out.length === 0 || out[out.length - 1]?.kind === 'separator')) continue
    out.push(e)
  }
  if (out[out.length - 1]?.kind === 'separator') out.pop()
  return out
}

export function menuFor(i: MenuInput): readonly MenuEntry[] {
  const ro = i.readOnly ? 'This connection is read-only. Change its access mode to change the schema.' : undefined
  const away = i.reachable ? undefined : 'PostgreSQL queries one database per connection. Add a connection to this database to query it.'
  switch (i.kind) {
    case 'group': return tidy([
      item('new-connection-here', 'New connection here…'), item('rename-group', 'Rename group…'), item('colour', 'Colour'), sep, item('delete-group', 'Delete group…', { danger: true }),
    ])
    case 'connection': return tidy([
      item('open', i.expanded ? 'Collapse' : 'Open'), item('new-console', 'New console'), item('refresh', 'Refresh'), item('copy-mcp', 'Copy MCP config'),
      ...(i.open ? [item('close-connection', 'Close connection')] : []),
      sep, item('edit-connection', 'Edit connection…'), item('duplicate', 'Duplicate connection…'), item('colour', 'Colour'), item('watermark', 'Watermark text…'), item('move-to-group', 'Move to group'), sep,
      item('copy-name', 'Copy name'), item('delete-connection', 'Delete connection…', { danger: true }),
    ])
    case 'database': return tidy([
      item('new-console', 'New console here', { disabled: away }), item('add-connection-for-db', 'New connection to this database…'), item('refresh', 'Refresh'), item('copy-name', 'Copy name'),
      sep, item('create-schema', 'Create schema…', { disabled: ro }), item('drop-database', 'Drop database…', { danger: true, disabled: ro }),
    ])
    case 'schema': return tidy([
      item('new-console', 'New console here', { disabled: away }), item('refresh', 'Refresh'), item('copy-name', 'Copy name'), item('copy-mcp', 'Copy MCP config'),
      sep, item('create-table', 'Create table…', { disabled: ro }), item('drop-schema', 'Drop schema…', { danger: true, disabled: ro }),
    ])
    case 'folder': return tidy([
      ...(i.objKind === 'table' || i.objKind === 'view' ? [item('open-list', i.objKind === 'table' ? 'Open table list' : 'Open view list'), sep] : []),
      item('new-console', 'New console here', { disabled: away }), item('refresh', 'Refresh'), item('copy-name', 'Copy name'),
      ...(i.objKind === 'table' ? [sep, item('create-table', 'Create table…', { disabled: ro })] : []),
    ])
    case 'table': return tidy([
      item('open-data', 'Open data', { disabled: away }), item('select-console', 'New console with SELECT', { disabled: away }), pin(i),
      sep, item('properties', 'Properties'), item('ddl', 'View DDL'), item('copy-name', 'Copy name'), item('copy-qualified', 'Copy qualified name'), item('refresh', 'Refresh'),
      sep, item('export-sql', 'Export as SQL file', { disabled: away }), item('generate-data', 'Generate test data…', { disabled: ro }), item('copy-mcp', 'Copy MCP config'),
      sep, item('design', 'Design table…', { disabled: ro }), item('rename', 'Rename…', { disabled: ro }), item('copy-table', 'Copy table…', { disabled: ro }),
      item('truncate', 'Truncate…', { danger: true, disabled: ro }), item('drop', 'Drop table…', { danger: true, disabled: ro }),
    ])
    case 'view': return tidy([
      item('open-data', 'Open data', { disabled: away }), item('select-console', 'New console with SELECT', { disabled: away }), pin(i),
      sep, item('properties', 'Properties'), item('ddl', 'View DDL'), item('copy-name', 'Copy name'), item('copy-qualified', 'Copy qualified name'), item('refresh', 'Refresh'),
      sep, item('drop', 'Drop view…', { danger: true, disabled: ro }),
    ])
    case 'materialized_view': return tidy([
      item('open-data', 'Open data', { disabled: away }), item('select-console', 'New console with SELECT', { disabled: away }), pin(i),
      sep, item('properties', 'Properties'), item('ddl', 'View DDL'), item('copy-name', 'Copy name'), item('copy-qualified', 'Copy qualified name'), item('refresh', 'Refresh'),
    ])
    case 'function': case 'procedure': case 'trigger':
      return tidy([item('ddl', 'View DDL'), sep, item('copy-name', 'Copy name'), item('copy-qualified', 'Copy qualified name'), sep, item('drop', `Drop ${KIND_LABEL[i.kind]}…`, { danger: true, disabled: ro })])
    case 'sequence': case 'type': case 'index':
      return tidy([item('ddl', 'View DDL'), sep, item('copy-name', 'Copy name'), item('copy-qualified', 'Copy qualified name')])
  }
}

/** Which node kind a tree object has, for the menu and for registered actions. */
export const nodeKindOfObject = (k: ObjectKind): NodeKind => k

/** What "open" does for an object: relations open their data, everything else shows its DDL. */
export const openActionFor = (k: ObjectKind): 'open-data' | 'ddl' => (isRelation(k) ? 'open-data' : 'ddl')
