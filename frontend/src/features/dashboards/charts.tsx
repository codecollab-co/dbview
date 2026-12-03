// SVG renderers for the chart types. Own code, no chart library: the marks follow the dataviz skill (thin marks, 4 px
// rounded data ends on the baseline, 2 px surface gaps, recessive grid, a legend for two or more series, one tooltip
// with every series at the hovered position, a keyboard path). Colours are CSS variables from styles/dashboards.css.
import { useMemo, useState } from 'react'
import type { ChartOptions } from '../../api/dashboards'
import { axisLabels, heatStep, label as cellLabel, slotColor, type Cartesian, type HeatModel, type NumberModel, type Pie, type ScatterModel, type Series, type TableModel } from './model'
import { clip, compact, full, labelStride, niceTicks } from './scale'
import type { Size } from './useSize'

type Opts = ChartOptions
type TipRow = { readonly color?: string; readonly name: string; readonly value: string }
export type Tip = { readonly x: number; readonly y: number; readonly title: string; readonly rows: readonly TipRow[] }

const fmt = (v: number | null, o: Opts): string => (v === null ? '—' : `${o.prefix ?? ''}${full(v, o.decimals)}${o.suffix ?? ''}`)
const short = (v: number, o: Opts): string => `${o.prefix ?? ''}${compact(v)}${o.suffix ?? ''}`
const CHAR = 6.4 // average glyph width of the 11 px UI font

export function TipBox({ tip, size }: { tip: Tip | null; size: Size }) {
  if (!tip) return null
  const left = tip.x > size.w * 0.6 ? undefined : tip.x + 12
  const right = tip.x > size.w * 0.6 ? size.w - tip.x + 12 : undefined
  return (
    <div className="viz-tip" role="status" style={{ top: Math.max(0, Math.min(tip.y, size.h - 60)), left, right }}>
      <strong>{tip.title}</strong>
      {tip.rows.map((r) => (
        <div className="row" key={r.name}>{r.color && <span className="key" style={{ background: r.color }} aria-hidden />}<span>{r.name}</span><b>{r.value}</b></div>
      ))}
    </div>
  )
}

export function Legend({ items, position }: { items: readonly { name: string; color: string }[]; position: 'bottom' | 'right' | 'top' }) {
  return (
    <ul className={`viz-legend ${position === 'right' ? 'right' : ''}`} aria-label="Legend" style={{ listStyle: 'none', margin: 0 }}>
      {items.map((it) => <li key={it.name}><span><i style={{ background: it.color }} aria-hidden />{it.name}</span></li>)}
    </ul>
  )
}

function barPath(x: number, y: number, w: number, h: number, r: number, up: boolean): string {
  const k = Math.max(0, Math.min(r, w / 2, h))
  return up
    ? `M${x},${y + h}V${y + k}Q${x},${y} ${x + k},${y}H${x + w - k}Q${x + w},${y} ${x + w},${y + k}V${y + h}Z`
    : `M${x},${y}V${y + h - k}Q${x},${y + h} ${x + k},${y + h}H${x + w - k}Q${x + w},${y + h} ${x + w},${y + h - k}V${y}Z`
}

function linePath(pts: readonly (readonly [number, number] | null)[], smooth: boolean): string {
  let d = ''
  let prev: readonly [number, number] | null = null
  for (const p of pts) {
    if (!p) { prev = null; continue }
    if (!prev) d += `M${p[0]},${p[1]}`
    else if (smooth) { const mx = (prev[0] + p[0]) / 2; d += `C${mx},${prev[1]} ${mx},${p[1]} ${p[0]},${p[1]}` }
    else d += `L${p[0]},${p[1]}`
    prev = p
  }
  return d
}

type Axis = { readonly ticks: ReturnType<typeof niceTicks>; readonly pos: (v: number) => number }
function axisFor(values: readonly number[], height: number, top: number, zero: boolean): Axis {
  const lo = values.length ? Math.min(...values) : 0
  const hi = values.length ? Math.max(...values) : 1
  const ticks = niceTicks(lo, hi, Math.max(2, Math.floor(height / 44)), zero)
  const span = ticks.max - ticks.min || 1
  return { ticks, pos: (v) => top + height - ((v - ticks.min) / span) * height }
}

export function CartesianChart({ m, o, size, title }: { m: Cartesian; o: Opts; size: Size; title: string }) {
  const [active, setActive] = useState<number | null>(null)
  const [tip, setTip] = useState<Tip | null>(null)
  const n = m.categories.length
  const names = useMemo(() => axisLabels(m.categories), [m.categories])
  const stacked = m.stacked && m.type !== 'line'
  const right = m.series.some((s) => s.axis === 'right')
  const leftSeries = m.series.filter((s) => s.axis === 'left')
  const rightSeries = m.series.filter((s) => s.axis === 'right')

  // Stacked totals decide the left axis range; otherwise every value does.
  const stack = useMemo(() => {
    const base: number[][] = m.series.map(() => [])
    const top: number[][] = m.series.map(() => [])
    for (let i = 0; i < n; i++) {
      let pos = 0
      let neg = 0
      m.series.forEach((s, si) => {
        const v = s.values[i] ?? 0
        if (!stacked) { base[si]?.push(0); top[si]?.push(v); return }
        if (v >= 0) { base[si]?.push(pos); pos += v; top[si]?.push(pos) } else { base[si]?.push(neg); neg += v; top[si]?.push(neg) }
      })
    }
    return { base, top }
  }, [m.series, n, stacked])

  const valuesOf = (list: readonly Series[]): number[] => list.flatMap((s) => (stacked ? (stack.top[m.series.indexOf(s)] ?? []).concat(stack.base[m.series.indexOf(s)] ?? []) : s.values.filter((v): v is number => v !== null)))
  const zero = m.type !== 'line'
  const tickW = (a: Axis) => Math.max(...a.ticks.values.map((v) => short(v, o).length)) * CHAR + 10
  const mt = 10
  const mb = 22 + (o.xTitle ? 14 : 0)
  const ph = Math.max(10, size.h - mt - mb)
  const L = axisFor(valuesOf(leftSeries), ph, mt, zero)
  const R = axisFor(valuesOf(rightSeries), ph, mt, zero)
  const ml = tickW(L) + (o.yTitle ? 14 : 0)
  const mr = right ? tickW(R) + 4 : 10
  const pw = Math.max(10, size.w - ml - mr)
  const band = pw / Math.max(1, n)
  const cx = (i: number) => ml + band * (i + 0.5)
  const axisOf = (s: Series) => (s.axis === 'right' ? R : L)
  const stride = labelStride(n, Math.floor(pw / (Math.min(12, Math.max(1, ...names.map((s) => s.length))) * CHAR + 14)))
  const xLabelMax = Math.max(3, Math.floor((band * stride) / CHAR) - 1)

  const showAt = (i: number, py: number) => {
    setActive(i)
    const cat = m.categories[i] ?? ''
    setTip({ x: cx(i), y: py, title: cat, rows: m.series.map((s) => ({ color: slotColor(o.palette, s.slot), name: s.axis === 'right' ? `${s.name} (right axis)` : s.name, value: fmt(s.values[i] ?? null, o) })) })
  }
  const clear = () => { setActive(null); setTip(null) }
  const onMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect()
    const i = Math.floor((e.clientX - r.left - ml) / band)
    if (i >= 0 && i < n) showAt(i, e.clientY - r.top + 8)
    else clear()
  }
  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') { clear(); return }
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : e.key === 'Home' ? -n : e.key === 'End' ? n : 0
    if (step === 0) return
    e.preventDefault()
    showAt(Math.max(0, Math.min(n - 1, (active ?? (step > 0 ? -1 : n)) + step)), mt + 12)
  }

  const barW = Math.max(2, (band * 0.72 - (stacked ? 0 : (leftSeries.length + rightSeries.length - 1) * 2)) / (stacked ? 1 : Math.max(1, m.series.length)))
  const labelOk = Boolean(o.labels) && n * m.series.length <= 30

  return (
    <>
      <svg className="viz" role="img" tabIndex={0} aria-label={`${title}: ${m.type} chart, ${n} categories, ${m.series.map((s) => s.name).join(', ')}. Use the arrow keys to read each value.`}
        width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`} onPointerMove={onMove} onPointerLeave={clear} onKeyDown={onKey} onBlur={clear}>
        {L.ticks.values.map((v) => (
          <g key={v}><line className="grid" x1={ml} x2={ml + pw} y1={L.pos(v)} y2={L.pos(v)} /><text x={ml - 6} y={L.pos(v) + 4} textAnchor="end">{short(v, o)}</text></g>
        ))}
        {right && R.ticks.values.map((v) => <text key={`r${v}`} x={ml + pw + 6} y={R.pos(v) + 4}>{short(v, o)}</text>)}
        <line className="axis" x1={ml} x2={ml + pw} y1={L.pos(Math.max(0, L.ticks.min))} y2={L.pos(Math.max(0, L.ticks.min))} />
        {active !== null && <rect className="hit" x={ml + band * active} y={mt} width={band} height={ph} style={{ fill: 'var(--selection)', opacity: 0.6 }} />}
        {m.categories.map((c, i) => (i % stride === 0 ? <text key={i} x={cx(i)} y={size.h - mb + 14} textAnchor="middle">{clip(names[i] ?? c, xLabelMax)}</text> : null))}
        {o.xTitle && <text className="ink" x={ml + pw / 2} y={size.h - 3} textAnchor="middle">{o.xTitle}</text>}
        {o.yTitle && <text className="ink" transform={`translate(11,${mt + ph / 2}) rotate(-90)`} textAnchor="middle">{o.yTitle}</text>}

        {m.type === 'bar' && m.series.map((s, si) => {
          const a = axisOf(s)
          const slotIdx = stacked ? 0 : si
          const groupW = stacked ? barW : barW * m.series.length + (m.series.length - 1) * 2
          return s.values.map((v, i) => {
            if (v === null) return null
            const y0 = a.pos(stacked ? (stack.base[si]?.[i] ?? 0) : 0)
            const y1 = a.pos(stacked ? (stack.top[si]?.[i] ?? 0) : v)
            const x = cx(i) - groupW / 2 + slotIdx * (barW + 2)
            const up = (stacked ? (stack.top[si]?.[i] ?? 0) >= (stack.base[si]?.[i] ?? 0) : v >= 0)
            const h = Math.max(1, Math.abs(y1 - y0) - (stacked ? 2 : 0))
            const y = up ? Math.min(y0, y1) : Math.min(y0, y1) + (stacked ? 2 : 0)
            return (
              <g key={`${si}-${i}`}>
                <path className="mark" d={stacked ? `M${x},${y}h${barW}v${h}h${-barW}Z` : barPath(x, y, barW, h, 4, up)} fill={slotColor(o.palette, s.slot)} />
                {labelOk && <text className="ink" x={x + barW / 2} y={up ? y - 4 : y + h + 12} textAnchor="middle" fontSize={10}>{short(v, o)}</text>}
              </g>
            )
          })
        })}

        {m.type !== 'bar' && [...m.series].reverse().map((s) => {
          const si = m.series.indexOf(s)
          const a = axisOf(s)
          const color = slotColor(o.palette, s.slot)
          const pts = s.values.map((v, i) => (v === null ? null : ([cx(i), a.pos(stacked ? (stack.top[si]?.[i] ?? 0) : v)] as const)))
          const d = linePath(pts, Boolean(o.smooth))
          const base = a.pos(Math.max(0, a.ticks.min))
          const first = pts.find((p) => p) ?? null
          const last = [...pts].reverse().find((p) => p) ?? null
          return (
            <g key={si}>
              {m.type === 'area' && first && last && !pts.includes(null) && <path d={`${d}L${last[0]},${stacked ? a.pos(stack.base[si]?.[n - 1] ?? 0) : base}${stacked ? [...pts].reverse().map((p, k) => `L${p?.[0] ?? 0},${a.pos(stack.base[si]?.[n - 1 - k] ?? 0)}`).join('') : `L${first[0]},${base}`}Z`} fill={color} opacity={0.22} />}
              <path d={d} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
              {n <= 40 && pts.map((p, i) => (p ? <circle key={i} className="mark" cx={p[0]} cy={p[1]} r={active === i ? 5 : 3.5} fill={color} stroke="var(--surface)" strokeWidth={2} /> : null))}
              {labelOk && pts.map((p, i) => (p ? <text key={`l${i}`} className="ink" x={p[0]} y={p[1] - 8} textAnchor="middle" fontSize={10}>{short(s.values[i] ?? 0, o)}</text> : null))}
            </g>
          )
        })}
        {active !== null && m.type !== 'bar' && <line className="axis" x1={cx(active)} x2={cx(active)} y1={mt} y2={mt + ph} />}
      </svg>
      <TipBox tip={tip} size={size} />
    </>
  )
}

export function PieChart({ m, o, size, title }: { m: Pie; o: Opts; size: Size; title: string }) {
  const [tip, setTip] = useState<Tip | null>(null)
  const [on, setOn] = useState<number | null>(null)
  const cx = size.w / 2
  const cy = size.h / 2
  const R = Math.max(10, Math.min(size.w, size.h) / 2 - (o.labels ? 26 : 8))
  const r0 = m.donut ? R * 0.6 : 0
  const arcs = m.slices.map((s, i) => {
    const before = m.slices.slice(0, i).reduce((sum, x) => sum + x.value, 0)
    const sweep = (v: number) => (m.total > 0 ? (v / m.total) * Math.PI * 2 : 0)
    return { s, a0: -Math.PI / 2 + sweep(before), a1: -Math.PI / 2 + sweep(before + s.value) }
  })
  const pt = (r: number, ang: number) => `${cx + r * Math.cos(ang)},${cy + r * Math.sin(ang)}`
  const path = (a0: number, a1: number) => {
    if (a1 - a0 >= Math.PI * 2 - 1e-6) { // one slice: two half arcs
      return `M${pt(R, a0)}A${R},${R} 0 1 1 ${pt(R, a0 + Math.PI)}A${R},${R} 0 1 1 ${pt(R, a0)}${r0 > 0 ? `M${pt(r0, a0)}A${r0},${r0} 0 1 0 ${pt(r0, a0 + Math.PI)}A${r0},${r0} 0 1 0 ${pt(r0, a0)}` : ''}Z`
    }
    const big = a1 - a0 > Math.PI ? 1 : 0
    return `M${pt(R, a0)}A${R},${R} 0 ${big} 1 ${pt(R, a1)}${r0 > 0 ? `L${pt(r0, a1)}A${r0},${r0} 0 ${big} 0 ${pt(r0, a0)}` : `L${cx},${cy}`}Z`
  }
  const show = (i: number, x: number, y: number) => {
    const s = m.slices[i]
    if (!s) return
    setOn(i)
    setTip({ x, y, title: s.label, rows: [{ color: slotColor(o.palette, s.slot), name: 'Value', value: fmt(s.value, o) }, { name: 'Share', value: `${((s.value / m.total) * 100).toFixed(1)}%` }] })
  }
  const clear = () => { setOn(null); setTip(null) }
  return (
    <>
      <svg className="viz" role="img" tabIndex={0} aria-label={`${title}: ${m.donut ? 'donut' : 'pie'} chart, ${m.slices.map((s) => `${s.label} ${((s.value / m.total) * 100).toFixed(0)}%`).join(', ')}`}
        width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`} onBlur={clear}
        onKeyDown={(e) => { if (e.key === 'Escape') clear(); const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0; if (d) { e.preventDefault(); const i = ((on ?? (d > 0 ? -1 : 0)) + d + m.slices.length) % m.slices.length; show(i, cx, 12) } }}>
        {arcs.map(({ s, a0, a1 }, i) => (
          <path key={s.label} className={`mark ${on === i ? 'on' : ''}`} d={path(a0, a1)} fill={slotColor(o.palette, s.slot)} stroke="var(--surface)" strokeWidth={2}
            onPointerMove={(e) => { const r = e.currentTarget.ownerSVGElement?.getBoundingClientRect(); show(i, e.clientX - (r?.left ?? 0), e.clientY - (r?.top ?? 0) + 8) }} onPointerLeave={clear} />
        ))}
        {m.donut && <text className="ink" x={cx} y={cy + 5} textAnchor="middle" fontSize={16} fontWeight={600}>{short(m.total, o)}</text>}
        {o.labels && arcs.map(({ s: sl, a0, a1 }) => (a1 - a0 > 0.18 ? <text key={`t${sl.label}`} className="ink" x={cx + (R + 12) * Math.cos((a0 + a1) / 2)} y={cy + (R + 12) * Math.sin((a0 + a1) / 2) + 4} textAnchor={Math.cos((a0 + a1) / 2) >= 0 ? 'start' : 'end'} fontSize={11}>{`${((sl.value / m.total) * 100).toFixed(0)}%`}</text> : null))}
      </svg>
      <TipBox tip={tip} size={size} />
    </>
  )
}

export function ScatterChart({ m, o, size, title }: { m: ScatterModel; o: Opts; size: Size; title: string }) {
  const [tip, setTip] = useState<Tip | null>(null)
  const [on, setOn] = useState<number | null>(null)
  const mt = 10
  const mb = 24 + (o.xTitle ? 14 : 0)
  const ph = Math.max(10, size.h - mt - mb)
  const Y = axisFor(m.dots.map((d) => d.y), ph, mt, false)
  const ml = Math.max(...Y.ticks.values.map((v) => short(v, o).length)) * CHAR + 12 + (o.yTitle ? 14 : 0)
  const pw = Math.max(10, size.w - ml - 12)
  const xv = m.dots.length > 0 ? m.dots.map((d) => d.x) : [0, 1]
  const xs = niceTicks(Math.min(...xv), Math.max(...xv), Math.max(2, Math.floor(pw / 80)), false)
  const px = (v: number) => ml + ((v - xs.min) / (xs.max - xs.min || 1)) * pw
  const nearest = (mx: number, my: number): number | null => {
    let best: number | null = null
    let bd = 24 * 24 // the hit area of a point is 24 px around it
    m.dots.forEach((d, i) => { const dd = (px(d.x) - mx) ** 2 + (Y.pos(d.y) - my) ** 2; if (dd < bd) { bd = dd; best = i } })
    return best
  }
  const show = (i: number | null) => {
    const d = i === null ? undefined : m.dots[i]
    if (!d) { setOn(null); setTip(null); return }
    setOn(i)
    setTip({ x: px(d.x), y: Y.pos(d.y) + 8, title: m.series[d.series] ?? `${m.yName} by ${m.xName}`, rows: [{ name: m.xName, value: fmt(d.x, o) }, { name: m.yName, value: fmt(d.y, o) }] })
  }
  return (
    <>
      <svg className="viz" role="img" tabIndex={0} aria-label={`${title}: scatter chart of ${m.yName} against ${m.xName}, ${m.dots.length} points`} width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`}
        onPointerMove={(e) => { const r = e.currentTarget.getBoundingClientRect(); show(nearest(e.clientX - r.left, e.clientY - r.top)) }} onPointerLeave={() => show(null)} onBlur={() => show(null)}
        onKeyDown={(e) => { if (e.key === 'Escape') show(null); const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0; if (d && m.dots.length) { e.preventDefault(); show(((on ?? (d > 0 ? -1 : 0)) + d + m.dots.length) % m.dots.length) } }}>
        {Y.ticks.values.map((v) => <g key={v}><line className="grid" x1={ml} x2={ml + pw} y1={Y.pos(v)} y2={Y.pos(v)} /><text x={ml - 6} y={Y.pos(v) + 4} textAnchor="end">{short(v, o)}</text></g>)}
        {xs.values.map((v) => <text key={v} x={px(v)} y={size.h - mb + 14} textAnchor="middle">{short(v, o)}</text>)}
        <line className="axis" x1={ml} x2={ml + pw} y1={mt + ph} y2={mt + ph} />
        {o.xTitle && <text className="ink" x={ml + pw / 2} y={size.h - 3} textAnchor="middle">{o.xTitle}</text>}
        {o.yTitle && <text className="ink" transform={`translate(11,${mt + ph / 2}) rotate(-90)`} textAnchor="middle">{o.yTitle}</text>}
        {m.dots.map((d, i) => <circle key={i} className="mark" cx={px(d.x)} cy={Y.pos(d.y)} r={on === i ? 6 : 4} fill={slotColor(o.palette, d.series)} stroke="var(--surface)" strokeWidth={2} />)}
      </svg>
      <TipBox tip={tip} size={size} />
    </>
  )
}

const HEAT = ['var(--viz-seq-1)', 'var(--viz-seq-2)', 'var(--viz-seq-3)', 'var(--viz-seq-4)', 'var(--viz-seq-5)']

export function HeatChart({ m, o, size, title }: { m: HeatModel; o: Opts; size: Size; title: string }) {
  const [tip, setTip] = useState<Tip | null>(null)
  const [on, setOn] = useState<[number, number] | null>(null)
  const xl = useMemo(() => axisLabels(m.xs), [m.xs])
  const yl = useMemo(() => axisLabels(m.ys), [m.ys])
  const ml = Math.min(140, Math.max(...yl.map((y) => y.length)) * CHAR + 10)
  const mt = 6
  const mb = 22
  const keyH = 18
  const pw = Math.max(10, size.w - ml - 8)
  const ph = Math.max(10, size.h - mt - mb - keyH)
  const cw = pw / Math.max(1, m.xs.length)
  const ch = ph / Math.max(1, m.ys.length)
  const sx = labelStride(m.xs.length, Math.floor(pw / (Math.min(12, Math.max(1, ...xl.map((s) => s.length))) * CHAR + 10)))
  const sy = labelStride(m.ys.length, Math.floor(ph / 16))
  const show = (xi: number, yi: number) => {
    setOn([xi, yi])
    setTip({ x: ml + cw * (xi + 0.5), y: mt + ch * (yi + 1) + 6, title: `${m.xs[xi] ?? ''} × ${m.ys[yi] ?? ''}`, rows: [{ name: m.valueName, value: fmt(m.cells[yi]?.[xi] ?? null, o) }] })
  }
  const clear = () => { setOn(null); setTip(null) }
  return (
    <>
      <svg className="viz" role="img" tabIndex={0} aria-label={`${title}: heatmap of ${m.valueName}, ${m.xs.length} by ${m.ys.length} cells, from ${full(m.min)} to ${full(m.max)}`} width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`}
        onPointerLeave={clear} onBlur={clear}
        onKeyDown={(e) => {
          if (e.key === 'Escape') { clear(); return }
          const dx = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
          const dy = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0
          if (!dx && !dy) return
          e.preventDefault()
          const [x, y] = on ?? [0, 0]
          show(Math.max(0, Math.min(m.xs.length - 1, x + (on ? dx : 0))), Math.max(0, Math.min(m.ys.length - 1, y + (on ? dy : 0))))
        }}>
        {m.ys.map((y, yi) => (yi % sy === 0 ? <text key={y} x={ml - 6} y={mt + ch * (yi + 0.5) + 4} textAnchor="end">{clip(yl[yi] ?? y, 20)}</text> : null))}
        {m.xs.map((x, xi) => (xi % sx === 0 ? <text key={x} x={ml + cw * (xi + 0.5)} y={mt + ph + 14} textAnchor="middle">{clip(xl[xi] ?? x, Math.max(3, Math.floor(cw * sx / CHAR) - 1))}</text> : null))}
        {m.cells.map((row, yi) => row.map((v, xi) => (
          <g key={`${xi}-${yi}`}>
            <rect className="mark" x={ml + cw * xi + 1} y={mt + ch * yi + 1} width={Math.max(1, cw - 2)} height={Math.max(1, ch - 2)} rx={2} fill={v === null ? 'var(--raised)' : HEAT[heatStep(v, m.min, m.max)]}
              stroke={on?.[0] === xi && on[1] === yi ? 'var(--text)' : 'none'} strokeWidth={2} onPointerMove={() => show(xi, yi)} />
            {o.labels && v !== null && cw > 34 && ch > 16 && <text x={ml + cw * (xi + 0.5)} y={mt + ch * (yi + 0.5) + 4} textAnchor="middle" fontSize={10} style={{ fill: `var(--viz-seq-ink-${heatStep(v, m.min, m.max) + 1})` }}>{short(v, o)}</text>}
          </g>
        )))}
        <g transform={`translate(${ml},${size.h - 12})`}>
          <text x={0} y={0} fontSize={10}>{short(m.min, o)}</text>
          {HEAT.map((c, i) => <rect key={c} x={34 + i * 22} y={-9} width={20} height={8} rx={2} fill={c} />)}
          <text x={34 + 5 * 22 + 4} y={0} fontSize={10}>{short(m.max, o)}</text>
        </g>
      </svg>
      <TipBox tip={tip} size={size} />
    </>
  )
}

export function NumberView({ m, o, size }: { m: NumberModel; o: Opts; size?: Size }) {
  const text = m.value === null ? '—' : `${o.prefix ?? ''}${full(m.value, o.decimals)}${o.suffix ?? ''}`
  if (size) { // the exported image
    return <svg className="viz" width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`}><text className="ink" x={size.w / 2} y={size.h / 2} textAnchor="middle" fontSize={Math.min(44, size.w / Math.max(3, text.length) * 1.6)} fontWeight={600}>{text}</text><text x={size.w / 2} y={size.h / 2 + 22} textAnchor="middle">{m.label}</text></svg>
  }
  return <div className="viz-number" role="img" aria-label={`${m.label}: ${text}`}><strong>{text}</strong><span>{m.label}</span></div>
}

const MAX_TABLE_ROWS = 500
export function TableView({ m, o, size }: { m: TableModel; o: Opts; size?: Size }) {
  const cell = (v: unknown): string => (v === null || v === undefined ? 'NULL' : typeof v === 'number' ? full(v, o.decimals) : cellLabel(v as never))
  if (size) {
    const rows = m.rows.slice(0, Math.max(1, Math.floor(size.h / 16) - 1))
    const cw = size.w / Math.max(1, m.columns.length)
    return (
      <svg className="viz" width={size.w} height={size.h} viewBox={`0 0 ${size.w} ${size.h}`}>
        {m.columns.map((c, i) => <text key={c + i} className="ink" x={m.numeric[i] ? (i + 1) * cw - 6 : i * cw + 6} y={12} textAnchor={m.numeric[i] ? 'end' : 'start'} fontWeight={600}>{clip(c, Math.floor(cw / CHAR))}</text>)}
        {rows.map((r, ri) => r.map((v, ci) => <text key={`${ri}-${ci}`} x={m.numeric[ci] ? (ci + 1) * cw - 6 : ci * cw + 6} y={30 + ri * 16} textAnchor={m.numeric[ci] ? 'end' : 'start'}>{clip(cell(v), Math.floor(cw / CHAR))}</text>))}
      </svg>
    )
  }
  const shown = m.rows.slice(0, MAX_TABLE_ROWS)
  return (
    <div className="viz-table" tabIndex={0} role="region" aria-label="Table">
      <table>
        <thead><tr>{m.columns.map((c, i) => <th key={c + i} scope="col" className={m.numeric[i] ? 'num' : undefined}>{c}</th>)}</tr></thead>
        <tbody>{shown.map((r, ri) => <tr key={ri}>{r.map((v, ci) => <td key={ci} className={m.numeric[ci] ? 'num' : undefined} title={cell(v)}>{cell(v)}</td>)}</tr>)}</tbody>
      </table>
      {m.rows.length > MAX_TABLE_ROWS && <p className="muted" style={{ padding: 8 }}>Showing the first {MAX_TABLE_ROWS} of {m.rows.length} rows.</p>}
    </div>
  )
}
