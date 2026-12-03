import { X } from 'lucide-react'
import type { Cell, ColumnInfo, Row } from '../../api/types'
import { gridText } from '../../lib/format'

const SHOW = 400

export type RowDetailProps = { columns: readonly ColumnInfo[]; row: Row | undefined; rowNumber: number | null; onOpen: (col: number) => void; onClose: () => void }

/** The focused row as a list of column and value, for rows too wide for the grid. */
export function RowDetail({ columns, row, rowNumber, onOpen, onClose }: RowDetailProps) {
  return (
    <aside className="rowdetail" aria-label="Row detail" data-testid="row-detail">
      <header>
        <strong>{rowNumber === null ? 'Row' : `Row ${rowNumber}`}</strong>
        <span style={{ flex: 1 }} />
        <button className="btn ghost icon" aria-label="Close row detail" onClick={onClose}><X size={14} /></button>
      </header>
      {!row ? <p className="muted pad">Select a cell to see its row here.</p> : (
        <dl>
          {columns.map((c, i) => {
            const cell: Cell | undefined = row[i]
            const text = cell ? gridText(cell) : ''
            return (
              <div key={c.name} className="rd-item">
                <dt>{c.name} <span className="muted">{c.typeName}</span></dt>
                <dd className={cell?.kind === 'null' ? 'muted' : ''}>
                  <button className="rd-value mono" title="Open the whole value" onClick={() => onOpen(i)}>{text.length > SHOW ? `${text.slice(0, SHOW)}…` : text}</button>
                </dd>
              </div>
            )
          })}
        </dl>
      )}
    </aside>
  )
}
