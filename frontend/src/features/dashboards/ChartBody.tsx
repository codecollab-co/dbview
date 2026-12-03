import type { ChartDraft, ChartResult } from '../../api/dashboards'
import { CartesianChart, HeatChart, Legend, NumberView, PieChart, ScatterChart, TableView } from './charts'
import { legendItems, shape, type Shaped } from './model'
import { useSize, type Size } from './useSize'

export type ChartLike = Pick<ChartDraft, 'name' | 'type' | 'mapping' | 'options'>
/** Draws the shaped chart at an exact size (the PNG export renders it at a fixed size, off screen). */
/** `forImage` makes the number and table kinds draw as SVG, which the PNG export needs. */
export function Plot({ m, chart, size, forImage = false }: { m: Shaped; chart: ChartLike; size: Size; forImage?: boolean }) {
  const o = chart.options
  const name = chart.name.trim() || 'Chart'
  switch (m.kind) {
    case 'cartesian': return <CartesianChart m={m} o={o} size={size} title={name} />
    case 'pie': return <PieChart m={m} o={o} size={size} title={name} />
    case 'scatter': return <ScatterChart m={m} o={o} size={size} title={name} />
    case 'heatmap': return <HeatChart m={m} o={o} size={size} title={name} />
    case 'number': return <NumberView m={m} o={o} {...(forImage ? { size } : {})} />
    case 'table': return <TableView m={m} o={o} {...(forImage ? { size } : {})} />
    case 'invalid': return null
  }
}

export function Message({ title, hint, error }: { title: string; hint?: string; error?: boolean }) {
  return <div className={`viz-msg ${error ? 'err' : ''}`} role={error ? 'alert' : 'status'}><strong>{title}</strong>{hint && <span>{hint}</span>}</div>
}

/** A chart for a result: the legend, the plot and the notes. `asTable` shows the plain table instead (a table view always exists). */
export function ChartBody({ chart, result, asTable = false }: { chart: ChartLike; result: ChartResult; asTable?: boolean }) {
  const [box, size] = useSize<HTMLDivElement>()
  const m = shape(chart, result)
  if (m.kind === 'invalid') return <Message error title={m.message} hint="Open the chart and map the columns again." />
  if (result.rows.length === 0) return <Message title="No rows" hint="The query returned nothing for these filters." />
  if (asTable) {
    const t = shape({ ...chart, type: 'table', mapping: {} }, result)
    return t.kind === 'table' ? <TableView m={t} o={chart.options} /> : null
  }
  const items = legendItems(m, chart.options.palette)
  const pos = chart.options.legend ?? 'bottom'
  const show = items.length > 0 && pos !== 'none'
  const notes = 'notes' in m ? m.notes : []
  return (
    <div className={`viz-wrap ${show && pos === 'right' ? 'side' : ''}`}>
      {show && pos === 'top' && <Legend items={items} position="top" />}
      <div className="viz-plot" ref={box}>
        <Plot m={m} chart={chart} size={size} />
      </div>
      {show && pos !== 'top' && <Legend items={items} position={pos === 'right' ? 'right' : 'bottom'} />}
      {(notes.length > 0 || result.warnings.length > 0) && <p className="muted" style={{ margin: 0, fontSize: 11, padding: '2px 6px' }}>{[...notes, ...result.warnings].join(' ')}</p>}
    </div>
  )
}
