import { formatDuration, rowsLabel } from '../../lib/format'
import { useResults } from '../../features/results/useResult'
import { useConnections } from '../../state/connections'
import { useConsoles } from '../../state/consoles'
import { useCurrentConnectionId } from '../../state/currentConnection'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { useRegistry } from '../registry'

export const ENV_LABEL = { dev: 'Development', test: 'Test', prod: 'Production' } as const
export const MODE_LABEL = { 'read-only': 'read-only', ask: 'writes need approval', full: 'full access' } as const

const num = (n: number): string => new Intl.NumberFormat('en', { maximumFractionDigits: 4 }).format(n)
/** "Count 4 · Sum 10 · Average 2.5" for the selected cells; sum and average only when the selection holds numbers. */
export function statsText(s: { readonly count: number; readonly sum?: number; readonly avg?: number }): string {
  return [`Count ${num(s.count)}`, ...(s.sum !== undefined ? [`Sum ${num(s.sum)}`] : []), ...(s.avg !== undefined ? [`Average ${num(s.avg)}`] : [])].join(' · ')
}

/** Connection (the active tab's, else the selected one, else the open one), environment, access mode, tunnel, the newest result, the selection statistics, and what other features put in the right-hand slots. */
export function StatusBar() {
  const { tabs, activeId } = useWorkspace()
  const conns = useConnections((s) => s.items)
  const tunnels = useConnections((s) => s.tunnels)
  const slots = useRegistry((s) => s.status)
  const stats = useUi((s) => s.selectionStats)
  const tab = tabs.find((t) => t.id === activeId)
  const connId = useCurrentConnectionId()
  const conn = conns.find((c) => c.id === connId)
  const run = useConsoles((s) => (tab ? s.byTab[tab.id] : undefined))
  useResults(run?.models ?? [])
  // The newest run's first result; a pinned older result is not what the user just ran.
  const m = run?.models.find((x) => !run.pinned.includes(x.id)) ?? run?.models[0]
  let result = ''
  if (m) {
    const st = m.state
    result = st.status === 'done' ? `${m.hasRows ? rowsLabel(m.rowCount) : `${st.rowsAffected ?? 0} affected`} · ${formatDuration(st.durationMs)}` : st.status === 'failed' ? 'failed' : st.status === 'cancelled' ? 'cancelled' : 'running'
  }
  const tunnel = conn ? tunnels[conn.id] : undefined
  return (
    <footer className="statusbar" aria-label="Status">
      {conn ? (
        <>
          <span data-testid="status-connection"><span className="dot" style={{ background: `var(--swatch-${conn.color})`, display: 'inline-block', marginRight: 6 }} aria-hidden />{conn.name}</span>
          <span className={`env ${conn.environment}`}>{ENV_LABEL[conn.environment]}</span>
          <span>{MODE_LABEL[conn.mode]}</span>
          {tunnel && tunnel.state !== 'closed' && <span title={tunnel.message || undefined}><span className={`tdot ${tunnel.state}`} role="img" aria-label={`Tunnel ${tunnel.state}`} /> tunnel {tunnel.state}</span>}
        </>
      ) : <span>{conns.length === 0 ? 'No connections yet' : 'No connection open'}</span>}
      <span style={{ flex: 1 }} />
      {stats && <span className="stats" data-testid="status-selection" aria-label="Selection statistics">{statsText(stats)}</span>}
      {result && <span role="status" data-testid="status-result">{result}</span>}
      {[...slots].sort((a, b) => a.order - b.order).map((s) => <s.Component key={s.id} />)}
    </footer>
  )
}
