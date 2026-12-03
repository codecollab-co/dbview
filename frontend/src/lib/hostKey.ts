import { isCoreError, type HostKey } from '../api/types'

/** An unknown SSH server is refused with nextAction trust_host_key and detail "<host:port> <key type> <fingerprint>" (contract 3.2). */
export function hostKeyOf(e: unknown): HostKey | null {
  if (!isCoreError(e) || e.nextAction !== 'trust_host_key') return null
  const [host, keyType, fingerprint] = (e.detail ?? '').trim().split(/\s+/)
  return host && keyType && fingerprint?.startsWith('SHA256:') ? { host, keyType, fingerprint } : null
}
