// Typed clients for what the generated bindings do not carry yet: the proxy settings (contract 3.20), the driver catalogue (3.19) and the
// runtime status behind "Copy MCP config" (TEMPORARY: the app API has no RuntimeService yet). Replace with the bindings when they are regenerated.
// Nothing here is on the fake adapter, so `Api.ext` is optional.
import type { CallFn } from './nav'

export type ProxyMode = 'off' | 'system' | 'manual'
/** The saved proxy (contract 3.20). `port` 0 means not set; the password is only ever `hasPassword`. `system` is what mode "system" would use. */
export type ProxyConfig = {
  readonly mode: ProxyMode
  readonly host: string
  readonly port: number
  readonly user: string
  /** Hosts that skip the proxy, separated by commas or spaces (`example.com`, `*.example.com`, `10.0.0.0/8`, `*`). */
  readonly bypass: string
  readonly hasPassword: boolean
  readonly system: { readonly http: string; readonly https: string; readonly noProxy: string }
}
/** A missing field keeps its saved value. `password` is write-only and never empty: remove it with `clearPassword`. */
export type ProxyInput = { readonly mode?: ProxyMode; readonly host?: string; readonly port?: number; readonly user?: string; readonly bypass?: string; readonly password?: string; readonly clearPassword?: boolean }
export type ProxyTestStage = 'ok' | 'proxy_unreachable' | 'proxy_auth' | 'proxy_refused' | 'target_failed'
/** A failed test is a normal answer with `ok: false`; nothing is saved by a test. */
export type ProxyTestResult = {
  readonly ok: boolean
  readonly stage: ProxyTestStage
  readonly message: string
  readonly mode: ProxyMode
  readonly proxy?: string
  readonly viaProxy: boolean
  readonly target: string
  readonly status?: number
  readonly durationMs: number
}

export type DriverState = 'ready' | 'driver_missing' | 'not_supported'
export type DriverFile = { readonly name: string; readonly size: number; readonly sha256: string }
/** One row of the driver catalogue (contract 3.19). `kind`: built in (`native`), speaks a native type's protocol (`compatible`) or needs a jar (`jdbc`). */
export type DriverEntry = {
  readonly id: string
  readonly name: string
  readonly category: string
  readonly kind: 'native' | 'compatible' | 'jdbc'
  readonly typeId?: string
  readonly license: string
  readonly state: DriverState
  readonly reason: string
  readonly canDownload: boolean
  readonly canUpload: boolean
  readonly files: readonly DriverFile[]
}
export type DriverList = { readonly folder: string; readonly items: readonly DriverEntry[] }

export type McpEndpoint = { readonly running: boolean; readonly url?: string }

export type ExtApi = {
  readonly getProxy: () => Promise<ProxyConfig>
  readonly setProxy: (input: ProxyInput) => Promise<ProxyConfig>
  readonly testProxy: (input: ProxyInput, target?: string) => Promise<ProxyTestResult>
  readonly listDrivers: () => Promise<DriverList>
  /** Queues a `driver-download` task and returns its id (follow it with `data.getTask`). The caller has shown its confirm dialog: the core needs `approved`. */
  readonly downloadDriver: (id: string) => Promise<{ readonly taskId: string }>
  readonly uploadDriver: (id: string, path: string, overwrite?: boolean) => Promise<void>
  /** Removes the jar files of a driver (all of them, or the one named). */
  readonly deleteDriver: (id: string, jar?: string) => Promise<void>
  readonly mcpEndpoint: () => Promise<McpEndpoint>
}

export function createExtApi(call: CallFn): ExtApi {
  return {
    getProxy: async () => (await call('SettingsService.GetProxy', {})) as ProxyConfig,
    setProxy: async (input) => (await call('SettingsService.SetProxy', input)) as ProxyConfig,
    testProxy: async (input, target) => (await call('SettingsService.TestProxy', { ...input, ...(target ? { target } : {}) })) as ProxyTestResult,
    listDrivers: async () => (await call('DriverService.List', {})) as DriverList,
    downloadDriver: async (id) => ({ taskId: ((await call('DriverService.Download', { id, approved: true })) as { id: string }).id }),
    uploadDriver: async (id, path, overwrite) => { await call('DriverService.Upload', { id, path, approved: true, ...(overwrite ? { overwrite: true } : {}) }) },
    deleteDriver: async (id, jar) => { await call('DriverService.Delete', { id, approved: true, ...(jar ? { jar } : {}) }) },
    mcpEndpoint: async () => {
      // The shape is the runtime's `Status` (backend/runtime/server.go): mcp: { serving, address }. The path `/mcp` is an assumption.
      const r = (await call('RuntimeService.Status', {})) as { mcp?: { serving?: boolean; address?: string } }
      const a = r.mcp?.address
      return { running: r.mcp?.serving === true && !!a, ...(a ? { url: /^[a-z]+:\/\//.test(a) ? a : `http://${a}/mcp` } : {}) }
    },
  }
}

/** The text copied by "Copy MCP config": the command for Claude Code and the table for Codex, both for the running endpoint. */
export function mcpConfigText(url: string): string {
  return [
    '# Claude Code',
    `claude mcp add --transport http dbview ${url}`,
    '',
    '# Codex (~/.codex/config.toml)',
    '[mcp_servers.dbview]',
    `url = "${url}"`,
    '',
  ].join('\n')
}
