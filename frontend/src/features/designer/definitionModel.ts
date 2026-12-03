// Specs for the plan dialog and for editing a view, routine or trigger as SQL.
import type { ddl } from '../../api/data'
import type { PlanSpec } from '../../app/registry'
import type { DefinitionRequest } from './store'

/** Puts the typed values and ticked options into the spec; null while a required value is empty. */
export function buildPlanSpec(form: PlanForm, spec: PlanSpec, values: Readonly<Record<string, string>>, flags: Readonly<Record<string, boolean>>): ddl.Spec | null {
  const out: Record<string, unknown> = { ...spec }
  for (const i of form.inputs) {
    const v = (values[i.field] ?? '').trim()
    if (v === '') { if (i.required) return null; delete out[i.field] } else out[i.field] = v
  }
  for (const t of form.toggles) { if (flags[t.field]) out[t.field] = true; else delete out[t.field] }
  return out as unknown as ddl.Spec
}

/** A starting text for a new object, so the person edits instead of recalling the syntax. */
export function templateFor(req: DefinitionRequest): string {
  switch (req.kind) {
    case 'view': return 'SELECT 1 AS one'
    case 'function': return 'CREATE FUNCTION new_function() RETURNS integer LANGUAGE sql AS $$ SELECT 1 $$'
    case 'procedure': return 'CREATE PROCEDURE new_procedure() LANGUAGE sql AS $$ SELECT 1 $$'
    case 'trigger': return '-- CREATE TRIGGER ... (write the full statement for this database)'
  }
}

/** The plan for the edited text; null while it is unchanged (an edit) or incomplete (a new object). */
export function definitionSpec(req: DefinitionRequest, name: string, text: string, original: string): ddl.Spec | null {
  const sql = text.trim()
  const n = name.trim()
  if (sql === '' || (req.create && n === '') || (!req.create && sql === original.trim())) return null
  const where = { ...(req.database ? { database: req.database } : {}), ...(req.schema ? { schema: req.schema } : {}) }
  if (req.kind === 'view') return { action: req.create ? 'create_view' : 'replace_view', ...where, name: n, definition: sql }
  return {
    action: req.create ? 'create_routine' : 'replace_routine', routine: req.kind, ...where, name: n, definition: sql,
    ...(req.onTable ? { onTable: req.onTable } : {}), ...(req.arguments ? { arguments: req.arguments } : {}),
  }
}

export type PlanInput = { readonly field: 'name' | 'newName' | 'charset'; readonly label: string; readonly initial: string; readonly required: boolean }
export type PlanToggle = { readonly field: 'withData' | 'cascade'; readonly label: string; readonly initial: boolean }
export type PlanForm = { readonly title: string; readonly inputs: readonly PlanInput[]; readonly toggles: readonly PlanToggle[] }

/** What the plan dialog asks before it plans, from the action alone: a menu item only names the action and the object. */
export function planForm(spec: PlanSpec): PlanForm {
  const n = spec.name ?? ''
  const ask = (field: PlanInput['field'], label: string, initial: string, required = true): readonly PlanInput[] => (spec[field as keyof PlanSpec] === undefined ? [{ field, label, initial, required }] : [])
  const cascade = (label: string): readonly PlanToggle[] => (spec.cascade === undefined ? [{ field: 'cascade', label, initial: false }] : [])
  switch (spec.action) {
    case 'drop_table': return { title: `Drop table ${n}`, inputs: [], toggles: cascade('Also drop what depends on it (PostgreSQL only)') }
    case 'truncate_table': return { title: `Empty table ${n}`, inputs: [], toggles: [] }
    case 'rename_table': return { title: `Rename table ${n}`, inputs: ask('newName', 'New name', n), toggles: [] }
    case 'copy_table': return { title: `Copy table ${n}`, inputs: ask('newName', 'Name of the copy', `${n}_copy`), toggles: spec.withData === undefined ? [{ field: 'withData', label: 'Copy the rows too', initial: true }] : [] }
    case 'create_database': return { title: 'Create database', inputs: [...ask('name', 'Database name', ''), ...ask('charset', 'Character set (optional)', '', false)], toggles: [] }
    case 'drop_database': return { title: `Drop database ${n}`, inputs: [], toggles: [] }
    case 'create_schema': return { title: 'Create schema', inputs: ask('name', 'Schema name', ''), toggles: [] }
    case 'drop_schema': return { title: `Drop schema ${n}`, inputs: [], toggles: cascade('Also drop what is inside it (PostgreSQL only)') }
    case 'drop_view': return { title: `Drop view ${n}`, inputs: [], toggles: [] }
    case 'drop_routine': return { title: `Drop ${spec.routine ?? 'routine'} ${n}`, inputs: [], toggles: [] }
    case 'create_table': case 'alter_table': case 'create_view': case 'replace_view': case 'create_routine': case 'replace_routine': return { title: 'Review the change', inputs: [], toggles: [] }
  }
}
