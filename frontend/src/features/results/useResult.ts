import { useSyncExternalStore } from 'react'
import type { ResultModel } from './resultModel'

/** Re-renders when the model changes (rows arrive, state changes). */
export function useResult(model: ResultModel): number {
  return useSyncExternalStore(model.subscribe, model.getVersion)
}

/** Re-renders when any of several models change. */
export function useResults(models: readonly ResultModel[]): number {
  return useSyncExternalStore(
    (fn) => { const offs = models.map((m) => m.subscribe(fn)); return () => offs.forEach((o) => o()) },
    () => models.reduce((a, m) => a + m.version, models.length),
  )
}
