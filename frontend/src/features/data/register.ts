// Plugs the data features into the shell through the registry (app/registry.ts): designer tab, plan dialog, export wizard,
// tree menu items, the Tasks rail item and the running-tasks strip. Called once by `DataHost`.
import { ListChecks } from 'lucide-react'
import { registerDataEntry, registerDdl, registerExport, registerNodeAction, registerRailItem, registerStatusItem, registerView, type NodeContext } from '../../app/registry'
import { DesignerView } from '../designer/DesignerView'
import { openDesignerTab } from '../designer/open'
import { useDdl } from '../designer/store'
import { TaskBadge, TaskStrip } from '../tasks/TaskCenter'
import { useTasks } from '../tasks/store'
import { useTransfer } from '../transfer/store'

const DEFINITION_KINDS = ['view', 'function', 'procedure', 'trigger'] as const

function definitionOf(ctx: NodeContext, view = false): void {
  const k = ctx.kind
  const ref = ctx.ref
  if (!ref || !DEFINITION_KINDS.some((x) => x === k)) return
  const kind = DEFINITION_KINDS.find((x) => x === k)
  if (kind) useDdl.getState().open({ kind: 'definition', req: { connectionId: ctx.connectionId, kind, schema: ref.schema, name: ref.name, ...(ctx.catalog ? { database: ctx.catalog } : {}), ...(ref.args ? { arguments: ref.args } : {}), ...(ref.table ? { onTable: ref.table } : {}), ...(view ? { view: true } : {}) } })
}

export function registerData(): () => void {
  const offs = [
    registerView('designer', DesignerView),
    registerDdl({
      openDesigner: openDesignerTab,
      openPlan: (req) => useDdl.getState().open({ kind: 'plan', req }),
    }),
    registerExport((r) => useTransfer.getState().open({ kind: 'export', connectionId: r.connectionId, ...(r.format ? { format: r.format } : {}), source: r.table ? { kind: 'table', ref: r.table } : { kind: 'sql', sql: r.sql, label: r.label ?? 'query result', ...(r.catalog ? { catalog: r.catalog } : {}), ...(r.schema ? { schema: r.schema } : {}) } })),
    registerDataEntry({ openGenerate: (ref, connectionId) => useTransfer.getState().open({ kind: 'generate', connectionId, table: ref }) }),
    registerRailItem({ id: 'tasks', label: 'Tasks', icon: ListChecks, order: 400, run: () => useTasks.getState().setPanel(true), Badge: TaskBadge, useActive: () => useTasks((s) => s.panelOpen) }),
    registerStatusItem({ id: 'tasks', order: 900, Component: TaskStrip }),
    registerNodeAction({
      id: 'data.export', kinds: ['table', 'view', 'materialized_view'], label: 'Export data…', order: 700,
      run: (c) => { if (c.ref) useTransfer.getState().open({ kind: 'export', connectionId: c.connectionId, source: { kind: 'table', ref: c.ref } }) },
    }),
    registerNodeAction({
      id: 'data.import', kinds: ['table'], label: 'Import data…', order: 710,
      run: (c) => { if (c.ref) useTransfer.getState().open({ kind: 'import', connectionId: c.connectionId, table: c.ref }) },
    }),
    registerNodeAction({
      id: 'data.run-file', kinds: ['connection', 'database', 'schema'], label: 'Run SQL file…', order: 720,
      run: (c) => useTransfer.getState().open({ kind: 'run-file', connectionId: c.connectionId, ...(c.schema ? { schema: c.schema } : {}) }),
    }),
    registerNodeAction({ id: 'data.edit-sql', kinds: [...DEFINITION_KINDS], label: 'Edit as SQL…', order: 730, run: (c) => definitionOf(c) }),
    registerNodeAction({ id: 'data.view-definition', kinds: [...DEFINITION_KINDS], label: 'View definition…', order: 725, run: (c) => definitionOf(c, true) }),
    registerNodeAction({
      id: 'data.new-view', kinds: ['schema'], label: 'New view…', order: 740,
      run: (c) => useDdl.getState().open({ kind: 'definition', req: { connectionId: c.connectionId, kind: 'view', schema: c.schema ?? '', name: '', create: true, ...(c.catalog ? { database: c.catalog } : {}) } }),
    }),
  ]
  return () => { for (const off of offs) off() }
}
