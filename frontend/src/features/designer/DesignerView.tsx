import { useCallback, useEffect, useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import type { ddl } from '../../api/data'
import { CoreError, errorMessage } from '../../api/types'
import { ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useConnections } from '../../state/connections'
import {
  addColumn, convertKey, emptyDraft, FK_ACTIONS, fromTable, hasEngineOptions, isDirty, keySummary, moveColumn, newCheck, newForeignKey, newIndex, newUnique, removeColumn, setKeyColumn, splitList, toSpec, toggleIn, updateColumn, validate,
  type ColumnDraft, type DesignerMode, type DesignerTab, type ForeignKeyDraft, type IndexDraft, type KeyKind, type TableDraft,
} from './model'
import { AppliedSummary, PlanPanel } from './PlanPanel'
import type { ConnectionId } from '../../api/types'
import type { ViewProps } from '../../app/registry'
import { useWorkspace } from '../../state/workspace'

type Loaded = { readonly types: readonly ddl.TypeOption[]; readonly draft: TableDraft; readonly base: TableDraft; readonly mode: DesignerMode }
type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: unknown } | ({ readonly kind: 'ready' } & Loaded)

// Basic, Columns, Indexes as in the reference tool; foreign keys and constraints keep their own tabs, and foreign keys can also be made from the Indexes tab.
const TABS: readonly { id: DesignerTab; label: string }[] = [
  { id: 'options', label: 'Basic' }, { id: 'columns', label: 'Columns' }, { id: 'indexes', label: 'Indexes' }, { id: 'foreign-keys', label: 'Foreign keys' },
  { id: 'constraints', label: 'Constraints' }, { id: 'sql', label: 'SQL preview' },
]

/** A tab of the workspace (registered as view `designer`): the connection is the tab's, the table is in `params.name` (absent for a new table). */
export function DesignerView({ tab }: ViewProps) {
  const connectionId = tab.connectionId
  if (connectionId === null) return <ErrorState error={{ message: 'This designer has no connection.', hint: 'Open it again from the explorer.' }} />
  return <Designer tabId={tab.id} req={{ connectionId, schema: tab.params['schema'] ?? '', table: tab.params['name'] ?? null, ...(tab.params['catalog'] ? { database: tab.params['catalog'] } : {}) }} />
}

type DesignerRequest = { readonly connectionId: ConnectionId; readonly database?: string; readonly schema: string; readonly table: string | null }

function Designer({ tabId, req }: { tabId: string; req: DesignerRequest }) {
  const conn = useConnections((s) => s.items.find((c) => c.id === req.connectionId))
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [tab, setTab] = useState<DesignerTab>(req.table === null ? 'options' : 'columns')
  const [applied, setApplied] = useState<ddl.Applied | null>(null)
  const target = { connectionId: req.connectionId, ...(req.database ? { database: req.database } : {}), schema: req.schema }

  const fetchTable = useCallback(async (name: string | null): Promise<void> => {
    try {
      const api = getApi().data
      const types = await api.ddlTypes(req.connectionId, req.database)
      if (name === null) {
        const draft = emptyDraft(req.schema)
        setLoad({ kind: 'ready', types, draft, base: draft, mode: { kind: 'create' } })
      } else {
        const draft = fromTable(await api.ddlTable({ ...target, name }), req.schema, types)
        setLoad({ kind: 'ready', types, draft, base: draft, mode: { kind: 'edit', originalName: name } })
      }
    } catch (error) { setLoad({ kind: 'error', error }) }
    // `target` is rebuilt from `req` every render; `req` is what matters.
  }, [req]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { void fetchTable(req.table) }, [fetchTable, req.table])

  const ready = load.kind === 'ready' ? load : null
  const setDraft = (f: (d: TableDraft) => TableDraft) => { setApplied(null); setLoad((l) => (l.kind === 'ready' ? { ...l, draft: f(l.draft) } : l)) }
  const issues = useMemo(() => (ready ? validate(ready.draft, ready.types, conn?.typeId ?? '') : []), [ready, conn?.typeId])
  const dirty = ready ? isDirty(ready.draft, ready.base) : false
  const rename = useWorkspace((s) => s.rename)
  const spec = ready && issues.length === 0 ? toSpec(ready.draft, ready.mode) : null
  const title = ready?.mode.kind === 'edit' ? `Edit table ${ready.mode.originalName}` : req.table === null ? `New table in ${req.schema || 'the database'}` : `Edit table ${req.table}`

  return (
    <section className="designer-view" aria-label={title} data-testid="designer">
      <header className="designer-head">
        <h2>{title}</h2>
        <span className="muted">{conn ? `${conn.name} · ${conn.mode === 'read-only' ? 'read-only' : conn.mode === 'ask' ? 'changes need approval' : 'full access'}` : ''}{dirty ? ' · unsaved changes' : ''}</span>
        <span style={{ flex: 1 }} />
        {ready && <button className="btn primary" onClick={() => setTab('sql')} data-testid="review-apply">Review and apply</button>}
      </header>
      {load.kind === 'loading' && <Skeleton rows={6} />}
      {load.kind === 'error' && <ErrorState error={load.error instanceof CoreError ? load.error : { message: errorMessage(load.error) }} onRetry={() => { setLoad({ kind: 'loading' }); void fetchTable(req.table) }} />}
      {ready && (
        <>
          <div role="tablist" aria-label="Designer sections" className="subtabs" onKeyDown={(e) => {
            const i = TABS.findIndex((t) => t.id === tab)
            const j = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : -1
            const t = TABS[(j + TABS.length) % TABS.length]
            if (j !== -1 && t) { e.preventDefault(); setTab(t.id); document.getElementById(`dtab-${t.id}`)?.focus() }
          }}>
            {TABS.map((t) => {
              const n = issues.filter((x) => x.tab === t.id).length
              return <button key={t.id} id={`dtab-${t.id}`} role="tab" aria-selected={tab === t.id} aria-controls="dpanel" tabIndex={tab === t.id ? 0 : -1} className="subtab" onClick={() => setTab(t.id)}>{t.label}{n > 0 && <span className="count" aria-label={`${n} problem${n === 1 ? '' : 's'}`}>{n}</span>}</button>
            })}
          </div>
          <div id="dpanel" role="tabpanel" aria-labelledby={`dtab-${tab}`} className="subpanel">
            {tab === 'columns' && <ColumnsTab l={ready} setDraft={setDraft} />}
            {tab === 'indexes' && <IndexesTab l={ready} setDraft={setDraft} dialect={conn?.typeId ?? ''} connectionId={req.connectionId} />}
            {tab === 'foreign-keys' && <ForeignKeysTab l={ready} setDraft={setDraft} connectionId={req.connectionId} />}
            {tab === 'constraints' && <ConstraintsTab l={ready} setDraft={setDraft} />}
            {tab === 'options' && <OptionsTab l={ready} setDraft={setDraft} typeId={conn?.typeId ?? ''} />}
            {tab === 'sql' && (
              issues.length > 0
                ? <div className="issues" role="alert"><h3>Fix these first</h3><ul>{issues.map((i, k) => <li key={k}><button className="link" onClick={() => setTab(i.tab)}>{i.text}</button></li>)}</ul></div>
                : <>
                  <p className="key-note" data-testid="key-note" data-kind={keySummary(ready.draft).kind}>{keySummary(ready.draft).text}</p>
                  {applied && <AppliedSummary applied={applied} />}
                  <PlanPanel connectionId={req.connectionId} spec={spec} idleText="Nothing to plan yet."
                    onApplied={(a) => { const name = ready.draft.name.trim(); setApplied(a); rename(tabId, name); void fetchTable(name) }} />
                </>
            )}
          </div>
        </>
      )}
    </section>
  )
}

type TabProps = { readonly l: Loaded; readonly setDraft: (f: (d: TableDraft) => TableDraft) => void }

function ColumnsTab({ l, setDraft }: TabProps) {
  const { draft, types, mode } = l
  const create = mode.kind === 'create'
  return (
    <div>
      <div className="table-wrap">
        <table className="grid-table" aria-label="Columns">
          <thead><tr><th>Name</th><th>Type</th><th>Size</th><th className="center">Primary key</th><th className="center">Not null</th><th>Default</th><th className="center">Auto increment</th><th>Comment</th><th><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {draft.columns.map((c, i) => <ColumnRow key={c.key} c={c} i={i} n={draft.columns.length} types={types} create={create} pk={draft.primaryKey.includes(c.name)} setDraft={setDraft} />)}
          </tbody>
        </table>
      </div>
      <div className="row-actions">
        <button className="btn" onClick={() => setDraft(addColumn)} data-testid="add-column"><Plus size={14} /> Add column</button>
        {!create && <span className="muted">Existing columns keep their position: the database cannot reorder them. A renamed column keeps its data.</span>}
      </div>
    </div>
  )
}

function ColumnRow({ c, i, n, types, create, pk, setDraft }: { c: ColumnDraft; i: number; n: number; types: readonly ddl.TypeOption[]; create: boolean; pk: boolean; setDraft: TabProps['setDraft'] }) {
  const set = (patch: Partial<ColumnDraft>) => setDraft((d) => updateColumn(d, c.key, patch))
  const takes = types.find((t) => t.id === c.typ.type)?.takes ?? []
  const label = (what: string) => `Column ${i + 1} ${what}`
  const setType = (patch: Partial<ColumnDraft['typ']>) => set({ typ: { ...c.typ, ...patch } })
  return (
    <tr data-testid="column-row">
      <td><input className="input" aria-label={label('name')} value={c.name} onChange={(e) => set({ name: e.target.value })} spellCheck={false} /></td>
      <td>
        <select className="input" aria-label={label('type')} value={c.typ.type} onChange={(e) => set({ typ: { type: e.target.value, length: '', precision: '', scale: '' }, native: e.target.value === '' ? c.native || c.nativeOriginal : '' })}>
          <option value="">Other: type it as the server writes it</option>
          {types.map((t) => <option key={t.id} value={t.id}>{t.label} ({t.native})</option>)}
        </select>
        {c.typ.type === '' && <input className="input" aria-label={label('native type')} placeholder="e.g. citext" value={c.native} onChange={(e) => set({ native: e.target.value })} spellCheck={false} style={{ marginTop: 4 }} />}
      </td>
      <td className="size">
        {takes.includes('length') && <input className="input num" aria-label={label('length')} placeholder="length" inputMode="numeric" value={c.typ.length} onChange={(e) => setType({ length: e.target.value })} />}
        {takes.includes('precision') && <input className="input num" aria-label={label('precision')} placeholder="precision" inputMode="numeric" value={c.typ.precision} onChange={(e) => setType({ precision: e.target.value })} />}
        {takes.includes('scale') && <input className="input num" aria-label={label('scale')} placeholder="scale" inputMode="numeric" value={c.typ.scale} onChange={(e) => setType({ scale: e.target.value })} />}
      </td>
      <td className="center"><input type="checkbox" aria-label={label('primary key')} checked={pk} disabled={c.name === ''} onChange={(e) => setDraft((d) => setKeyColumn(d, c.key, e.target.checked))} /></td>
      <td className="center"><input type="checkbox" aria-label={label('not null')} checked={c.notNull} onChange={(e) => set({ notNull: e.target.checked })} /></td>
      <td><input className="input" aria-label={label('default')} placeholder="none" value={c.default} onChange={(e) => set({ default: e.target.value })} spellCheck={false} /></td>
      <td className="center"><input type="checkbox" aria-label={label('auto-increment')} checked={c.identity} onChange={(e) => set({ identity: e.target.checked })} /></td>
      <td><input className="input" aria-label={label('comment')} value={c.comment} onChange={(e) => set({ comment: e.target.value })} /></td>
      <td className="acts">
        {create && <button className="btn icon ghost" aria-label={label('move up')} disabled={i === 0} onClick={() => setDraft((d) => moveColumn(d, c.key, -1))}><ArrowUp size={14} /></button>}
        {create && <button className="btn icon ghost" aria-label={label('move down')} disabled={i === n - 1} onClick={() => setDraft((d) => moveColumn(d, c.key, 1))}><ArrowDown size={14} /></button>}
        <button className="btn icon ghost" aria-label={label('remove')} onClick={() => setDraft((d) => removeColumn(d, c.key))}><Trash2 size={14} /></button>
      </td>
    </tr>
  )
}

/** Toggle buttons for choosing columns of the draft, in table order. */
function ColumnChips({ names, chosen, onToggle, label }: { names: readonly string[]; chosen: readonly string[]; onToggle: (n: string) => void; label: string }) {
  return (
    <div className="chips" role="group" aria-label={label}>
      {names.filter((n) => n !== '').map((n) => <button key={n} type="button" className="chip pick" aria-pressed={chosen.includes(n)} onClick={() => onToggle(n)}>{n}</button>)}
      {chosen.filter((n) => !names.includes(n)).map((n) => <span key={n} className="chip">{n}</span>)}
    </div>
  )
}

const names = (d: TableDraft): readonly string[] => d.columns.map((c) => c.name)

const KIND_LABEL: Readonly<Record<KeyKind, string>> = { normal: 'Normal', unique: 'Unique', foreign: 'Foreign key' }
const KINDS: readonly KeyKind[] = ['normal', 'unique', 'foreign']

/** Names of the tables of the designer's schema, for the foreign key target. */
function useTableNames(connectionId: string, schema: string): readonly string[] {
  const [tables, setTables] = useState<readonly string[]>([])
  useEffect(() => {
    const c = useConnections.getState()
    void c.open(connectionId as Parameters<typeof c.open>[0]).then(async (s) => {
      if (s) setTables((await getApi().listObjects(s.sessionId, schema || s.schema, 'table').catch(() => [])).map((r) => r.name))
    })
  }, [connectionId, schema])
  return tables
}

/** The Indexes tab holds normal and unique indexes and, as in the reference tool, foreign keys: the Type of a row converts it. */
function IndexesTab({ l, setDraft, dialect, connectionId }: TabProps & { dialect: string; connectionId: string }) {
  const { draft } = l
  const tables = useTableNames(connectionId, draft.schema)
  const none = draft.indexes.length === 0 && draft.rawIndexes.length === 0 && draft.foreignKeys.length === 0
  return (
    <div>
      {none && <p className="muted">No indexes. Add one to speed up lookups on a column, or add a foreign key.</p>}
      <datalist id="fk-tables">{tables.map((t) => <option key={t} value={t} />)}</datalist>
      {draft.indexes.map((ix, i) => <IndexCard key={ix.key} ix={ix} i={i} draft={draft} dialect={dialect} setDraft={setDraft} />)}
      {draft.foreignKeys.map((f, i) => <ForeignKeyCard key={f.key} f={f} i={i} draft={draft} setDraft={setDraft} typed />)}
      {draft.rawIndexes.length > 0 && (
        <div><h3>Left as they are</h3><p className="muted">DBView cannot edit these (expressions, partial or full-text indexes). They stay untouched.</p>
          <ul className="list">{draft.rawIndexes.map((r, i) => <li key={i} className="list-row"><span className="mono">{r.raw ?? r.name}</span></li>)}</ul></div>
      )}
      <div className="row-actions">
        <button className="btn" onClick={() => setDraft((d) => ({ ...d, indexes: [...d.indexes, newIndex()] }))} data-testid="add-index"><Plus size={14} /> Add index</button>
        <button className="btn" onClick={() => setDraft((d) => ({ ...d, foreignKeys: [...d.foreignKeys, newForeignKey()] }))} data-testid="add-index-fk"><Plus size={14} /> Add foreign key</button>
      </div>
    </div>
  )
}

function KindSelect({ id, value, onChange }: { id: string; value: KeyKind; onChange: (k: KeyKind) => void }) {
  return (
    <div className="field"><label htmlFor={id}>Type</label>
      <select id={id} className="input" value={value} onChange={(e) => onChange(e.target.value as KeyKind)}>{KINDS.map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}</select></div>
  )
}

function IndexCard({ ix, i, draft, dialect, setDraft }: { ix: IndexDraft; i: number; draft: TableDraft; dialect: string; setDraft: TabProps['setDraft'] }) {
  const set = (patch: Partial<IndexDraft>) => setDraft((d) => ({ ...d, indexes: d.indexes.map((x) => (x.key === ix.key ? { ...x, ...patch } : x)) }))
  return (
    <fieldset className="card" data-testid="index-row"><legend>Index {i + 1}</legend>
      <div className="row">
        <div className="field"><label htmlFor={`ix-name-${ix.key}`}>Name</label><input id={`ix-name-${ix.key}`} className="input" value={ix.name} placeholder="chosen by the database" onChange={(e) => set({ name: e.target.value })} /></div>
        <KindSelect id={`ix-kind-${ix.key}`} value={ix.unique ? 'unique' : 'normal'} onChange={(k) => setDraft((d) => convertKey(d, ix.key, k))} />
        {dialect === 'postgres' && <div className="field"><label htmlFor={`ix-m-${ix.key}`}>Method</label><select id={`ix-m-${ix.key}`} className="input" value={ix.method} onChange={(e) => set({ method: e.target.value })}>{['', 'btree', 'hash', 'gin', 'gist', 'brin'].map((m) => <option key={m} value={m}>{m || 'default (btree)'}</option>)}</select></div>}
        <button className="btn icon ghost" aria-label={`Remove index ${i + 1}`} onClick={() => setDraft((d) => ({ ...d, indexes: d.indexes.filter((x) => x.key !== ix.key) }))}><Trash2 size={14} /></button>
      </div>
      <ColumnChips label={`Columns of index ${i + 1}`} names={names(draft)} chosen={ix.columns} onToggle={(n) => set({ columns: toggleIn(ix.columns, n) })} />
      {ix.columns.length === 0 && <p className="field-error" role="alert" data-testid="index-empty">Index {i + 1} has no columns: pick at least one, or remove the row. It will not be created as it is.</p>}
    </fieldset>
  )
}

function ForeignKeysTab({ l, setDraft, connectionId }: TabProps & { connectionId: string }) {
  const { draft } = l
  const tables = useTableNames(connectionId, draft.schema)
  return (
    <div>
      {draft.foreignKeys.length === 0 && <p className="muted">No foreign keys. Add one to make a column point at a row of another table.</p>}
      <datalist id="fk-tables">{tables.map((t) => <option key={t} value={t} />)}</datalist>
      {draft.foreignKeys.map((f, i) => <ForeignKeyCard key={f.key} f={f} i={i} draft={draft} setDraft={setDraft} />)}
      <button className="btn" onClick={() => setDraft((d) => ({ ...d, foreignKeys: [...d.foreignKeys, newForeignKey()] }))} data-testid="add-fk"><Plus size={14} /> Add foreign key</button>
    </div>
  )
}

/** One foreign key. `typed` adds the Type select used on the Indexes tab (to turn it into an index). */
function ForeignKeyCard({ f, i, draft, setDraft, typed = false }: { f: ForeignKeyDraft; i: number; draft: TableDraft; setDraft: TabProps['setDraft']; typed?: boolean }) {
  const set = (patch: Partial<ForeignKeyDraft>) => setDraft((d) => ({ ...d, foreignKeys: d.foreignKeys.map((x) => (x.key === f.key ? { ...x, ...patch } : x)) }))
  return (
    <fieldset className="card" data-testid="fk-row"><legend>Foreign key {i + 1}</legend>
      <div className="row">
        <div className="field"><label htmlFor={`fk-name-${f.key}`}>Name</label><input id={`fk-name-${f.key}`} className="input" value={f.name} placeholder="chosen by the database" onChange={(e) => set({ name: e.target.value })} /></div>
        {typed && <KindSelect id={`fk-kind-${f.key}`} value="foreign" onChange={(k) => setDraft((d) => convertKey(d, f.key, k))} />}
        <div className="field"><label htmlFor={`fk-ref-${f.key}`}>Points at table</label><input id={`fk-ref-${f.key}`} className="input" list="fk-tables" value={f.refTable} onChange={(e) => set({ refTable: e.target.value })} /></div>
        <div className="field"><label htmlFor={`fk-refcols-${f.key}`}>Referenced columns</label><input id={`fk-refcols-${f.key}`} className="input" value={f.refColumns.join(', ')} placeholder="id" onChange={(e) => set({ refColumns: splitList(e.target.value) })} /></div>
        <div className="field"><label htmlFor={`fk-del-${f.key}`}>On delete</label><select id={`fk-del-${f.key}`} className="input" value={f.onDelete} onChange={(e) => set({ onDelete: e.target.value })}>{FK_ACTIONS.map((a) => <option key={a} value={a}>{a || 'default'}</option>)}</select></div>
        <div className="field"><label htmlFor={`fk-upd-${f.key}`}>On update</label><select id={`fk-upd-${f.key}`} className="input" value={f.onUpdate} onChange={(e) => set({ onUpdate: e.target.value })}>{FK_ACTIONS.map((a) => <option key={a} value={a}>{a || 'default'}</option>)}</select></div>
        <button className="btn icon ghost" aria-label={`Remove foreign key ${i + 1}`} onClick={() => setDraft((d) => ({ ...d, foreignKeys: d.foreignKeys.filter((x) => x.key !== f.key) }))}><Trash2 size={14} /></button>
      </div>
      <ColumnChips label={`Columns of foreign key ${i + 1}`} names={names(draft)} chosen={f.columns} onToggle={(n) => set({ columns: toggleIn(f.columns, n) })} />
      {f.columns.length === 0 && <p className="field-error" role="alert">Foreign key {i + 1} has no columns: pick at least one, or remove the row. It will not be created as it is.</p>}
    </fieldset>
  )
}

function ConstraintsTab({ l, setDraft }: TabProps) {
  const { draft } = l
  return (
    <div>
      <fieldset className="card"><legend>Primary key</legend>
        <ColumnChips label="Primary key columns" names={names(draft)} chosen={draft.primaryKey} onToggle={(n) => setDraft((d) => ({ ...d, primaryKey: toggleIn(d.primaryKey, n) }))} />
        {draft.primaryKey.length === 0 && <p className="muted">No primary key. Rows cannot be edited in the grid without one.</p>}
      </fieldset>
      {draft.uniques.map((u, i) => {
        const set = (patch: Partial<typeof u>) => setDraft((d) => ({ ...d, uniques: d.uniques.map((x) => (x.key === u.key ? { ...x, ...patch } : x)) }))
        return (
          <fieldset key={u.key} className="card" data-testid="unique-row"><legend>Unique {i + 1}</legend>
            <div className="row"><div className="field"><label htmlFor={`u-${u.key}`}>Name</label><input id={`u-${u.key}`} className="input" value={u.name} placeholder="chosen by the database" onChange={(e) => set({ name: e.target.value })} /></div>
              <button className="btn icon ghost" aria-label={`Remove unique ${i + 1}`} onClick={() => setDraft((d) => ({ ...d, uniques: d.uniques.filter((x) => x.key !== u.key) }))}><Trash2 size={14} /></button></div>
            <ColumnChips label={`Columns of unique ${i + 1}`} names={names(draft)} chosen={u.columns} onToggle={(n) => set({ columns: toggleIn(u.columns, n) })} />
          </fieldset>
        )
      })}
      {draft.checks.map((c, i) => {
        const set = (patch: Partial<typeof c>) => setDraft((d) => ({ ...d, checks: d.checks.map((x) => (x.key === c.key ? { ...x, ...patch } : x)) }))
        return (
          <fieldset key={c.key} className="card" data-testid="check-row"><legend>Check {i + 1}</legend>
            <div className="row">
              <div className="field"><label htmlFor={`ck-n-${c.key}`}>Name</label><input id={`ck-n-${c.key}`} className="input" value={c.name} placeholder="chosen by the database" onChange={(e) => set({ name: e.target.value })} /></div>
              <div className="field grow"><label htmlFor={`ck-e-${c.key}`}>Condition</label><input id={`ck-e-${c.key}`} className="input mono" value={c.expr} placeholder="price >= 0" onChange={(e) => set({ expr: e.target.value })} spellCheck={false} /></div>
              <button className="btn icon ghost" aria-label={`Remove check ${i + 1}`} onClick={() => setDraft((d) => ({ ...d, checks: d.checks.filter((x) => x.key !== c.key) }))}><Trash2 size={14} /></button>
            </div>
          </fieldset>
        )
      })}
      <div className="row-actions">
        <button className="btn" onClick={() => setDraft((d) => ({ ...d, uniques: [...d.uniques, newUnique()] }))}><Plus size={14} /> Add unique</button>
        <button className="btn" onClick={() => setDraft((d) => ({ ...d, checks: [...d.checks, newCheck()] }))}><Plus size={14} /> Add check</button>
      </div>
    </div>
  )
}

function OptionsTab({ l, setDraft, typeId }: TabProps & { typeId: string }) {
  const { draft, mode } = l
  const engine = hasEngineOptions(typeId)
  const set = (patch: Partial<TableDraft>) => setDraft((d) => ({ ...d, ...patch }))
  return (
    <div className="form-grid">
      <div className="field"><label htmlFor="t-name">Table name</label>
        <input id="t-name" className="input" value={draft.name} onChange={(e) => set({ name: e.target.value })} disabled={mode.kind === 'edit'} spellCheck={false} />
        {mode.kind === 'edit' && <span className="muted">To rename the table use Rename table in the explorer menu; it is a separate, reviewed change.</span>}
      </div>
      <div className="field"><label htmlFor="t-schema">{typeId === 'mysql' || typeId === 'mariadb' ? 'Database' : 'Schema'}</label><input id="t-schema" className="input" value={draft.schema} readOnly /></div>
      <div className="field"><label htmlFor="t-comment">Table comment</label><textarea id="t-comment" className="input" rows={3} value={draft.comment} onChange={(e) => set({ comment: e.target.value })} style={{ height: 'auto' }} /></div>
      <h3 className="section-title">Table properties</h3>
      {engine ? (
        <>
          <div className="field"><label htmlFor="t-engine">Storage engine</label><input id="t-engine" className="input" value={draft.engine} placeholder="InnoDB" onChange={(e) => set({ engine: e.target.value })} /></div>
          <div className="field"><label htmlFor="t-charset">Character set</label><input id="t-charset" className="input" value={draft.charset} placeholder="utf8mb4" onChange={(e) => set({ charset: e.target.value })} /></div>
          <div className="field"><label htmlFor="t-collation">Collation</label><input id="t-collation" className="input" value={draft.collation} placeholder="utf8mb4_0900_ai_ci" onChange={(e) => set({ collation: e.target.value })} /></div>
        </>
      ) : <p className="muted">Storage engine, character set and collation exist only on MySQL and MariaDB.</p>}
    </div>
  )
}
