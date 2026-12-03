import { z } from 'zod'
import { credentialFromOptions, credentialOptions, driverOptions, optionsWithTunnel, tunnelErrors, tunnelFromOptions } from './tunnel'
import { SWATCHES, type AccessMode, type Swatch, type ConnectionInput, type ConnectionSummary, type DatabaseType, type Environment, type TlsMode } from '../../api/types'

/** What the form holds while the user types: everything is text until it passes validation. */
export type ConnectionForm = {
  id: string
  name: string
  host: string
  port: string
  database: string
  user: string
  secret: string
  environment: Environment
  mode: AccessMode
  color: (typeof SWATCHES)[number]
  tls: TlsMode
  /** Driver options (not tunnel or credential settings); JDBC types accept an allow-list, the others none. */
  options: Record<string, string>
  /** Group id, '' for none. */
  groupId: string
  /** Credential kind id ('' is the saved password) and its settings without the `credential.` prefix. */
  credKind: string
  cred: Record<string, string>
  /** Tunnel kind id, or '' for no tunnel. */
  tunnelKind: string
  /** Tunnel settings keyed without the `tunnel.` prefix. */
  tunnel: Record<string, string>
  /** Write-only SSH password or key passphrase; sent with SetTunnelSecret, never read back. */
  tunnelSecret: string
}

const base = {
  name: z.string().trim().min(1, 'Give the connection a name.').max(200),
  environment: z.enum(['dev', 'test', 'prod']),
  mode: z.enum(['read-only', 'ask', 'full']),
  color: z.enum(SWATCHES),
  tls: z.enum(['disable', 'prefer', 'require', 'verify-full']),
  user: z.string().trim(),
  secret: z.string(),
  id: z.string(),
}
const network = z.object({
  ...base,
  host: z.string().trim().min(1, 'Enter the host name or address.'),
  port: z.string().regex(/^\d+$/, 'Port must be a number.').refine((p) => Number(p) >= 1 && Number(p) <= 65535, 'Port must be between 1 and 65535.'),
  database: z.string().trim(),
})
const file = z.object({ ...base, host: z.string(), port: z.string(), database: z.string().trim().min(1, 'Enter the database file path.') })

export type FormErrors = Partial<Record<keyof ConnectionForm | `tunnel.${string}`, string>>
export type Validated = { readonly ok: true; readonly value: ConnectionInput } | { readonly ok: false; readonly errors: FormErrors }

export function validate(form: ConnectionForm, type: DatabaseType): Validated {
  const r = (type.fileBased ? file : network).safeParse(form)
  if (!r.success) {
    const errors: FormErrors = {}
    for (const i of r.error.issues) { const k = i.path[0]; if (typeof k === 'string' && !(k in errors)) errors[k as keyof ConnectionForm] = i.message }
    return { ok: false, errors: { ...errors, ...tunnelErrors(type.fileBased ? '' : form.tunnelKind, form.tunnel) } }
  }
  const tunnelBad = tunnelErrors(type.fileBased ? '' : form.tunnelKind, form.tunnel)
  if (Object.keys(tunnelBad).length > 0) return { ok: false, errors: tunnelBad }
  const v = r.data
  return {
    ok: true,
    value: {
      ...(v.id ? { id: v.id as ConnectionInput['id'] } : {}),
      name: v.name, typeId: type.id, host: type.fileBased ? '' : v.host, port: type.fileBased ? null : Number(v.port),
      database: v.database, user: v.user, environment: v.environment, mode: v.mode, color: v.color, tls: v.tls,
      options: { ...optionsWithTunnel(form.options, type.fileBased ? '' : form.tunnelKind, form.tunnel), ...(type.fileBased ? {} : credentialOptions(form.credKind, form.cred)) },
      ...(v.secret ? { secret: v.secret } : {}),
      ...(form.groupId ? { groupId: form.groupId } : {}),
    },
  }
}

const COLOUR_ORDER = ['blue', 'green', 'teal', 'violet', 'orange', 'pink', 'amber', 'red'] as const satisfies readonly Swatch[]
/** First colour no saved connection uses yet, so new connections are told apart in the tree; cycles once all are taken. */
export const nextColor = (used: readonly Swatch[]): Swatch => COLOUR_ORDER.find((c) => !used.includes(c)) ?? COLOUR_ORDER[used.length % COLOUR_ORDER.length] ?? 'blue'

export const emptyForm = (type: DatabaseType, used: readonly Swatch[] = []): ConnectionForm => ({
  id: '', name: '', host: type.fileBased ? '' : 'localhost', port: type.defaultPort ? String(type.defaultPort) : '', database: '', user: '', secret: '',
  environment: 'dev', mode: 'read-only', color: nextColor(used), tls: 'prefer', options: {}, groupId: '', credKind: '', cred: {}, tunnelKind: '', tunnel: {}, tunnelSecret: '',
})

export const formOf = (c: ConnectionSummary): ConnectionForm => {
  const t = tunnelFromOptions(c.options)
  const cred = credentialFromOptions(c.options)
  return {
    id: c.id, name: c.name, host: c.host, port: c.port === null ? '' : String(c.port), database: c.database, user: c.user, secret: '',
    environment: c.environment, mode: c.mode, color: c.color, tls: c.tls, options: driverOptions(c.options), groupId: c.groupId, credKind: cred.kind, cred: cred.values, tunnelKind: t.kind, tunnel: t.values, tunnelSecret: '',
  }
}
