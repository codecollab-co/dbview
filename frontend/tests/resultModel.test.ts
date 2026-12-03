import { describe, expect, it } from 'vitest'
import { createFakeApi } from '../src/api/fake'
import { isQueryEvent, type CoreEvent, type SessionId } from '../src/api/types'
import { outputRow } from '../src/features/results/outputRows'
import { CACHE_PAGE, MAX_CACHED_PAGES, ResultModel } from '../src/features/results/resultModel'

async function open(sql: string, mode: 'streamed' | 'paged' = 'streamed', pageSize = 200) {
  const api = createFakeApi()
  const events: CoreEvent[] = []
  const models = new Map<string, ResultModel>()
  api.onEvent((e) => {
    events.push(e)
    if (!isQueryEvent(e)) return
    let m = models.get(e.executionId)
    if (!m) { m = new ResultModel(api, e.executionId); m.assumedMode = mode; models.set(e.executionId, m) }
    m.apply(e)
  })
  const c = await api.saveConnection({ name: 'x', typeId: 'postgres', host: 'h', port: 1, database: '', user: '', environment: 'dev', mode: 'full', color: 'blue', tls: 'prefer' })
  const s = await api.openSession(c.id)
  const [info] = await api.execute({ sessionId: s.sessionId as SessionId, sql, mode, pageSize })
  if (!info) throw new Error('no execution')
  let m = models.get(info.executionId)
  if (!m) { m = new ResultModel(api, info.executionId); m.assumedMode = mode; models.set(info.executionId, m) }
  m.info = info
  const done = async () => { for (let i = 0; i < 100 && !m.finished; i++) await new Promise((r) => setTimeout(r, 10)) }
  return { api, m, done, events }
}

describe('ResultModel', () => {
  it('collects columns, first rows and the final count', async () => {
    const { m, done } = await open('select * from orders')
    await done()
    expect(m.columns.map((c) => c.name)).toEqual(['id', 'customer', 'total', 'status'])
    expect(m.state).toMatchObject({ status: 'done', rowCount: 1200 })
    expect(m.rowCount).toBe(1200)
    expect(m.getRow(0)?.[0]).toEqual({ kind: 'int', text: '1' })
    expect(m.getRow(999)).toBeUndefined() // not fetched yet
  })

  it('fetches only the pages asked for and keeps the cache bounded', async () => {
    const { m, done } = await open('select * from big_table')
    await done()
    expect(m.rowCount).toBe(1_000_000)
    for (let p = 0; p < MAX_CACHED_PAGES + 15; p++) { m.ensureRange(p * CACHE_PAGE, 10); await new Promise((r) => setTimeout(r, 0)) }
    await new Promise((r) => setTimeout(r, 20))
    const last = (MAX_CACHED_PAGES + 14) * CACHE_PAGE
    expect(m.getRow(last)?.[0]).toBeDefined()
    expect(m.getRow(0)).toBeUndefined() // the farthest page was evicted
  })

  it('pages in paged mode', async () => {
    const { m, done } = await open('select * from orders', 'paged', 500)
    await done()
    expect(m.mode).toBe('paged')
    expect(m.rowCount).toBe(500)
    await m.gotoPage(3)
    expect(m.page).toBe(3)
    expect(m.rowCount).toBe(200) // 1200 rows: page 3 holds the last 200
    expect(m.getRow(0)?.[0]).toEqual({ kind: 'int', text: '1001' })
    expect(m.offset).toBe(1000)
  })

  it('ends as cancelled, not failed, when stopped', async () => {
    const { m, done } = await open('select pg_sleep(30)')
    expect(m.finished).toBe(false)
    await m.cancel()
    await done()
    expect(m.state.status).toBe('cancelled')
  })

  it('turns a core failure into a failed state with the code', async () => {
    const { m, done } = await open('select * from nope')
    await done()
    expect(m.state).toMatchObject({ status: 'failed', error: { code: 'DATABASE_ERROR' } })
  })

  it('says why editing is unavailable when the core cannot open an edit session', async () => {
    const { m, done } = await open('select id from users')
    await done()
    await m.startEdit('local', () => undefined)
    expect(m.edit?.phase.kind).toBe('blocked')
    expect(m.shownCount).toBe(m.rowCount)
    expect(m.isEdited(0, 0)).toBe(false)
  })
})

describe('outputRow', () => {
  it('says what a streamed and a paged statement did', async () => {
    const streamed = await open('select * from orders')
    await streamed.done()
    expect(outputRow(streamed.m)).toMatchObject({ status: 'done', rows: '1,200 rows', error: '' })
    const paged = await open('select * from orders', 'paged', 500)
    await paged.done()
    expect(outputRow(paged.m)).toMatchObject({ status: 'done', rows: '500 rows+' })
    expect(outputRow(paged.m).time).not.toBe('')
  })
  it('shows a failure as text, with no time', () => {
    const m = new ResultModel(createFakeApi(), 'x' as never)
    m.apply({ type: 'query.failed', executionId: 'x' as never, error: { code: 'SYNTAX', message: 'bad', hint: '' } as never })
    expect(outputRow(m)).toMatchObject({ status: 'failed', rows: '', time: '', error: 'SYNTAX: bad' })
  })
})
