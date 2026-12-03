import { useCallback, useEffect, useRef, useState } from 'react'
import { dashboardsApi, type ChartResult, type ParamValues } from '../../api/dashboards'
import { CoreError, ErrorCode } from '../../api/types'

/** One chart's state on screen. A new run keeps the previous result visible (dimmed) until the new one arrives. */
export type Run =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading'; readonly previous?: ChartResult }
  | { readonly kind: 'ok'; readonly result: ChartResult }
  | { readonly kind: 'error'; readonly error: Error; readonly previous?: ChartResult }

export const resultOf = (r: Run | undefined): ChartResult | undefined => (r?.kind === 'ok' ? r.result : r?.kind === 'loading' || r?.kind === 'error' ? r.previous : undefined)

const POOL = 3
let seq = 0
const newRunId = (): string => `run-${Date.now().toString(36)}-${++seq}`

/** Runs charts through the core (the Guard checks each one as a read) a few at a time, and cancels what is still running when asked or on unmount. */
export function useRuns() {
  const [runs, setRuns] = useState<Readonly<Record<string, Run>>>({})
  const live = useRef(new Map<string, { runId: string; abort: AbortController }>())
  const gone = useRef(false)

  const patch = useCallback((id: string, next: (prev: Run | undefined) => Run) => { if (!gone.current) setRuns((r) => ({ ...r, [id]: next(r[id]) })) }, [])

  const runOne = useCallback(async (chartId: string, params: ParamValues, refresh: boolean): Promise<void> => {
    live.current.get(chartId)?.abort.abort()
    const abort = new AbortController()
    const runId = newRunId()
    live.current.set(chartId, { runId, abort })
    patch(chartId, (p) => ({ kind: 'loading', ...(resultOf(p) ? { previous: resultOf(p) } : {}) }))
    try {
      const api = await dashboardsApi()
      const result = await api.runChart({ chartId, params, refresh, runId, signal: abort.signal })
      if (live.current.get(chartId)?.runId === runId) patch(chartId, () => ({ kind: 'ok', result }))
    } catch (e) {
      if (live.current.get(chartId)?.runId !== runId) return // a newer run took over
      const error = e instanceof Error ? e : new Error(String(e))
      const cancelled = error instanceof CoreError && error.code === ErrorCode.Cancelled
      patch(chartId, (p) => (cancelled && p?.kind === 'loading' ? (p.previous ? { kind: 'ok', result: p.previous } : { kind: 'idle' }) : { kind: 'error', error, ...(resultOf(p) ? { previous: resultOf(p) } : {}) }))
    } finally {
      if (live.current.get(chartId)?.runId === runId) live.current.delete(chartId)
    }
  }, [patch])

  const runAll = useCallback(async (ids: readonly string[], params: ParamValues, refresh: boolean): Promise<void> => {
    const queue = [...new Set(ids)]
    const worker = async (): Promise<void> => { for (let id = queue.shift(); id !== undefined; id = queue.shift()) await runOne(id, params, refresh) }
    await Promise.all(Array.from({ length: Math.min(POOL, queue.length) }, worker))
  }, [runOne])

  const cancelAll = useCallback(() => {
    void dashboardsApi().then((api) => { for (const { runId } of live.current.values()) void api.cancelRun(runId).catch(() => undefined) }).catch(() => undefined)
    for (const { abort } of live.current.values()) abort.abort()
  }, [])

  useEffect(() => {
    gone.current = false
    const map = live.current
    return () => {
      gone.current = true
      for (const { abort } of map.values()) abort.abort()
    }
  }, [])

  return { runs, runOne, runAll, cancelAll, busy: Object.values(runs).some((r) => r.kind === 'loading') }
}
