import type { ParamDef, ParamValue, ParamValues } from '../../api/dashboards'
import { isRange, PRESETS } from './params'

type Props = {
  readonly defs: readonly ParamDef[]
  readonly values: ParamValues
  readonly onChange: (name: string, value: ParamValue) => void
  readonly idPrefix?: string
}

/** One row of filters above the charts: a date range gets presets, the other types get the input that fits them. */
export function Filters({ defs, values, onChange, idPrefix = 'f' }: Props) {
  if (defs.length === 0) return null
  return (
    <form className="dash-filters" aria-label="Filters" onSubmit={(e) => e.preventDefault()}>
      {defs.map((d) => {
        const id = `${idPrefix}-${d.name}`
        const v = values[d.name]
        const label = d.label || d.name
        if (d.type === 'daterange') {
          const r = isRange(v) ? v : { from: '', to: '' }
          return (
            <div key={d.name} className="field" role="group" aria-label={label} style={{ flexDirection: 'row', alignItems: 'flex-end', gap: 8 }}>
              <div className="field"><label htmlFor={`${id}-from`}>{label}: from</label><input id={`${id}-from`} className="input" type="date" value={r.from} onChange={(e) => onChange(d.name, { ...r, from: e.target.value })} /></div>
              <div className="field"><label htmlFor={`${id}-to`}>to</label><input id={`${id}-to`} className="input" type="date" value={r.to} onChange={(e) => onChange(d.name, { ...r, to: e.target.value })} /></div>
              <div className="field">
                <label htmlFor={`${id}-preset`} className="sr-only">{label} preset</label>
                <select id={`${id}-preset`} className="input" value="" onChange={(e) => { const p = PRESETS.find((x) => x.id === e.target.value); if (p) onChange(d.name, p.range(new Date())) }}>
                  <option value="">Presets…</option>
                  {PRESETS.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                </select>
              </div>
              {r.from !== '' && r.to !== '' && r.from > r.to && <span className="field-error" role="alert">Start is after the end.</span>}
            </div>
          )
        }
        if (d.type === 'bool') {
          return <div key={d.name} className="field"><label htmlFor={id}>{label}</label><input id={id} type="checkbox" checked={v === true} onChange={(e) => onChange(d.name, e.target.checked)} /></div>
        }
        return (
          <div key={d.name} className="field">
            <label htmlFor={id}>{label}</label>
            <input id={id} className="input" type={d.type === 'number' ? 'number' : d.type === 'date' ? 'date' : 'text'} value={typeof v === 'string' || typeof v === 'number' ? String(v) : ''}
              onChange={(e) => onChange(d.name, d.type === 'number' ? (e.target.value === '' ? '' : Number(e.target.value)) : e.target.value)} />
          </div>
        )
      })}
    </form>
  )
}
