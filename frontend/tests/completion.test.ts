import { describe, expect, it } from 'vitest'
import { complete, referencedTables, type Metadata } from '../src/features/editor/completion'

const meta: Metadata = {
  tables: ['orders', 'users'],
  columns: {
    orders: [{ name: 'id', type: 'integer' }, { name: 'customer', type: 'text' }, { name: 'total', type: 'numeric' }],
    users: [{ name: 'id', type: 'integer' }, { name: 'email', type: 'text' }],
  },
}
const at = (sql: string) => complete(sql.replace('|', ''), sql.indexOf('|'), meta).map((s) => s.label)

describe('completion', () => {
  it('suggests tables after FROM', () => {
    expect(at('select * from or|')).toEqual(['orders'])
    expect(at('select * from |')).toEqual(['orders', 'users'])
  })
  it('suggests columns of the statement tables first', () => {
    expect(at('select cu| from orders')).toEqual(['customer'])
    expect(at('select * from orders where to|')).toEqual(['total'])
  })
  it('resolves aliases before a dot', () => {
    expect(at('select o.| from orders o')).toEqual(['id', 'customer', 'total'])
    expect(at('select u.em| from orders o join users as u on u.id = o.id')).toEqual(['email'])
  })
  it('only looks at the statement under the cursor', () => {
    expect(at('select * from users; select ema| from orders')).toEqual([])
  })
  it('falls back to keywords and snippets', () => {
    expect(at('sel|')).toContain('select')
    expect(at('se|')[0]).toBe('sel')
  })
  it('does not take a clause word for an alias', () => {
    expect(referencedTables('select * from orders where id = 1')).toEqual([{ table: 'orders', alias: null }])
  })
})

describe('completion with foreign keys', () => {
  const fk: Metadata = {
    ...meta,
    foreignKeys: { orders: [{ columns: ['customer_id'], refTable: 'users', refColumns: ['id'] }] },
    keywordCase: 'upper',
  }
  const run = (sql: string) => complete(sql.replace('|', ''), sql.indexOf('|'), fk)
  it('suggests the table a foreign key points to, with its ON condition, after JOIN', () => {
    const items = run('select * from orders o join |')
    expect(items[0]).toMatchObject({ label: 'users', insertText: 'users ON o.customer_id = users.id' })
    expect(items.map((i) => i.label)).toEqual(['users', 'orders'])
  })
  it('suggests the condition after ON', () => {
    const items = run('select * from orders o join users u on |')
    expect(items.map((i) => i.insertText)).toEqual(['o.customer_id = u.id'])
  })
  it('writes keywords and snippets in the chosen case', () => {
    expect(run('de|').find((s) => s.label === 'del')?.insertText).toBe('DELETE FROM ${1:table} WHERE ${2:condition}')
    expect(run('whe|').find((s) => s.label === 'where')?.insertText).toBe('WHERE')
  })
})
