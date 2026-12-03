import { useId, useMemo, useState } from 'react'
import type { ErTable } from '../../api/erdiff'

export type TablePickerProps = {
  readonly tables: readonly ErTable[]
  readonly included: ReadonlySet<string>
  readonly onToggle: (name: string) => void
  readonly onSet: (names: readonly string[]) => void
}

/** The tables of the schema with a check box each: which of them are in the diagram. */
export function TablePicker({ tables, included, onToggle, onSet }: TablePickerProps) {
  const [q, setQ] = useState('')
  const id = useId()
  const shown = useMemo(() => { const t = q.trim().toLowerCase(); return t === '' ? tables : tables.filter((x) => x.name.toLowerCase().includes(t)) }, [tables, q])
  return (
    <aside className="er-picker" aria-label="Tables in the diagram" data-testid="er-picker">
      <div className="er-picker-head">
        <label htmlFor={id} className="sr-only">Filter tables</label>
        <input id={id} className="input" type="search" placeholder="Filter tables" value={q} onChange={(e) => setQ(e.target.value)} />
        <div className="er-picker-actions">
          <button className="btn" onClick={() => onSet([...new Set([...included, ...shown.map((t) => t.name)])])}>{q.trim() ? 'Add shown' : 'All'}</button>
          <button className="btn" onClick={() => onSet(q.trim() ? [...included].filter((n) => !shown.some((t) => t.name === n)) : [])}>{q.trim() ? 'Remove shown' : 'None'}</button>
        </div>
        <span className="muted" role="status">{included.size} of {tables.length} tables</span>
      </div>
      <ul className="er-picker-list">
        {shown.map((t) => (
          <li key={t.name}>
            <label><input type="checkbox" checked={included.has(t.name)} onChange={() => onToggle(t.name)} /><span className="er-picker-name">{t.name}</span><span className="muted">{t.columns.length}</span></label>
          </li>
        ))}
        {shown.length === 0 && <li className="muted er-picker-none">No table matches.</li>}
      </ul>
    </aside>
  )
}
