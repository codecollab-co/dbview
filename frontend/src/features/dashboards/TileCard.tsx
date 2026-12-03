import { Download, Pencil, RefreshCw, Table2, Trash2 } from 'lucide-react'
import { useState } from 'react'
import type { Chart, Tile } from '../../api/dashboards'
import { CoreError } from '../../api/types'
import { Skeleton } from '../../components/States'
import { ChartBody, Message } from './ChartBody'
import { asOfText } from './params'
import { resultOf, type Run } from './useRuns'

type Props = {
  readonly tile: Tile
  readonly chart: Chart | undefined
  readonly run: Run | undefined
  readonly now: number
  readonly editing: boolean
  readonly chrome: boolean
  readonly onRefresh: () => void
  readonly onOpenChart: () => void
  readonly onPng: () => void
  readonly onRemove: () => void
  readonly onText: (text: string) => void
  readonly onHeadDown: (e: React.PointerEvent) => void
}

/** One tile: a chart with its title, as-of time and tools, or a note. Dragging starts on the title bar while editing. */
export function TileCard({ tile, chart, run, now, editing, chrome, onRefresh, onOpenChart, onPng, onRemove, onText, onHeadDown }: Props) {
  const [asTable, setAsTable] = useState(false)
  if (tile.kind === 'text') {
    return (
      <>
        <div className="tile-head" onPointerDown={editing ? onHeadDown : undefined} style={editing ? { cursor: 'grab' } : undefined}>
          <h3>Note</h3>
          {editing && <button className="btn ghost icon" aria-label="Remove this note" onClick={onRemove}><Trash2 size={14} aria-hidden /></button>}
        </div>
        {editing
          ? <textarea className="input tile-note" aria-label="Note text" style={{ flex: 1, resize: 'none', height: 'auto', margin: 6 }} value={tile.text} maxLength={8000} onChange={(e) => onText(e.target.value)} />
          : <div className="tile-note">{tile.text || <span className="muted">Empty note</span>}</div>}
      </>
    )
  }
  if (!chart) return <div className="tile-body"><Message error title="This chart was deleted." hint="Remove the tile." />{editing && <button className="btn" onClick={onRemove}>Remove</button>}</div>
  const result = resultOf(run)
  const loading = run?.kind === 'loading'
  const err = run?.kind === 'error' ? run.error : null
  return (
    <>
      <div className="tile-head" onPointerDown={editing ? onHeadDown : undefined} style={editing ? { cursor: 'grab' } : undefined}>
        <h3 title={chart.name}>{chart.name}</h3>
        {chrome && !editing && (
          <>
            <button className="btn ghost icon" aria-label={`Refresh ${chart.name}`} title="Refresh" disabled={loading} onClick={onRefresh}><RefreshCw size={14} aria-hidden /></button>
            <button className="btn ghost icon" aria-label={`${chart.name} as a table`} aria-pressed={asTable} title="Show as a table" onClick={() => setAsTable((v) => !v)}><Table2 size={14} aria-hidden /></button>
            <button className="btn ghost icon" aria-label={`Save ${chart.name} as an image`} title="Save as PNG" disabled={!result} onClick={onPng}><Download size={14} aria-hidden /></button>
            <button className="btn ghost icon" aria-label={`Edit chart ${chart.name}`} title="Edit the chart" onClick={onOpenChart}><Pencil size={14} aria-hidden /></button>
          </>
        )}
        {editing && <button className="btn ghost icon" aria-label={`Remove ${chart.name} from the dashboard`} title="Remove from the dashboard" onClick={onRemove}><Trash2 size={14} aria-hidden /></button>}
      </div>
      <div className={`tile-body ${loading && result ? 'stale' : ''}`} aria-busy={loading}>
        {result && <ChartBody chart={chart} result={result} asTable={asTable} />}
        {!result && loading && <Skeleton rows={3} />}
        {!result && !loading && !err && <Message title="Not loaded yet" hint="Use Refresh." />}
        {!result && err && <Message error title={err.message} {...(err instanceof CoreError && err.hint ? { hint: err.hint } : {})} />}
      </div>
      <div className="tile-foot">
        <span>{result ? asOfText(result, now) : ''}</span>
        {result?.truncated && <span role="status">Showing the first {result.rowLimit.toLocaleString()} rows.</span>}
        {err && result && <span role="alert" style={{ color: 'var(--danger)' }}>Refresh failed: {err.message}</span>}
      </div>
    </>
  )
}
