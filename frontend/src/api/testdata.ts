// TEMPORARY typed client for TestDataService (contract 3.18, _design_docs/09-e2e-adapter-contract.md).
// `make bindings` has not run for this service yet. The orchestrator regenerates the bindings, then swaps the types below for
// bindings/github.com/codecollab-co/dbview/core/testdata and deletes this file's copies; the calls stay as they are (the Wails transport finds
// `TestDataService.*` in the generated modules by name).
import { toCoreError, type Transport } from './core'
import { toTask, type Task } from './data'

export const GENERATORS = [
  'auto', 'skip', 'const', 'sequence', 'int', 'decimal', 'float', 'bool', 'text', 'word', 'sentence', 'name', 'firstName', 'lastName', 'username', 'email', 'phone',
  'city', 'country', 'address', 'url', 'ip', 'uuid', 'date', 'timestamp', 'time', 'json', 'bytes', 'enum', 'fk',
] as const
export type Generator = (typeof GENERATORS)[number]

export type ColumnRule = { readonly column: string; readonly generator?: Generator; readonly min?: string; readonly max?: string; readonly values?: readonly string[]; readonly value?: string; readonly nullRatio?: number }
export type GenerateRequest = {
  readonly connectionId: string
  readonly database?: string
  readonly schema?: string
  readonly table: string
  /** 1 to 1,000,000. */
  readonly rows: number
  readonly seed?: number
  readonly nullRatio?: number
  readonly columns?: readonly ColumnRule[]
  readonly approved?: boolean
}
export type PreviewColumn = { readonly name: string; readonly type: string; readonly generator: string; readonly nullable: boolean; readonly unique: boolean; readonly note?: string }
export type Preview = {
  readonly seed: number
  readonly rows: number
  readonly columns: readonly PreviewColumn[]
  readonly sample: readonly (readonly (string | null)[])[]
  readonly skipped: readonly { readonly column: string; readonly reason: string }[]
  readonly warnings: readonly string[]
}
export type GenerateResult = { readonly rows: number; readonly written: number; readonly seed: number; readonly mode: 'copy' | 'insert'; readonly columns: readonly string[]; readonly warnings: readonly string[] }

export type TestDataApi = {
  readonly preview: (req: GenerateRequest) => Promise<Preview>
  readonly generate: (req: GenerateRequest) => Promise<Task>
}

export function createTestDataApi(t: Transport): TestDataApi {
  const call = (method: string, req: object): Promise<unknown> => t.call(`TestDataService.${method}`, req)
  return {
    preview: async (req) => (await call('Preview', req)) as Preview,
    generate: async (req) => toTask((await call('Generate', req)) as Parameters<typeof toTask>[0]),
  }
}

let shared: Promise<TestDataApi> | null = null
/** The one client of this window; it picks the transport like `erDiffApi` does. */
export function testDataApi(): Promise<TestDataApi> {
  shared ??= (async () => {
    if (import.meta.env.MODE === 'e2e' || import.meta.env.DEV) {
      const { httpTransport } = await import('./http')
      return createTestDataApi(httpTransport(import.meta.env.VITE_DBVIEW_E2E_URL ?? window.location.origin))
    }
    const { createWailsTransport } = await import('./wails')
    return createTestDataApi(createWailsTransport(toCoreError))
  })()
  return shared
}
