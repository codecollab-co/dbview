import { describe, expect, it } from 'vitest'
import type { tr } from '../src/api/data'
import {
  castFailures, castLines, cleanName, columnMap, defaultExportForm, defaultImportForm, effectiveMapping, exportIssues, exportOptions, formatFromPath, importBody, importIssues,
  newTableColumns, proposedMapping, readOptions, suggestFileName, withExtension,
} from '../src/features/transfer/model'

describe('export form', () => {
  it('sends nothing for the defaults, so the core decides them', () => {
    expect(exportOptions(defaultExportForm())).toEqual({})
  })
  it('keeps the formula guard on by default and sends noSafePrefix only when it is turned off', () => {
    expect(exportOptions({ ...defaultExportForm(), safePrefix: false })).toEqual({ noSafePrefix: true })
    expect(exportOptions({ ...defaultExportForm(), format: 'json', safePrefix: false })).toEqual({})
  })
  it('turns the options of a CSV into the core options', () => {
    expect(exportOptions({ ...defaultExportForm(), delimiter: ';', quote: "'", header: false, nullText: 'NA', encoding: 'windows-1252', limit: '50', gzip: true, crlf: true, quoteAll: true, columns: ['a'], overwrite: true }))
      .toEqual({ delimiter: ';', quote: "'", noHeader: true, nullText: 'NA', encoding: 'windows-1252', limit: 50, gzip: true, crlf: true, quoteAll: true, columns: ['a'], overwrite: true })
  })
  it('writes a typed \\t as a tab, and SQL options only for SQL', () => {
    expect(exportOptions({ ...defaultExportForm(), delimiter: '\\t' }).delimiter).toBe('\t')
    expect(exportOptions({ ...defaultExportForm(), batchSize: '500', includeDdl: true, targetTable: 'x' })).toEqual({})
    expect(exportOptions({ ...defaultExportForm(), format: 'sql', batchSize: '500', includeDdl: true, targetTable: ' x ' })).toEqual({ batchSize: 500, includeDdl: true, targetTable: 'x' })
  })
  it('asks for a path and rejects a bad limit or delimiter', () => {
    const issues = exportIssues({ ...defaultExportForm(), limit: '0', delimiter: 'ab', batchSize: 'x' })
    expect(issues.map((i) => i.field)).toEqual(['path', 'limit', 'batchSize', 'delimiter'])
    expect(exportIssues({ ...defaultExportForm(), path: '/tmp/a.csv' })).toEqual([])
  })
  it('names the file after the source and swaps the extension with the format', () => {
    expect(suggestFileName('public orders', { format: 'xlsx', gzip: false })).toBe('public_orders.xlsx')
    expect(suggestFileName('', { format: 'csv', gzip: true })).toBe('export.csv.gz')
    expect(withExtension('/tmp/o.csv', { format: 'jsonl', gzip: true })).toBe('/tmp/o.jsonl.gz')
    expect(withExtension('', { format: 'csv', gzip: false })).toBe('')
  })
})

describe('import form', () => {
  it('detects the format from the name, looking through .gz', () => {
    expect(formatFromPath('/a/b.CSV')).toBe('csv')
    expect(formatFromPath('x.jsonl.gz')).toBe('jsonl')
    expect(formatFromPath('x.ndjson')).toBe('jsonl')
    expect(formatFromPath('x.md')).toBeNull()
  })
  it('sends read options only when set', () => {
    expect(readOptions(defaultImportForm())).toEqual({})
    expect(readOptions({ ...defaultImportForm(), delimiter: '\\t', header: 'no', encoding: 'iso-8859-1', nullText: '\\N', sheet: 'S1' })).toEqual({ delimiter: '\t', header: 'no', encoding: 'iso-8859-1', nullText: '\\N', sheet: 'S1' })
  })
  it('leaves the mapping to the core until the person edits it, then sends every column', () => {
    const f = defaultImportForm('/a.csv')
    expect(columnMap(f)).toBeUndefined()
    expect(columnMap({ ...f, mappingTouched: true, mapping: { a: 'x', b: '' } })).toEqual([{ source: 'a', target: 'x' }, { source: 'b', target: '', skip: true }])
  })
  it('builds the request body with the format from the file name and approval only when given', () => {
    const body = importBody({ form: { ...defaultImportForm('/a/b.tsv'), policy: 'update', keys: ['id'], bulk: true, batchSize: '5000', dryRun: true, onError: 'skip', rejectsPath: '/r.csv' }, approved: true, table: 't' })
    expect(body).toMatchObject({ table: 't', path: '/a/b.tsv', format: 'tsv', policy: 'update', keys: ['id'], onError: 'skip', bulk: true, batchSize: 5000, dryRun: true, rejectsPath: '/r.csv', approved: true })
    expect(importBody({ form: defaultImportForm('/a.csv'), approved: false, table: 't' })).not.toHaveProperty('approved')
  })
  it('refuses a read-only connection unless it is a dry run, and wants a rejects file when skipping', () => {
    const f = defaultImportForm('/a.csv')
    expect(importIssues(f, { table: 't' }, 'read-only').map((i) => i.field)).toEqual(['mode'])
    expect(importIssues({ ...f, dryRun: true }, { table: 't' }, 'read-only')).toEqual([])
    expect(importIssues({ ...f, onError: 'skip' }, { table: 't' }, 'full').map((i) => i.field)).toEqual(['rejectsPath'])
    expect(importIssues(f, null, 'full').map((i) => i.field)).toEqual(['table'])
  })
})

const preview = (over: Partial<tr.Preview> = {}): tr.Preview => ({
  file: { format: 'csv', size: 10, hasHeader: true },
  columns: [{ index: 0, name: 'Id', type: 'integer', sqlType: 'integer', nulls: 0, maxChars: 2, samples: [] }, { index: 1, name: 'when', type: 'timestamp', sqlType: 'timestamp', nulls: 1, maxChars: 19, samples: [] }, { index: 2, name: 'x y', type: 'string', sqlType: 'varchar(20)', nulls: 0, maxChars: 3, samples: [] }],
  rows: [], sampled: 3,
  target: { exists: true, mapping: [{ source: 'Id', target: 'id', targetType: 'integer', failed: 0 }, { source: 'when', target: 'created', targetType: 'date', failed: 2, example: '12/13/2020' }] },
  ...over,
})

describe('cast report and mapping', () => {
  it('lists mapped columns with their failures', () => {
    const lines = castLines(preview())
    expect(lines.map((l) => l.target)).toEqual(['id', 'created'])
    expect(castFailures(lines)).toBe(2)
    expect(lines[1]?.example).toBe('12/13/2020')
    expect(castLines(null)).toEqual([])
  })
  it("starts from the core's proposal and keeps the person's edits once they touch it", () => {
    const p = preview()
    expect(proposedMapping(p)).toEqual({ Id: 'id', when: 'created', 'x y': '' })
    expect(effectiveMapping(defaultImportForm(), p)['when']).toBe('created')
    expect(effectiveMapping({ ...defaultImportForm(), mappingTouched: true, mapping: { Id: 'id' } }, p)).toEqual({ Id: 'id' })
  })
  it('proposes a new table from the inferred types and clean names', () => {
    const cols = newTableColumns(preview(), [{ id: 'integer', native: 'integer' }, { id: 'varchar', native: 'character varying' }, { id: 'timestamp', native: 'timestamp without time zone' }, { id: 'text', native: 'text' }])
    expect(cols.map((c) => [c.name, c.type, c.notNull])).toEqual([['id', 'integer', true], ['when', 'timestamp', false], ['x_y', 'varchar', true]])
  })
  it('cleans names', () => {
    expect(cleanName(' First Name! ')).toBe('first_name')
    expect(cleanName('9lives')).toBe('c_9lives')
    expect(cleanName('???')).toBe('column')
    expect(cleanName('Straße')).toBe('straße')
  })
})
