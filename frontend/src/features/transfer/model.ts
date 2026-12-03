// Pure logic of the export and import wizards: option forms, the requests they become, and the checks before Start.
import type { tr } from '../../api/data'
import type { AccessMode } from '../../api/types'

export type FormatId = 'csv' | 'tsv' | 'json' | 'jsonl' | 'sql' | 'markdown' | 'xlsx'
export type FormatInfo = { readonly id: FormatId; readonly label: string; readonly ext: string; readonly delimited: boolean }
export const FORMATS: readonly FormatInfo[] = [
  { id: 'csv', label: 'CSV (comma separated)', ext: 'csv', delimited: true },
  { id: 'tsv', label: 'TSV (tab separated)', ext: 'tsv', delimited: true },
  { id: 'json', label: 'JSON (one array)', ext: 'json', delimited: false },
  { id: 'jsonl', label: 'JSON Lines (one object a line)', ext: 'jsonl', delimited: false },
  { id: 'sql', label: 'SQL INSERT statements', ext: 'sql', delimited: false },
  { id: 'markdown', label: 'Markdown table', ext: 'md', delimited: false },
  { id: 'xlsx', label: 'Excel workbook (xlsx)', ext: 'xlsx', delimited: false },
]
export const formatInfo = (id: FormatId): FormatInfo => FORMATS.find((f) => f.id === id) ?? FORMATS[0] as FormatInfo
export const ENCODINGS = ['utf-8', 'utf-8-bom', 'utf-16le', 'utf-16be', 'windows-1252', 'iso-8859-1'] as const
/** The read side also guesses; the empty value means "detect". */
export const READ_ENCODINGS = ['', ...ENCODINGS] as const

export type ExportForm = {
  readonly format: FormatId
  readonly gzip: boolean
  readonly path: string
  readonly delimiter: string
  readonly quote: string
  readonly header: boolean
  readonly nullText: string
  readonly encoding: string
  /** Empty means every column. */
  readonly columns: readonly string[]
  readonly limit: string
  readonly batchSize: string
  readonly includeDdl: boolean
  readonly targetTable: string
  readonly crlf: boolean
  readonly quoteAll: boolean
  /** The CSV-injection guard: a cell that starts with = + - @ gets a leading quote. On by default. */
  readonly safePrefix: boolean
  readonly overwrite: boolean
}

export const defaultExportForm = (): ExportForm => ({
  format: 'csv', gzip: false, path: '', delimiter: '', quote: '', header: true, nullText: '', encoding: 'utf-8', columns: [], limit: '', batchSize: '', includeDdl: false, targetTable: '',
  crlf: false, quoteAll: false, safePrefix: true, overwrite: false,
})

/** "orders.csv", "orders.csv.gz": the name to suggest in the destination box. */
export const suggestFileName = (base: string, form: Pick<ExportForm, 'format' | 'gzip'>): string => {
  const safe = base.replace(/[^\w.-]+/g, '_').replace(/^_+|_+$/g, '') || 'export'
  return `${safe}.${formatInfo(form.format).ext}${form.gzip ? '.gz' : ''}`
}

/** Swaps the extension of a typed path when the format or gzip choice changes, leaving the folder and base name alone. */
export function withExtension(path: string, form: Pick<ExportForm, 'format' | 'gzip'>): string {
  if (path.trim() === '') return path
  const stripped = path.replace(/\.gz$/i, '').replace(/\.(csv|tsv|json|jsonl|sql|md|xlsx)$/i, '')
  return `${stripped}.${formatInfo(form.format).ext}${form.gzip ? '.gz' : ''}`
}

const posInt = (s: string): number | undefined => (/^\d+$/.test(s.trim()) && Number(s) > 0 ? Number(s) : undefined)

export type FormIssue = { readonly field: string; readonly text: string }

export function exportIssues(f: ExportForm): readonly FormIssue[] {
  const out: FormIssue[] = []
  if (f.path.trim() === '') out.push({ field: 'path', text: 'Choose where to write the file.' })
  if (f.limit.trim() !== '' && posInt(f.limit) === undefined) out.push({ field: 'limit', text: 'The row limit must be a whole number above zero.' })
  if (f.batchSize.trim() !== '' && posInt(f.batchSize) === undefined) out.push({ field: 'batchSize', text: 'The batch size must be a whole number above zero.' })
  if (formatInfo(f.format).delimited && [...f.delimiter].length > 1 && f.delimiter !== '\\t') out.push({ field: 'delimiter', text: 'The delimiter is one character (or \\t for a tab).' })
  if ([...f.quote].length > 1) out.push({ field: 'quote', text: 'The quote is one character.' })
  return out
}

/** Only what differs from the core's defaults is sent, so a default stays the core's decision. */
export function exportOptions(f: ExportForm): tr.ExportOptions {
  const o: tr.ExportOptions = {}
  const delimited = formatInfo(f.format).delimited
  if (delimited && f.delimiter !== '') o.delimiter = f.delimiter === '\\t' ? '\t' : f.delimiter
  if (delimited && f.quote !== '') o.quote = f.quote
  if (delimited || f.format === 'xlsx') { if (!f.header) o.noHeader = true }
  if (delimited && f.nullText !== '') o.nullText = f.nullText
  if (f.encoding !== '' && f.encoding !== 'utf-8' && f.format !== 'xlsx') o.encoding = f.encoding
  if (f.columns.length > 0) o.columns = [...f.columns]
  const limit = posInt(f.limit); if (limit) o.limit = limit
  if (f.gzip) o.gzip = true
  if (delimited && f.crlf) o.crlf = true
  if (delimited && f.quoteAll) o.quoteAll = true
  if ((delimited || f.format === 'xlsx') && !f.safePrefix) o.noSafePrefix = true
  if (f.format === 'sql') {
    const batch = posInt(f.batchSize); if (batch) o.batchSize = batch
    if (f.includeDdl) o.includeDdl = true
    if (f.targetTable.trim() !== '') o.targetTable = f.targetTable.trim()
  }
  if (f.overwrite) o.overwrite = true
  return o
}

export type ImportForm = {
  readonly path: string
  /** Empty: from the file name. */
  readonly format: '' | FormatId
  readonly delimiter: string
  readonly quote: string
  readonly header: 'auto' | 'yes' | 'no'
  readonly encoding: string
  readonly nullText: string
  readonly sheet: string
  readonly policy: 'error' | 'skip' | 'update' | 'replace'
  readonly keys: readonly string[]
  readonly onError: 'stop' | 'skip'
  readonly bulk: boolean
  readonly batchSize: string
  readonly dryRun: boolean
  readonly rejectsPath: string
  /** Source column name to target column name; '' skips the source column. */
  readonly mapping: Readonly<Record<string, string>>
  /** The person changed the mapping by hand: the proposed mapping no longer overrides it. */
  readonly mappingTouched: boolean
}

export const defaultImportForm = (path = ''): ImportForm => ({
  path, format: '', delimiter: '', quote: '', header: 'auto', encoding: '', nullText: '', sheet: '', policy: 'error', keys: [], onError: 'stop', bulk: false, batchSize: '',
  dryRun: false, rejectsPath: '', mapping: {}, mappingTouched: false,
})

export function readOptions(f: ImportForm): tr.ReadOptions {
  const r: tr.ReadOptions = {}
  if (f.delimiter !== '') r.delimiter = f.delimiter === '\\t' ? '\t' : f.delimiter
  if (f.quote !== '') r.quote = f.quote
  if (f.header !== 'auto') r.header = f.header
  if (f.encoding !== '') r.encoding = f.encoding
  if (f.nullText !== '') r.nullText = f.nullText
  if (f.sheet !== '') r.sheet = f.sheet
  return r
}

const EXT: Readonly<Record<string, FormatId>> = { csv: 'csv', tsv: 'tsv', tab: 'tsv', json: 'json', jsonl: 'jsonl', ndjson: 'jsonl', xlsx: 'xlsx', sql: 'sql' }
/** The format a file name suggests, looking through a .gz. Markdown cannot be read back. */
export function formatFromPath(path: string): FormatId | null {
  const m = /\.([a-z0-9]+)(?:\.gz)?$/i.exec(path.trim())
  return (m?.[1] && EXT[m[1].toLowerCase()]) || null
}

/** The mapping the wizard sends: only columns that go somewhere. An untouched mapping is left to the core, which proposes one. */
export function columnMap(f: ImportForm): tr.ColumnMap[] | undefined {
  if (!f.mappingTouched) return undefined
  return Object.entries(f.mapping).map(([source, target]) => (target === '' ? { source, target: '', skip: true } : { source, target }))
}

export function importIssues(f: ImportForm, target: { readonly table: string } | null, mode: AccessMode | null): readonly FormIssue[] {
  const out: FormIssue[] = []
  if (f.path.trim() === '') out.push({ field: 'path', text: 'Choose the file to read.' })
  if (!target || target.table.trim() === '') out.push({ field: 'table', text: 'Choose the table to load into.' })
  if (f.batchSize.trim() !== '' && posInt(f.batchSize) === undefined) out.push({ field: 'batchSize', text: 'The batch size must be a whole number above zero.' })
  if (f.onError === 'skip' && f.rejectsPath.trim() === '') out.push({ field: 'rejectsPath', text: 'Skipping bad rows needs a rejects file to put them in.' })
  if (mode === 'read-only' && !f.dryRun) out.push({ field: 'mode', text: 'This connection is read-only. Run a dry run, or change its mode to load data.' })
  return out
}

export type ImportRequestParts = { readonly form: ImportForm; readonly approved: boolean; readonly table: string; readonly create?: false }

/** The body of StartImport, without the connection (the caller adds it). */
export function importBody(p: ImportRequestParts) {
  const f = p.form
  const map = columnMap(f)
  const format = f.format !== '' ? f.format : (formatFromPath(f.path) ?? undefined)
  const batch = posInt(f.batchSize)
  return {
    table: p.table, path: f.path.trim(), ...(format ? { format } : {}), read: readOptions(f), ...(map ? { mapping: map } : {}),
    policy: f.policy, ...(f.keys.length > 0 ? { keys: [...f.keys] } : {}), onError: f.onError, ...(f.bulk ? { bulk: true } : {}), ...(batch ? { batchSize: batch } : {}),
    ...(f.dryRun ? { dryRun: true } : {}), ...(f.rejectsPath.trim() !== '' ? { rejectsPath: f.rejectsPath.trim() } : {}), ...(p.approved ? { approved: true } : {}),
  }
}

export type CastLine = { readonly source: string; readonly target: string; readonly targetType: string; readonly failed: number; readonly example?: string }

/** One line per mapped column for the cast report: what the file column becomes and how many values will not convert. */
export function castLines(p: tr.Preview | null): readonly CastLine[] {
  return (p?.target?.mapping ?? []).filter((m) => m.target !== '').map((m) => ({ source: m.source, target: m.target, targetType: m.targetType, failed: m.failed, ...(m.example ? { example: m.example } : {}) }))
}
export const castFailures = (lines: readonly CastLine[]): number => lines.reduce((n, l) => n + l.failed, 0)

/** Mapping from the core's proposal, as the wizard's editable record. */
export function proposedMapping(p: tr.Preview | null): Readonly<Record<string, string>> {
  const out: Record<string, string> = {}
  for (const c of p?.columns ?? []) out[c.name] = ''
  for (const m of p?.target?.mapping ?? []) out[m.source] = m.target
  return out
}

/** The mapping in force: the person's edits, else the core's proposal. */
export const effectiveMapping = (f: ImportForm, p: tr.Preview | null): Readonly<Record<string, string>> => (f.mappingTouched ? f.mapping : proposedMapping(p))

/** Columns for a new table from the preview: name and portable type id guessed from the inferred SQL type. */
export type NewColumnDraft = { readonly source: string; readonly name: string; readonly type: string; readonly notNull: boolean }
export function newTableColumns(p: tr.Preview | null, types: readonly { readonly id: string; readonly native: string }[]): readonly NewColumnDraft[] {
  return (p?.columns ?? []).map((c) => {
    const base = c.sqlType.replace(/\(.*\)/, '').trim().toLowerCase()
    const hit = types.find((t) => t.id === base || t.native.toLowerCase() === base)
    const fallback = types.find((t) => t.id === 'text')
    return { source: c.name, name: cleanName(c.name), type: hit?.id ?? fallback?.id ?? 'text', notNull: c.nulls === 0 && p?.sampled !== 0 }
  })
}

/** A column name a database accepts without quoting trouble: letters, digits, underscore. */
export const cleanName = (s: string): string => {
  const n = s.trim().replace(/[^\p{L}\p{N}_]+/gu, '_').replace(/^_+|_+$/g, '')
  return n === '' ? 'column' : /^\d/.test(n) ? `c_${n}` : n.toLowerCase()
}

export const POLICY_TEXT: Readonly<Record<ImportForm['policy'], string>> = {
  error: 'Stop with an error at the first row that already exists',
  skip: 'Skip rows that already exist',
  update: 'Update rows that already exist',
  replace: 'Replace rows that already exist',
}
