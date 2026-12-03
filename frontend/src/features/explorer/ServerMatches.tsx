import { openObject } from './explorerActions'
import { KIND_ICON } from './NodeIcon'
import { useServerSearch, type Hit } from './serverSearch'

export const hitLabel = (h: Hit): string => (h.match.column ? `${h.match.name}.${h.match.column}` : h.match.name)

/** What the server found for the text typed in the tree filter, including tables that have a column of that name. */
export function ServerMatches({ text }: { text: string }) {
  const s = useServerSearch(text)
  return (
    <section className="server-matches" aria-label="Matches on the server">
      <h3 className="muted" style={{ fontSize: 11, margin: 0, padding: '8px 12px 4px', textTransform: 'uppercase' }}>On the server</h3>
      {s.kind === 'loading' && <div className="muted" style={{ padding: '4px 12px' }} role="status">Searching…</div>}
      {s.kind === 'ready' && s.failed.map((f) => <div key={f} style={{ padding: '4px 12px', color: 'var(--danger)' }} role="alert">{f}</div>)}
      {s.kind === 'ready' && s.hits.length === 0 && s.failed.length === 0 && <div className="muted" style={{ padding: '4px 12px' }} role="status">Nothing on the server matches “{text}”. Only open connections are searched.</div>}
      {s.kind === 'ready' && s.hits.map((h, i) => {
        const Icon = KIND_ICON[h.match.kind]
        return (
          <button key={`${i}:${h.connectionId}:${h.match.schema}:${h.match.name}:${h.match.column ?? ''}`} className="btn ghost match-row" style={{ display: 'flex', width: '100%', justifyContent: 'flex-start', gap: 8, height: 28 }}
            onClick={() => openObject(h.connectionId, h.match, false)} title={`${h.connectionName} · ${[h.match.catalog, h.match.schema].filter(Boolean).join('.')}`}>
            <Icon size={14} aria-hidden />
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{hitLabel(h)}</span>
            <span className="muted" style={{ fontSize: 11, marginLeft: 'auto', whiteSpace: 'nowrap' }}>{[h.match.catalog, h.match.schema].filter(Boolean).join('.')}</span>
          </button>
        )
      })}
      {s.kind === 'ready' && s.truncated && <div className="muted" style={{ padding: '4px 12px', fontSize: 11 }}>More matches exist. Type more to narrow them.</div>}
    </section>
  )
}
