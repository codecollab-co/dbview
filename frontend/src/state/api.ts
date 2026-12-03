import type { Api } from '../api/types'

let current: Api | null = null
/** The one Api of this window, set at start-up (or by a test). */
export function setApi(api: Api): void { current = api }
export function getApi(): Api {
  if (!current) throw new Error('Api not set: call setApi() at start-up')
  return current
}
