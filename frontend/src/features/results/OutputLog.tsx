import { outputRow, type OutputStatus } from './outputRows'
import type { ResultModel } from './resultModel'

const STATUS_TEXT: Readonly<Record<OutputStatus, string>> = { waiting: 'Waiting', running: 'Running', done: 'Done', failed: 'Failed', cancelled: 'Cancelled' }

/** One row per statement of the last run. A row opens that statement's result tab. */
export function OutputLog({ models, onOpen }: { models: readonly ResultModel[]; onOpen: (id: string) => void }) {
  return (
    <div className="outlog">
      <table aria-label="Output log">
        <thead><tr><th scope="col">#</th><th scope="col">Statement</th><th scope="col">Status</th><th scope="col">Rows</th><th scope="col">Time</th><th scope="col">Error</th></tr></thead>
        <tbody>
          {models.map((m) => {
            const r = outputRow(m)
            return (
              <tr key={r.id} data-status={r.status} onClick={() => onOpen(r.id)}>
                <td>{r.index}</td>
                <td className="outlog-sql"><button className="btn ghost" title={r.sql} aria-label={`Open the result of statement ${r.index}: ${r.sql}`} onClick={(e) => { e.stopPropagation(); onOpen(r.id) }}>{r.sql}</button></td>
                <td><span className={`outlog-status ${r.status}`}>{STATUS_TEXT[r.status]}</span></td>
                <td>{r.rows}</td>
                <td>{r.time}</td>
                <td className="outlog-err" title={r.error}>{r.error}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
