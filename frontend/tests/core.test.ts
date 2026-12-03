import { describe, expect, it } from 'vitest'
import { createCoreApi, toCell, type Transport } from '../src/api/core'
import type { CoreEvent } from '../src/api/types'

describe('toCell', () => {
  it('reads bare JSON scalars with the column kind', () => {
    expect(toCell(null, 'text', undefined)).toEqual({ kind: 'null' })
    expect(toCell(true, 'bool', undefined)).toEqual({ kind: 'bool', value: true })
    expect(toCell(7, 'int', undefined)).toEqual({ kind: 'int', text: '7' })
    expect(toCell('9007199254740993', 'int', undefined)).toEqual({ kind: 'int', text: '9007199254740993' })
    expect(toCell('1.50', 'decimal', undefined)).toEqual({ kind: 'decimal', text: '1.50' })
    expect(toCell('\\xdeadbeef', 'bytes', undefined)).toMatchObject({ kind: 'bytes', previewHex: 'deadbeef' })
    expect(toCell('abc', 'text', 100000)).toMatchObject({ kind: 'text', truncated: true, size: 100000 })
  })
})

describe('createCoreApi', () => {
  it('maps events and applies column kinds to rows and pages', async () => {
    let handler: ((n: string, p: unknown) => void) | undefined
    const calls: string[] = []
    const t: Transport = {
      name: 'test',
      call: (m) => { calls.push(m); return Promise.resolve({ firstRow: 0, rows: [[1, '2.5']], hasMore: false }) },
      subscribe: (_names, h) => { handler = h; return () => undefined },
    }
    const api = createCoreApi(t)
    const seen: CoreEvent[] = []
    api.onEvent((e) => seen.push(e))
    handler?.('query.columns', { executionId: 'e1', columns: [{ name: 'a', typeName: 'int4', kind: 'int' }, { name: 'b', typeName: 'numeric', kind: 'decimal' }] })
    handler?.('query.rows', { executionId: 'e1', firstRow: 0, rows: [[1, '2.5'], [null, null]], hasMore: true })
    handler?.('query.failed', { executionId: 'e1', error: { code: 'CANCELLED', message: 'Cancelled' } })
    expect(seen.map((e) => e.type)).toEqual(['query.columns', 'query.rows', 'query.failed'])
    const rows = seen[1]
    expect(rows?.type === 'query.rows' && rows.rows[1]?.[0]).toEqual({ kind: 'null' })
    const page = await api.fetchPage('e1' as never, 0, 10)
    expect(page.rows[0]).toEqual([{ kind: 'int', text: '1' }, { kind: 'decimal', text: '2.5' }])
    expect(calls).toEqual(['QueryService.FetchPage'])
  })
})
