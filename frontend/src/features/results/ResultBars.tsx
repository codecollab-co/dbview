import { useState } from 'react'
import { viewProblem, type ViewSpec } from '../../lib/sqlView'

/** WHERE and ORDER BY of the statement: Enter runs the statement again on the server with them added. */
export function ViewBars({ view, busy, onApply }: { view: ViewSpec; busy: boolean; onApply: (v: ViewSpec) => void }) {
  const [draft, setDraft] = useState(view)
  const [seen, setSeen] = useState(view)
  if (seen !== view) { setSeen(view); setDraft(view) } // a run with other filters (Clear, refresh) shows what ran
  const problem = viewProblem(draft)
  const submit = () => { if (!problem && (draft.where.trim() !== view.where || draft.orderBy.trim() !== view.orderBy)) onApply({ where: draft.where.trim(), orderBy: draft.orderBy.trim(), filters: view.filters ?? [] }) }
  const key = (e: React.KeyboardEvent) => { if (e.key === 'Enter') { e.preventDefault(); submit() } }
  return (
    <div className="rbar" role="group" aria-label="Filter and order on the server">
      <label className="lbl" htmlFor="view-where">WHERE</label>
      <input id="view-where" className="input grow mono" placeholder="status = 'open' and total > 100" value={draft.where} onKeyDown={key} onChange={(e) => setDraft({ ...draft, where: e.target.value })} aria-invalid={problem ? true : undefined} />
      <label className="lbl" htmlFor="view-order">ORDER BY</label>
      <input id="view-order" className="input grow mono" placeholder="created_at desc" value={draft.orderBy} onKeyDown={key} onChange={(e) => setDraft({ ...draft, orderBy: e.target.value })} aria-invalid={problem ? true : undefined} />
      <button className="btn" disabled={busy || problem !== null} onClick={submit}>Apply</button>
      {(view.where || view.orderBy || (view.filters?.length ?? 0) > 0) && <button className="btn ghost" disabled={busy} onClick={() => onApply({ where: '', orderBy: '', filters: [] })}>Clear</button>}
      {problem && <span className="bad" role="alert">{problem}</span>}
    </div>
  )
}
