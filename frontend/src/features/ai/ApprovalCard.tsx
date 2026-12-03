import { useApprovals } from '../../state/approvals'
import type { Approval } from '../../api/types'
import { escapeHidden, hasHidden } from '../../lib/visibleText'

const WHEN = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' })

/** One statement an agent wants to run. It runs only after the person presses Approve; nothing here decides on its own. */
export function ApprovalCard({ approval }: { approval: Approval }) {
  const decide = useApprovals((s) => s.decide)
  const waiting = approval.status === 'pending'
  return (
    <section className="approval" aria-label={`Approval request on ${escapeHidden(approval.connectionName)}`} data-status={approval.status}>
      <header>
        <strong>{escapeHidden(approval.connectionName)}</strong>
        <span className="muted">database {approval.database ? escapeHidden(approval.database) : '(default)'}, schema {approval.schema ? escapeHidden(approval.schema) : '(default)'}</span>
        <span className="badge">{approval.kind ?? 'write'}</span>
        <span className="muted">from {approval.caller || 'an agent'}</span>
      </header>
      <pre className="mono">{escapeHidden(approval.sql)}</pre>
      {hasHidden(approval.sql) && <p className="banner warn" role="status">{'This statement holds control or direction characters, shown as \\xNN or \\u{NNNN}. Check them before you approve.'}</p>}
      {approval.reason && <p className="muted">{approval.reason}</p>}
      {waiting ? (
        <footer>
          <button className="btn primary" onClick={() => void decide(approval.id, 'approve')}>Approve</button>
          <button className="btn" onClick={() => void decide(approval.id, 'reject')}>Reject</button>
          <span className="muted">Expires {WHEN.format(new Date(approval.expiresAt))}. Runs once, exactly as shown.</span>
        </footer>
      ) : <p role="status" className="approval-status">{approval.status === 'used' ? 'Approved and run' : approval.status[0]?.toUpperCase() + approval.status.slice(1)}</p>}
    </section>
  )
}
