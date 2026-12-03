// The one place features plug into the shell without importing each other (owner: ui-nav).
// Every register* call returns an unregister function. Re-registering an id replaces the old entry.
//
//   rail items       registerRailItem     a button in the left rail (dashboards, tasks, ...)
//   tab views        registerView         a component for a tab of kind 'view' (designer, ER, compare, ...)
//   tree actions     registerNodeAction   an item in the explorer context menu of some node kinds
//   status items     registerStatusItem   something in the status bar (the running-tasks count is id 'tasks')
//   DDL entry points registerDdl          what the tree's drop / truncate / rename / copy / design items call
//   commands         registerCommand      lives in ./keys.ts (palette entries and keyboard shortcuts)
import type { ComponentType } from 'react'
import { create } from 'zustand'
import type { ConnectionId, ObjectRef, SessionId } from '../api/types'
import type { ViewTab } from '../state/workspace'

export type IconComponent = ComponentType<{ size?: number }>

export type RailItem = {
  readonly id: string
  readonly label: string
  readonly icon: IconComponent
  /** Lower comes first. Built-in items use 100, 200, ...; settings sits at the bottom whatever its order. */
  readonly order: number
  readonly run: () => void
  /** Rendered inside the button (a count). Return null for nothing. */
  readonly Badge?: ComponentType
  /** The button shows as pressed while this holds. Called inside a React component, so it may use hooks. */
  readonly useActive?: () => boolean
}

export type ViewProps = { readonly tab: ViewTab }

/** What a tree node is, for menus: the node kinds of the explorer that a person can act on. */
export type NodeKind = 'connection' | 'group' | 'database' | 'schema' | 'folder' | 'table' | 'view' | 'materialized_view' | 'function' | 'procedure' | 'trigger' | 'sequence' | 'type' | 'index'

export type NodeContext = {
  readonly kind: NodeKind
  readonly connectionId: ConnectionId
  readonly sessionId: SessionId | null
  readonly catalog?: string
  readonly schema?: string
  /** Set for object nodes (table, view, routine, trigger, sequence, type, index). */
  readonly ref?: ObjectRef
}

export type NodeAction = {
  readonly id: string
  readonly kinds: readonly NodeKind[]
  readonly label: string
  readonly order: number
  readonly danger?: boolean
  readonly when?: (ctx: NodeContext) => boolean
  readonly run: (ctx: NodeContext) => void
}

export type StatusItem = { readonly id: string; readonly order: number; readonly Component: ComponentType }

export type DdlAction =
  | 'create_database' | 'drop_database' | 'create_schema' | 'drop_schema'
  | 'create_table' | 'alter_table' | 'drop_table' | 'truncate_table' | 'rename_table' | 'copy_table'
  | 'create_view' | 'replace_view' | 'drop_view' | 'create_routine' | 'replace_routine' | 'drop_routine'

/** The fields of the DDL service's `Spec` (contract 3.10) that a menu item can fill in. `table` (a full structure) is the designer's. */
export type PlanSpec = {
  readonly action: DdlAction
  readonly database?: string
  readonly schema?: string
  readonly name?: string
  readonly newName?: string
  readonly withData?: boolean
  readonly cascade?: boolean
  readonly routine?: 'function' | 'procedure' | 'trigger'
  readonly onTable?: string
  readonly arguments?: string
}
export type PlanRequest = { readonly connectionId: ConnectionId; readonly spec: PlanSpec }

/** `name` absent means a new table in `schema`. */
export type DesignerTarget = { readonly connectionId: ConnectionId; readonly catalog?: string; readonly schema?: string; readonly name?: string }

export type DdlEntryPoints = {
  /** Open the table designer (a tab) for a table, or for a new one. */
  readonly openDesigner: (target: DesignerTarget) => void
  /** Plan a schema change and show the plan dialog (the person reviews, then applies). Nothing runs from here. */
  readonly openPlan: (request: PlanRequest) => void
}

/** What an export of a result needs: the statement the result came from and where it ran (ui-work calls `exportResult`; ui-data registers the wizard). */
export type ExportRequest = { readonly connectionId: ConnectionId; readonly catalog?: string; readonly schema?: string; readonly sql: string; /** Optional hints for the wizard: export this table as a table (so a SQL file names it) and start with this file format. */ readonly table?: ObjectRef; readonly format?: ExportFormatId; /** Names the source in the wizard, e.g. "table orders (page 2)". */ readonly label?: string }
export type ExportFormatId = 'csv' | 'tsv' | 'json' | 'jsonl' | 'sql' | 'markdown' | 'xlsx'
export type ExportEntry = (request: ExportRequest) => void

type RegistryState = {
  readonly rail: readonly RailItem[]
  readonly views: Readonly<Record<string, ComponentType<ViewProps>>>
  readonly nodeActions: readonly NodeAction[]
  readonly status: readonly StatusItem[]
  readonly ddlImpl: DdlEntryPoints | null
  readonly exportImpl: ExportEntry | null
  readonly dataImpl: DataEntryPoints | null
  readonly dock: ComponentType | null
}

export const useRegistry = create<RegistryState>(() => ({ rail: [], views: {}, nodeActions: [], status: [], ddlImpl: null, exportImpl: null, dataImpl: null, dock: null }))

const upsert = <T extends { readonly id: string }>(list: readonly T[], item: T): readonly T[] => [...list.filter((x) => x.id !== item.id), item]

export function registerRailItem(item: RailItem): () => void {
  useRegistry.setState((s) => ({ rail: upsert(s.rail, item) }))
  return () => useRegistry.setState((s) => ({ rail: s.rail.filter((x) => x !== item) }))
}

export function registerView(view: string, component: ComponentType<ViewProps>): () => void {
  useRegistry.setState((s) => ({ views: { ...s.views, [view]: component } }))
  return () => useRegistry.setState((s) => (s.views[view] === component ? { views: Object.fromEntries(Object.entries(s.views).filter(([k]) => k !== view)) } : s))
}

export function registerNodeAction(action: NodeAction): () => void {
  useRegistry.setState((s) => ({ nodeActions: upsert(s.nodeActions, action) }))
  return () => useRegistry.setState((s) => ({ nodeActions: s.nodeActions.filter((x) => x !== action) }))
}

export function registerStatusItem(item: StatusItem): () => void {
  useRegistry.setState((s) => ({ status: upsert(s.status, item) }))
  return () => useRegistry.setState((s) => ({ status: s.status.filter((x) => x !== item) }))
}

/** ui-data calls this once with the real designer and plan dialog. */
export function registerDdl(impl: DdlEntryPoints): () => void {
  useRegistry.setState({ ddlImpl: impl })
  return () => useRegistry.setState((s) => (s.ddlImpl === impl ? { ddlImpl: null } : s))
}

/** True when the real DDL entry points are registered (menu items stay visible either way; they say so when not). */
export const hasDdl = (): boolean => useRegistry.getState().ddlImpl !== null

let notify: (text: string) => void = () => undefined
/** Set once by the shell so the default entry points can tell the person what is missing. */
export function setNotifier(fn: (text: string) => void): void { notify = fn }

/** Menu items call these. Until `registerDdl` runs they say so instead of doing nothing. */
export const ddl: DdlEntryPoints = {
  openDesigner: (target) => {
    const impl = useRegistry.getState().ddlImpl
    if (impl) impl.openDesigner(target)
    else notify('The table designer is not part of this build yet.')
  },
  openPlan: (request) => {
    const impl = useRegistry.getState().ddlImpl
    if (impl) impl.openPlan(request)
    else notify('Schema changes are not part of this build yet.')
  },
}

/** ui-data calls this once with the export wizard. */
export function registerExport(impl: ExportEntry): () => void {
  useRegistry.setState({ exportImpl: impl })
  return () => useRegistry.setState((s) => (s.exportImpl === impl ? { exportImpl: null } : s))
}

/** The result toolbar calls this. Without a registered wizard it says so instead of doing nothing. */
export function exportResult(request: ExportRequest): void {
  const impl = useRegistry.getState().exportImpl
  if (impl) impl(request)
  else notify('Export is not part of this build yet.')
}

/** Palette entries of the data features (ui-data). `state/commands.ts` registers them. */
export { dataCommands } from '../features/data/commands'
/** The results toolbar's "Chart" entry (dashboards). */
export { chartFromResult } from '../features/dashboards/chartFromResult'

/** What the data features offer the tree: the dialog that generates test rows for a table (built by the data agent). */
export type DataEntryPoints = { readonly openGenerate: (ref: ObjectRef, connectionId: ConnectionId) => void }
export function registerDataEntry(impl: DataEntryPoints): () => void {
  useRegistry.setState({ dataImpl: impl })
  return () => useRegistry.setState((s) => (s.dataImpl === impl ? { dataImpl: null } : s))
}
/** The tree's "Generate test data…" calls this. Without a registered handler it names what is missing instead of doing nothing. */
export const data: DataEntryPoints = {
  openGenerate: (ref, connectionId) => {
    const impl = useRegistry.getState().dataImpl
    if (impl) impl.openGenerate(ref, connectionId)
    else notify('No handler is registered for data.openGenerate: the test data dialog is not part of this build yet.')
  },
}

/** The right-hand dock of the workspace (the AI chat). The shell mounts whatever is registered here; the panel itself belongs to its feature. */
export function registerDock(component: ComponentType): () => void {
  useRegistry.setState({ dock: component })
  return () => useRegistry.setState((s) => (s.dock === component ? { dock: null } : s))
}
