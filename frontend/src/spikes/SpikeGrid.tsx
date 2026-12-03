// Spike B: 1,000,000 fake rows through the same path as a real result (fake core -> ResultModel -> canvas grid).
// Dev and e2e builds only. Measurements are exposed on window.__spike for Playwright.
import { useEffect, useRef, useState } from 'react'
import { createFakeApi } from '../api/fake'

import { DataGrid } from '../features/grid/DataGrid'
import type { ResultModel } from '../features/results/resultModel'
import { useResult } from '../features/results/useResult'
import { applyTheme } from '../lib/tokens'
import { setApi } from '../state/api'
import { useConsoles } from '../state/consoles'
import { startEventRouter } from '../state/events'

export type SpikeResult = { readonly drawMsP50: number; readonly drawMsP95: number; readonly drawMsMax: number; readonly frames: number; readonly longFramesOver16ms: number; readonly rows: number; readonly scrolledTo: number }
declare global { interface Window { __spike?: { ready: boolean; run: () => Promise<SpikeResult>; model: () => ResultModel | undefined } } }

const pct = (xs: number[], p: number): number => { const s = [...xs].sort((a, b) => a - b); return s[Math.min(s.length - 1, Math.floor(s.length * p))] ?? 0 }

export function SpikeGrid() {
  const [model, setModel] = useState<ResultModel>()
  const draws = useRef<number[]>([])
  useEffect(() => {
    const api = createFakeApi()
    setApi(api)
    const stop = startEventRouter()
    // A connection is needed only to open a session in the fake.
    void (async () => {
      const c = await api.saveConnection({ name: 'spike', typeId: 'postgres', host: 'x', port: 1, database: '', user: '', environment: 'dev', mode: 'full', color: 'blue', tls: 'prefer' })
      await useConsoles.getState().run('spike', c.id, 'select * from big_table', { mode: 'streamed' })
      setModel(useConsoles.getState().byTab['spike']?.models[0])
    })()
    return stop
  }, [])
  useEffect(() => {
    window.__spike = {
      ready: Boolean(model), model: () => model,
      run: async () => {
        const el = document.querySelector<HTMLElement>('[role="grid"]')
        if (!el || !model) throw new Error('grid not ready')
        draws.current = []
        const frames: number[] = []
        let last = performance.now()
        let alive = true
        const tick = (t: number) => { frames.push(t - last); last = t; if (alive) requestAnimationFrame(tick) }
        requestAnimationFrame(tick)
        const max = el.scrollHeight - el.clientHeight
        // scroll from top to bottom in 600 steps, then jump back to the middle and up
        for (let i = 0; i <= 600; i++) { el.scrollTop = (max * i) / 600; await new Promise((r) => requestAnimationFrame(r)) }
        for (let i = 600; i >= 0; i -= 3) { el.scrollTop = (max * i) / 600; await new Promise((r) => requestAnimationFrame(r)) }
        alive = false
        const d = draws.current
        return { drawMsP50: pct(d, 0.5), drawMsP95: pct(d, 0.95), drawMsMax: Math.max(0, ...d), frames: frames.length, longFramesOver16ms: frames.filter((f) => f > 17).length, rows: model.rowCount, scrolledTo: Math.round(max) }
      },
    }
  }, [model])
  return (
    <div style={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
      <div className="toolbar">
        <strong>Spike B: 1,000,000 rows</strong>
        <button className="btn" onClick={() => applyTheme('light')}>Light</button>
        <button className="btn" onClick={() => applyTheme('dark')}>Dark</button>
      </div>
      {model ? <SpikeBody model={model} onDraw={(ms) => draws.current.push(ms)} /> : <div className="state">Preparing…</div>}
    </div>
  )
}

function SpikeBody({ model, onDraw }: { model: ResultModel; onDraw: (ms: number) => void }) {
  const version = useResult(model)
  return (
    <>
      <span data-testid="spike-count" className="muted" style={{ padding: 4 }}>{model.rowCount.toLocaleString('en-US')} rows</span>
      <DataGrid label="Spike result" columns={model.columns} rowCount={model.rowCount} version={version} getRow={(i) => model.getRow(i)} ensureRange={(f, c) => model.ensureRange(f, c)} onDrawMs={onDraw} />
    </>
  )
}
