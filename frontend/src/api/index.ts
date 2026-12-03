import type { Api } from './types'
import { createCoreApi, toCoreError } from './core'

/**
 * Picks the Api once at start-up.
 * - e2e build (`vite --mode e2e`): the HTTP adapter, or the in-memory fake with `?api=fake`.
 * - dev server: the fake unless `?api=http`.
 * - production (the desktop window): the Wails bindings. The branches below are statically
 *   known, so the production bundle holds neither the HTTP transport nor the fake.
 */
export async function selectApi(search: string = window.location.search): Promise<Api> {
  if (import.meta.env.MODE === 'e2e' || import.meta.env.DEV) {
    const choice = new URLSearchParams(search).get('api')
    const wantFake = choice === 'fake' || (choice === null && import.meta.env.DEV && import.meta.env.MODE !== 'e2e')
    if (wantFake) return (await import('./fake')).createFakeApi({ persist: true })
    const { httpTransport } = await import('./http')
    return createCoreApi(httpTransport(import.meta.env.VITE_DBVIEW_E2E_URL ?? window.location.origin))
  }
  const { createWailsTransport } = await import('./wails')
  return createCoreApi(createWailsTransport(toCoreError))
}
