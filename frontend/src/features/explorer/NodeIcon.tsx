import { Cog, Database, Eye, Folder, FolderOpen, FunctionSquare, Hash, Key, KeyRound, Layers, Layers2, Link2, Shapes, Table2, Zap } from 'lucide-react'
import type { ComponentType } from 'react'
import type { ObjectKind } from '../../api/types'
import type { TreeNode } from './treeModel'

type Icon = ComponentType<{ size?: number; 'aria-hidden'?: boolean }>
/** One icon per kind of object; the same set is used by the palette and the search results. */
export const KIND_ICON: Readonly<Record<ObjectKind, Icon>> = {
  table: Table2, view: Eye, materialized_view: Layers2, function: FunctionSquare, procedure: Cog, trigger: Zap, sequence: Hash, type: Shapes, index: KeyRound,
}

export function NodeIcon({ node, open }: { node: TreeNode; open: boolean }) {
  switch (node.kind) {
    case 'group': return open ? <FolderOpen size={14} aria-hidden style={{ color: `var(--swatch-${node.group.color || 'blue'})` }} /> : <Folder size={14} aria-hidden style={{ color: `var(--swatch-${node.group.color || 'blue'})` }} />
    case 'connection': return <span className="dot" style={{ background: `var(--swatch-${node.conn.color})` }} aria-hidden />
    case 'database': return <Database size={14} aria-hidden />
    case 'schema': return <Layers size={14} aria-hidden />
    case 'folder': { const I = KIND_ICON[node.objKind]; return <I size={14} aria-hidden /> }
    case 'object': { const I = KIND_ICON[node.ref.kind]; return <I size={14} aria-hidden /> }
    case 'section': return node.section === 'indexes' ? <KeyRound size={14} aria-hidden /> : <Link2 size={14} aria-hidden />
    case 'column': return node.primaryKey ? <Key size={14} aria-hidden /> : <span style={{ width: 14 }} aria-hidden />
    case 'index': return <KeyRound size={14} aria-hidden />
    case 'foreign-key': return <Link2 size={14} aria-hidden />
  }
}
