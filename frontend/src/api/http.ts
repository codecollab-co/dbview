// Test-only transport: JSON over HTTP plus server-sent events (the e2e adapter, contract section 6).
import { CoreError, ErrorCode } from './types'
import { toCoreError, type Transport } from './core'

export function httpTransport(base: string): Transport {
  return {
    name: 'http',
    async call(method, request, signal) {
      let res: Response
      try {
        res = await fetch(`${base}/rpc/${method}`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(request), signal })
      } catch (e) {
        if (e instanceof DOMException && e.name === 'AbortError') throw e
        throw new CoreError({ code: ErrorCode.Internal, message: 'Cannot reach the core', hint: 'Is the app running?', retryable: true })
      }
      const body: unknown = await res.json().catch(() => null)
      if (!res.ok) {
        const err = typeof body === 'object' && body !== null && 'error' in body ? body.error : null
        if (err && typeof err === 'object' && 'code' in err && 'message' in err) throw toCoreError(err as Parameters<typeof toCoreError>[0])
        throw new CoreError({ code: ErrorCode.Internal, message: `Unexpected response (${res.status})` })
      }
      return body
    },
    subscribe(names, handler) {
      const es = new EventSource(`${base}/events?names=${names.join(',')}`)
      for (const n of names) es.addEventListener(n, (ev) => handler(n, JSON.parse((ev as MessageEvent<string>).data)))
      return () => es.close()
    },
  }
}
