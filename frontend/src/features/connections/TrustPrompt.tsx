import { useState } from 'react'

import { Dialog } from '../../components/Dialog'
import { errorMessage, type ConnectionId, type HostKey } from '../../api/types'
import { getApi } from '../../state/api'
import { useUi } from '../../state/ui'

/** Shows the fingerprint of an unknown SSH server and trusts it only when the person says so. */
export function TrustPrompt({ hostKey, connectionId, onTrusted }: { hostKey: HostKey; connectionId: ConnectionId | null; onTrusted: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const trust = async () => {
    setBusy(true)
    try { await getApi().trustHostKey({ connectionId: connectionId ?? undefined, host: hostKey.host, fingerprint: hostKey.fingerprint }); onTrusted() } catch (e) { setError(errorMessage(e)) } finally { setBusy(false) }
  }
  return (
    <section ref={(el) => { el?.scrollIntoView({ block: 'nearest' }) }} className="banner warn trust" aria-label="Unknown SSH server">
      <div>
        <strong>Trust this SSH server?</strong>
        <p>DBView has not connected to it before. Compare the fingerprint with the one your administrator gave you.</p>
        <dl>
          <dt>Host</dt><dd data-testid="trust-host">{hostKey.host}</dd>
          <dt>Key type</dt><dd data-testid="trust-type">{hostKey.keyType}</dd>
          <dt>Fingerprint</dt><dd className="mono" data-testid="trust-fingerprint">{hostKey.fingerprint}</dd>
        </dl>
        {error && <p className="field-error" role="alert">{error}</p>}
        <button className="btn primary" disabled={busy} onClick={() => void trust()}>Trust and continue</button>
      </div>
    </section>
  )
}

export function TrustDialog({ hostKey, connectionId, onTrusted }: { hostKey: HostKey; connectionId: ConnectionId | null; onTrusted: () => void }) {
  const close = useUi((s) => s.closeDialog)
  return (
    <Dialog title="Unknown SSH server" onClose={close} footer={<button className="btn" onClick={close}>Cancel</button>}>
      <TrustPrompt hostKey={hostKey} connectionId={connectionId} onTrusted={() => { close(); onTrusted() }} />
    </Dialog>
  )
}
