import { useState } from 'react'
import { Search } from 'lucide-react'
import type { DatabaseType } from '../../api/types'
import { DRIVER_COMMAND, grouped, statusOf, type CatalogEntry } from './typeCatalog'

/**
 * The searchable list of database types, in categories. A type DBView can open picks it; a SQL type that needs a JDBC driver says so
 * and shows how to add the driver; a store DBView does not support says that. Used by the "+" menu and by the New connection dialog.
 */
export function TypeList({ types, onPick, autoFocus = true }: { types: readonly DatabaseType[]; onPick: (t: DatabaseType) => void; autoFocus?: boolean }) {
  const [q, setQ] = useState('')
  const [note, setNote] = useState<string | null>(null)
  const groups = grouped(types, q)
  const pick = (entry: CatalogEntry) => {
    const s = statusOf(entry, types)
    if (s.kind === 'ready') { onPick(s.type); return }
    setNote(entry.id)
  }
  return (
    <div className="typelist">
      <label className="field"><span className="sr-only">Search database types</span>
        <span className="search-box"><Search size={14} aria-hidden /><input className="input" autoFocus={autoFocus} value={q} onChange={(e) => { setQ(e.target.value); setNote(null) }} placeholder="Search database types" aria-label="Search database types" /></span>
      </label>
      {groups.length === 0 ? <p className="muted pad">No database type matches “{q}”.</p> : (
        <div className="typelist-body">
          {groups.map((g) => (
            <section key={g.category} aria-label={g.category}>
              <h3 className="typelist-cat">{g.category}</h3>
              <ul className="typelist-rows">
                {g.entries.map((entry) => {
                  const s = statusOf(entry, types)
                  return (
                    <li key={entry.id}>
                      <button type="button" className="type-row" aria-disabled={s.kind === 'unsupported' ? true : undefined} aria-expanded={s.kind === 'ready' ? undefined : note === entry.id} onClick={() => pick(entry)}>
                        <span className="mono-badge" aria-hidden>{entry.name.slice(0, 2)}</span>
                        <span className="type-name">{entry.name}</span>
                        {s.kind === 'driver' && <span className="chip-note">Needs driver</span>}
                        {s.kind === 'unsupported' && <span className="chip-note">Not supported</span>}
                      </button>
                      {note === entry.id && (
                        <p className="type-note" role="note">
                          {s.kind === 'driver'
                            ? <>Driver needed for {entry.name}: use the CLI <code>{DRIVER_COMMAND}</code>.</>
                            : <>DBView cannot open {entry.name} yet: it is not a SQL database.</>}
                        </p>
                      )}
                    </li>
                  )
                })}
              </ul>
            </section>
          ))}
        </div>
      )}
    </div>
  )
}
