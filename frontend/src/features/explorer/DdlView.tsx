import { Copy, RefreshCw, SquareTerminal } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { DdlText } from '../../api/nav'
import { isCoreError, errorMessage, type ConnectionId, type CoreError, type ObjectRef } from '../../api/types'
import type { ViewProps } from '../../app/registry'
import { ErrorState, Skeleton } from '../../components/States'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { refFromParams } from './explorerActions'
import { SqlViewer } from '../editor/SqlViewer'
import { useSession } from './useSession'

type Load = { readonly kind: 'loading' } | { readonly kind: 'error'; readonly error: CoreError | { readonly message: string; readonly hint?: string } } | { readonly kind: 'ready'; readonly ddl: DdlText }

/** The definition text of one object, read-only: copy it or take it to a console. Unsupported kinds show the core's own message. */
export function DdlSource({ connectionId, reference }: { connectionId: ConnectionId | null; reference: ObjectRef }) {
  const [attempt, setAttempt] = useState(0)
  const session = useSession(connectionId, attempt)
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const toast = useUi((s) => s.toast)
  const newConsole = useWorkspace((s) => s.newConsole)
  const sessionId = session.kind === 'ready' ? session.sessionId : null
  useEffect(() => {
    if (session.kind === 'error') { setLoad({ kind: 'error', error: { message: 'Could not open the connection', hint: session.message } }); return }
    if (!sessionId) return
    let live = true
    setLoad({ kind: 'loading' })
    getApi().nav.getDdl(sessionId, reference).then((ddl) => { if (live) setLoad({ kind: 'ready', ddl }) }, (e: unknown) => { if (live) setLoad({ kind: 'error', error: isCoreError(e) ? e : { message: errorMessage(e) } }) })
    return () => { live = false }
  }, [sessionId, session.kind, reference, attempt])
  if (load.kind === 'loading') return <Skeleton rows={6} />
  if (load.kind === 'error') return <ErrorState error={load.error} onRetry={() => setAttempt(attempt + 1)} />
  const { sql, source } = load.ddl
  return (
    <div className="ddl-view">
      <div className="ddl-bar">
        <span className="muted">{source === 'server' ? 'As the server writes it' : 'Rebuilt from the catalog, so it may differ from the original statement'}</span>
        <span style={{ display: 'flex', gap: 4 }}>
          <button className="btn" onClick={() => { void navigator.clipboard.writeText(sql).then(() => toast('Copied the DDL'), () => toast('Could not copy', 'danger')) }}><Copy size={14} aria-hidden /> Copy</button>
          <button className="btn" disabled={!connectionId} onClick={() => newConsole(connectionId, sql)}><SquareTerminal size={14} aria-hidden /> Open in console</button>
          <button className="btn ghost icon" aria-label="Reload the DDL" title="Reload" onClick={() => setAttempt(attempt + 1)}><RefreshCw size={14} /></button>
        </span>
      </div>
      <SqlViewer value={sql} label={`DDL of ${reference.name}`} testId="ddl-text" />
    </div>
  )
}

export function DdlView({ tab }: ViewProps) {
  const reference = useMemo(() => refFromParams(tab.params), [tab.params])
  return <div className="view-pane"><h2 className="view-title">{reference.name} <span className="muted">· {reference.kind.replace('_', ' ')} DDL</span></h2><DdlSource connectionId={tab.connectionId} reference={reference} /></div>
}
