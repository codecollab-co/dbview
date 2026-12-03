import { useEffect, useMemo, useState } from 'react'
import { Copy, Pencil } from 'lucide-react'
import type { ddl } from '../../api/data'
import { CoreError, errorMessage } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { ErrorState, Skeleton } from '../../components/States'
import type { PlanRequest } from '../../app/registry'
import { getApi } from '../../state/api'
import { buildPlanSpec, definitionSpec, planForm, templateFor } from './definitionModel'
import { PlanPanel } from './PlanPanel'
import { SqlViewer } from '../editor/SqlViewer'
import { useUi } from '../../state/ui'
import { useDdl, type DefinitionRequest } from './store'

/** Mounted once in the shell: draws whichever schema-change dialog is open. */
export function DdlHost() {
  const dialog = useDdl((s) => s.dialog)
  switch (dialog.kind) {
    case 'none': return null
    case 'plan': return <PlanDialog key={JSON.stringify(dialog.req)} req={dialog.req} />
    case 'definition': return <DefinitionDialog req={dialog.req} />
  }
}

function PlanDialog({ req }: { req: PlanRequest }) {
  const close = useDdl((s) => s.close)
  const form = useMemo(() => planForm(req.spec), [req.spec])
  const [values, setValues] = useState<Readonly<Record<string, string>>>(() => Object.fromEntries(form.inputs.map((i) => [i.field, i.initial])))
  const [flags, setFlags] = useState<Readonly<Record<string, boolean>>>(() => Object.fromEntries(form.toggles.map((t) => [t.field, t.initial])))
  const spec = useMemo(() => buildPlanSpec(form, req.spec, values, flags), [form, req.spec, values, flags])
  return (
    <Dialog title={form.title} onClose={close} className="big" footer={<button className="btn" onClick={close}>Close</button>}>
      {form.inputs.length > 0 && (
        <div className="form-grid">
          {form.inputs.map((i, k) => (
            <div key={i.field} className="field"><label htmlFor={`pi-${i.field}`}>{i.label}</label>
              <input id={`pi-${i.field}`} className="input" autoFocus={k === 0} value={values[i.field] ?? ''} onChange={(e) => setValues({ ...values, [i.field]: e.target.value })} spellCheck={false} /></div>
          ))}
        </div>
      )}
      {form.toggles.map((t) => <label key={t.field} className="check"><input type="checkbox" checked={flags[t.field] ?? false} onChange={(e) => setFlags({ ...flags, [t.field]: e.target.checked })} /> {t.label}</label>)}
      <PlanPanel connectionId={req.connectionId} spec={spec} idleText="Fill in the name to see the SQL." />
    </Dialog>
  )
}

type Def = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: unknown } | { readonly kind: 'ready'; readonly original: string; /** The whole CREATE statement, as the viewer shows it. */ readonly full: string }

function DefinitionDialog({ req }: { req: DefinitionRequest }) {
  const close = useDdl((s) => s.close)
  const [def, setDef] = useState<Def>(req.create ? { kind: 'ready', original: templateFor(req), full: '' } : { kind: 'loading' })
  const [text, setText] = useState(req.create ? templateFor(req) : '')
  const [name, setName] = useState(req.name)
  const [editing, setEditing] = useState(!req.view || req.create === true)
  const toast = useUi((s) => s.toast)
  useEffect(() => {
    if (req.create) return
    void getApi().data.ddlDefinition({ connectionId: req.connectionId, ...(req.database ? { database: req.database } : {}), schema: req.schema, kind: req.kind, name: req.name, ...(req.arguments ? { arguments: req.arguments } : {}), ...(req.onTable ? { onTable: req.onTable } : {}) }).then(
      (d: ddl.Definition) => { const sql = req.kind === 'view' ? (d.select ?? d.sql) : d.sql; setDef({ kind: 'ready', original: sql, full: d.sql }); setText(sql) },
      (error: unknown) => setDef({ kind: 'error', error }),
    )
  }, [req])
  const spec = def.kind === 'ready' ? definitionSpec(req, name, text, def.original) : null
  const title = req.create ? `New ${req.kind}` : editing ? `Edit ${req.kind} ${req.name}` : `Definition of ${req.kind} ${req.name}`
  return (
    <Dialog title={title} onClose={close} className="big" footer={<button className="btn" onClick={close}>Close</button>}>
      {def.kind === 'loading' && <Skeleton rows={6} />}
      {def.kind === 'error' && <ErrorState error={def.error instanceof CoreError ? def.error : { message: errorMessage(def.error) }} />}
      {def.kind === 'ready' && !editing && (
        <div className="def-view">
          <div className="ddl-bar">
            <span className="muted">Read-only. Edit as SQL opens the same text for changes, and nothing runs until you review the plan.</span>
            <span style={{ display: 'flex', gap: 4 }}>
              <button className="btn" onClick={() => { void navigator.clipboard.writeText(def.full).then(() => toast('Copied the definition'), () => toast('Could not copy', 'danger')) }}><Copy size={14} aria-hidden /> Copy</button>
              <button className="btn primary" onClick={() => setEditing(true)} data-testid="edit-as-sql"><Pencil size={14} aria-hidden /> Edit as SQL</button>
            </span>
          </div>
          <SqlViewer value={def.full} label={`Definition of ${req.name}`} testId="definition-viewer" />
        </div>
      )}
      {def.kind === 'ready' && editing && (
        <>
          {req.create && <div className="field"><label htmlFor="def-name">Name</label><input id="def-name" className="input" value={name} onChange={(e) => setName(e.target.value)} spellCheck={false} /></div>}
          <div className="field"><label htmlFor="def-sql">{req.kind === 'view' ? 'The SELECT behind the view' : 'The full CREATE statement'}</label>
            <textarea id="def-sql" className="input mono sql-edit" rows={12} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} /></div>
          <PlanPanel connectionId={req.connectionId} spec={spec} idleText={req.create ? 'Give it a name and the SQL to see the plan.' : 'Change the SQL to see the plan.'} />
        </>
      )}
    </Dialog>
  )
}
