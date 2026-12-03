// Tunnel settings of a connection live in its options as `tunnel.kind` and `tunnel.<provider>.<setting>`
// (_architecture_docs/07-tunnel-architecture.md). This table is the UI's one list of them.
export type TunnelField = {
  readonly key: string
  readonly label: string
  readonly required?: boolean
  readonly input: 'text' | 'port' | 'bool' | { readonly choices: readonly string[] }
  readonly hint?: string
}
export type TunnelKind = { readonly id: string; readonly label: string; readonly fields: readonly TunnelField[]; readonly secretLabel?: string }

const text = (key: string, label: string, required = false, hint?: string): TunnelField => ({ key, label, required, input: 'text', hint })

export const TUNNEL_KINDS: readonly TunnelKind[] = [
  { id: 'ssh', label: 'SSH server (bastion)', secretLabel: 'SSH password or key passphrase', fields: [
    text('ssh.host', 'SSH host', true), { key: 'ssh.port', label: 'SSH port', input: 'port', hint: 'Default 22' }, text('ssh.user', 'SSH user', true),
    { key: 'ssh.auth', label: 'Login with', required: true, input: { choices: ['password', 'key', 'agent'] } }, text('ssh.keyFile', 'Private key file', false, 'Needed when logging in with a key'),
  ] },
  { id: 'aws-ssm', label: 'AWS Systems Manager', fields: [text('aws.instance', 'Instance id', true), text('aws.profile', 'AWS profile'), text('aws.region', 'Region')] },
  { id: 'azure-bastion', label: 'Azure Bastion', fields: [
    text('azure.bastion', 'Bastion name', true), text('azure.resourceGroup', 'Resource group', true), text('azure.subscription', 'Subscription'),
    text('azure.targetResourceId', 'Target VM resource id', false, 'Give this or the IP address, not both'), text('azure.targetIp', 'Target VM IP address'),
  ] },
  { id: 'gcp-iap', label: 'Google IAP', fields: [text('gcp.instance', 'VM instance', true), text('gcp.zone', 'Zone', true), text('gcp.project', 'Project'), { key: 'gcp.instancePort', label: 'Port on the VM', input: 'port' }] },
  { id: 'gcp-cloudsql', label: 'Google Cloud SQL proxy', fields: [text('gcp.instanceConnectionName', 'Instance connection name', true, 'project:region:instance'), { key: 'gcp.privateIp', label: 'Use the private IP', input: 'bool' }, { key: 'gcp.iamAuth', label: 'Use IAM login', input: 'bool' }] },
  { id: 'oci-bastion', label: 'Oracle Cloud Bastion', secretLabel: 'Key passphrase', fields: [
    text('oci.bastionId', 'Bastion id', true), text('oci.region', 'Region', true), text('oci.profile', 'Profile'), text('oci.publicKeyFile', 'Public key file', true), text('oci.privateKeyFile', 'Private key file', true),
    { key: 'oci.ttlSeconds', label: 'Session lifetime (seconds)', input: 'port' }, text('oci.bastionAddr', 'Bastion address'),
  ] },
]

export const kindOf = (id: string): TunnelKind | undefined => TUNNEL_KINDS.find((k) => k.id === id)

/** Database credentials fetched at connect time (`credential.kind` and `credential.<provider>.<setting>`); the default is the saved password. */
export const CREDENTIAL_KINDS: readonly { readonly id: string; readonly label: string; readonly fields: readonly TunnelField[] }[] = [
  { id: '', label: 'Password', fields: [] },
  { id: 'aws-rds-iam', label: 'AWS RDS IAM login', fields: [text('aws.profile', 'AWS profile'), text('aws.region', 'Region', false, 'Taken from an RDS host name when empty')] },
  { id: 'azure-entra', label: 'Azure Entra login', fields: [text('azure.subscription', 'Subscription'), text('azure.tenant', 'Tenant'), text('azure.resource', 'Resource', false, 'Empty uses the open-source databases resource')] },
]
export const credentialOf = (id: string) => CREDENTIAL_KINDS.find((k) => k.id === id)

/** The credential part of a saved connection's options, for the form. */
export function credentialFromOptions(o: Readonly<Record<string, string>>): { kind: string; values: Record<string, string> } {
  const values: Record<string, string> = {}
  for (const [k, v] of Object.entries(o)) if (k.startsWith('credential.') && k !== 'credential.kind') values[k.slice('credential.'.length)] = v
  const kind = o['credential.kind'] ?? ''
  return { kind: kind === 'password' ? '' : kind, values }
}

export function credentialOptions(kind: string, values: Readonly<Record<string, string>>): Record<string, string> {
  const def = credentialOf(kind)
  if (!def || kind === '') return {}
  const out: Record<string, string> = { 'credential.kind': kind }
  for (const f of def.fields) { const v = (values[f.key] ?? '').trim(); if (v !== '') out[`credential.${f.key}`] = v }
  return out
}

/** Driver options: whatever is not a tunnel or credential setting. */
export const driverOptions = (o: Readonly<Record<string, string>>): Record<string, string> => Object.fromEntries(Object.entries(o).filter(([k]) => !k.startsWith('tunnel.') && !k.startsWith('credential.')))

/** True when the tunnel settings differ from the saved ones (the core then refuses the saved tunnel password: contract F8). */
export function tunnelChanged(saved: Readonly<Record<string, string>>, kind: string, values: Readonly<Record<string, string>>): boolean {
  const now = optionsWithTunnel({}, kind, values)
  const was = Object.fromEntries(Object.entries(saved).filter(([k]) => k.startsWith('tunnel.')))
  const keys = new Set([...Object.keys(now), ...Object.keys(was)])
  return [...keys].some((k) => now[k] !== was[k])
}

/** The tunnel part of a saved connection's options, for the form. */
export function tunnelFromOptions(o: Readonly<Record<string, string>>): { kind: string; values: Record<string, string> } {
  const values: Record<string, string> = {}
  for (const [k, v] of Object.entries(o)) if (k.startsWith('tunnel.') && k !== 'tunnel.kind') values[k.slice('tunnel.'.length)] = v
  return { kind: o['tunnel.kind'] ?? '', values }
}

/** Options to save: the non-tunnel options stay as they were, the tunnel ones are rebuilt from the form. */
export function optionsWithTunnel(base: Readonly<Record<string, string>>, kind: string, values: Readonly<Record<string, string>>): Record<string, string> {
  const out: Record<string, string> = Object.fromEntries(Object.entries(base).filter(([k]) => !k.startsWith('tunnel.')))
  const def = kindOf(kind)
  if (!def) return out
  out['tunnel.kind'] = kind
  for (const f of def.fields) {
    const v = (values[f.key] ?? '').trim()
    if (v !== '') out[`tunnel.${f.key}`] = v
  }
  return out
}

/** Field errors by form key (`tunnel.<key>`); the core checks again and names the field if it disagrees. */
export function tunnelErrors(kind: string, values: Readonly<Record<string, string>>): Record<string, string> {
  const def = kindOf(kind)
  const errors: Record<string, string> = {}
  if (!def) return errors
  for (const f of def.fields) {
    const v = (values[f.key] ?? '').trim()
    if (f.required && v === '') errors[`tunnel.${f.key}`] = `Enter ${f.label.toLowerCase()}.`
    else if (f.input === 'port' && v !== '' && !(/^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535)) errors[`tunnel.${f.key}`] = `${f.label} must be a number from 1 to 65535.`
  }
  if (kind === 'ssh' && values['ssh.auth'] === 'key' && (values['ssh.keyFile'] ?? '').trim() === '') errors['tunnel.ssh.keyFile'] = 'Enter the private key file.'
  if (kind === 'azure-bastion' && ((values['azure.targetResourceId'] ?? '').trim() === '') === ((values['azure.targetIp'] ?? '').trim() === '')) errors['tunnel.azure.targetResourceId'] = 'Give the target VM as a resource id or an IP address, not both.'
  return errors
}
