import { AlertTriangle } from 'lucide-react'
import type { ImportResult } from './model'

/** The outcome of an import: counts, the cast report (what each column became and how many values did not fit), warnings. */
export function ImportReport({ r }: { r: ImportResult }) {
  const failed = r.casts.reduce((n, c) => n + c.failed, 0)
  return (
    <div data-testid="import-report">
      <dl className="kv">
        <dt>Read</dt><dd>{r.rows.toLocaleString('en-US')}</dd>
        <dt>Written</dt><dd>{r.dryRun ? '0 (dry run, nothing was changed)' : r.written.toLocaleString('en-US')}</dd>
        <dt>Skipped (already there)</dt><dd>{r.skipped.toLocaleString('en-US')}</dd>
        <dt>Rejected</dt><dd>{r.bad.toLocaleString('en-US')}{r.rejectsPath ? <> · <span className="mono">{r.rejectsPath}</span></> : ''}</dd>
        <dt>Mode</dt><dd>{r.mode === 'copy' ? 'bulk (COPY)' : r.mode || 'insert'}</dd>
        {r.created && <><dt>Table</dt><dd>created</dd></>}
      </dl>
      {r.casts.length > 0 && (
        <table className="grid-table" aria-label="Cast report">
          <thead><tr><th>File column</th><th>Table column</th><th>Type</th><th>Empty</th><th>Did not convert</th></tr></thead>
          <tbody>{r.casts.map((c) => <tr key={`${c.column}>${c.target}`}><td>{c.column}</td><td>{c.target}</td><td>{c.type}</td><td>{c.nulls}</td><td>{c.failed > 0 ? <strong>{c.failed}{c.example ? ` (for example ${c.example})` : ''}</strong> : '0'}</td></tr>)}</tbody>
        </table>
      )}
      {failed > 0 && <p className="banner warn"><AlertTriangle size={14} aria-hidden /> {failed.toLocaleString('en-US')} value{failed === 1 ? '' : 's'} did not convert to the column type.</p>}
      {r.warnings.map((w) => <p key={w} className="banner warn">{w}</p>)}
    </div>
  )
}
