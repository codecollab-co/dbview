// The desktop transport of the UI contract (_design_docs/09-e2e-adapter-contract.md, section 1).
// Written by the app-api agent next to http.ts: same shape, so createCoreApi works over either.
// Wire it in index.ts with: createCoreApi(createWailsTransport(toCoreError)).
import { Events, type CancellablePromise } from '@wailsio/runtime'
import * as services from '../bindings/github.com/codecollab-co/dbview/internal/app/api'

/** The error body of the contract (section 4). */
export type WireError = {
  readonly code: string
  readonly message: string
  readonly detail?: string
  readonly hint?: string
  readonly nextAction?: string
  readonly risk?: string
  readonly retryable?: boolean
  readonly requestId?: string
}

export type WailsTransport = {
  readonly name: 'wails'
  readonly call: (method: string, request: object, signal?: AbortSignal) => Promise<unknown>
  readonly subscribe: (names: readonly string[], handler: (name: string, payload: unknown) => void) => () => void
}

type Bound = (request: object) => CancellablePromise<unknown>

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null
}

/** Finds the generated function for "Service.Method"; the generated modules are the only list of methods. */
function lookup(method: string): Bound | null {
  const [service, name] = method.split('.')
  const mod = Object.entries(services).find(([k]) => k === service)?.[1]
  if (!isRecord(mod)) return null
  const fn = Object.entries(mod).find(([k]) => k === name)?.[1]
  // One boundary cast: every generated function takes one request object and returns a cancellable promise.
  return typeof fn === 'function' ? (fn as Bound) : null
}

export function isWireError(v: unknown): v is WireError {
  return isRecord(v) && typeof v['code'] === 'string' && typeof v['message'] === 'string'
}

/** Pulls the contract error body out of whatever a rejected Wails call threw (it is the error's `cause`). */
export function wireErrorOf(e: unknown): WireError | null {
  if (!(e instanceof Error)) return null
  const cause: unknown = e.cause
  if (isWireError(cause)) return cause
  if (typeof cause === 'string') {
    try {
      const parsed: unknown = JSON.parse(cause)
      if (isWireError(parsed)) return parsed
    } catch {
      return null
    }
  }
  return null
}

/**
 * `toError` turns the contract error body into the UI's own error class. Anything that is not a
 * contract error (a lost bridge, a missing method) is rethrown unchanged.
 */
export function createWailsTransport(toError: (body: WireError) => Error): WailsTransport {
  return {
    name: 'wails',
    async call(method, request, signal) {
      const fn = lookup(method)
      if (!fn) throw toError({ code: 'NOT_FOUND', message: `No method ${method}.` })
      const pending = fn(request)
      const abort = () => pending.cancel()
      signal?.addEventListener('abort', abort, { once: true })
      try {
        return await pending
      } catch (e) {
        const body = wireErrorOf(e)
        throw body ? toError(body) : e
      } finally {
        signal?.removeEventListener('abort', abort)
      }
    },
    subscribe(names, handler) {
      const offs = names.map((n) => Events.On(n, (ev) => handler(n, ev.data)))
      return () => {
        for (const off of offs) off()
      }
    },
  }
}
