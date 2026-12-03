// Number scales and formats shared by the chart renderers. Pure, so they are unit-tested.

/** Rounds a step up to 1, 2, 5 or 10 times a power of ten. */
function niceStep(raw: number): number {
  const pow = 10 ** Math.floor(Math.log10(raw))
  const f = raw / pow
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * pow
}

export type Ticks = { readonly min: number; readonly max: number; readonly values: readonly number[] }

/** About `count` round tick values covering [lo, hi]. `zero` forces the axis to include 0 (bars and areas). */
export function niceTicks(lo: number, hi: number, count: number, zero: boolean): Ticks {
  let min = zero ? Math.min(0, lo) : lo
  let max = zero ? Math.max(0, hi) : hi
  if (!(max > min)) { // a flat series: open the range around the value
    const pad = Math.abs(min) > 0 ? Math.abs(min) * 0.1 : 1
    min -= pad
    max += pad
    if (zero && lo >= 0) min = 0
  }
  const step = niceStep((max - min) / Math.max(1, count))
  const start = Math.floor(min / step) * step
  const end = Math.ceil(max / step) * step
  const values: number[] = []
  for (let v = start, i = 0; v <= end + step / 2 && i < 100; v += step, i++) values.push(Number(v.toPrecision(12)))
  return { min: start, max: end, values }
}

const compactFmt = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 })
/** Short form for axis ticks and labels: 1.2K, 3.4M. */
export const compact = (v: number): string => (Math.abs(v) < 1000 ? String(Number(v.toPrecision(6))) : compactFmt.format(v))

/** Full form for tooltips and the number tile. `decimals` pins the digits after the point. */
export function full(v: number, decimals?: number): string {
  return new Intl.NumberFormat('en', decimals === undefined ? { maximumFractionDigits: 6 } : { minimumFractionDigits: decimals, maximumFractionDigits: decimals }).format(v)
}

/** Axis label text cut to `max` characters. */
export const clip = (s: string, max: number): string => (s.length > max ? `${s.slice(0, Math.max(1, max - 1))}…` : s)

/** Every n-th index so that at most `fit` labels are drawn. */
export const labelStride = (count: number, fit: number): number => Math.max(1, Math.ceil(count / Math.max(1, fit)))
