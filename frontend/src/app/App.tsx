import { useEffect, useState } from 'react'
import { errorMessage, type Api } from '../api/types'
import { ErrorState, Skeleton } from '../components/States'
import { boot } from './boot'
import { installKeyHandler } from './keys'
import { Shell } from './shell/Shell'

type Boot = { readonly kind: 'booting' } | { readonly kind: 'ready' } | { readonly kind: 'failed'; readonly message: string }

export function App({ api }: { api: Api }) {
  const [state, setState] = useState<Boot>({ kind: 'booting' })
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let stop: (() => void) | undefined
    let live = true
    boot(api).then((s) => { if (live) { stop = s; setState({ kind: 'ready' }) } else s() }, (e: unknown) => { if (live) setState({ kind: 'failed', message: errorMessage(e) }) })
    return () => { live = false; stop?.() }
  }, [api, attempt])

  // Tells the core the first render happened (the window check in the contract, section 7).
  useEffect(() => {
    if (state.kind === 'ready') api.uiReady('dbview ui', document.body.innerText.slice(0, 2000)).catch((e: unknown) => console.warn('uiReady failed', e))
  }, [state.kind, api])

  useEffect(() => installKeyHandler(), [])

  if (state.kind === 'booting') return <div style={{ padding: 24 }}><Skeleton rows={5} /></div>
  if (state.kind === 'failed') return <ErrorState error={{ message: 'DBView could not start', hint: state.message }} onRetry={() => { setState({ kind: 'booting' }); setAttempt(attempt + 1) }} />
  return <Shell />
}

