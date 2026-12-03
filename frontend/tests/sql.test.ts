import { describe, expect, it } from 'vitest'
import { isDangerous, looksLikeWrite, selectAllSql, splitStatements, statementAt } from '../src/lib/sql'

describe('splitStatements', () => {
  it('splits on semicolons outside quotes and comments', () => {
    const sql = "select ';' as a; -- not; this\nselect 2; /* x; y */ select 3"
    expect(splitStatements(sql).map((s) => s.text)).toEqual(["select ';' as a", '-- not; this\nselect 2', '/* x; y */ select 3'])
  })
  it('keeps offsets that point into the original text', () => {
    const sql = 'select 1;\n  select 2'
    const [, b] = splitStatements(sql)
    expect(sql.slice(b?.from, b?.to)).toBe('select 2')
  })
  it('finds the statement under the cursor', () => {
    const sql = 'select 1; select 2'
    expect(statementAt(sql, 3)?.text).toBe('select 1')
    expect(statementAt(sql, 15)?.text).toBe('select 2')
  })
})

describe('guards used for hints', () => {
  it('flags writes but not reads', () => {
    expect(looksLikeWrite('delete from t')).toBe(true)
    expect(looksLikeWrite('  /* c */ insert into t values (1)')).toBe(true)
    expect(looksLikeWrite('select 1')).toBe(false)
    expect(looksLikeWrite('with x as (select 1) select * from x')).toBe(false)
    expect(looksLikeWrite("select 'delete from t'")).toBe(false)
  })
  it('flags unsafe statements on production', () => {
    expect(isDangerous('delete from orders')).toBe(true)
    expect(isDangerous('update orders set a = 1')).toBe(true)
    expect(isDangerous('update orders set a = 1 where id = 2')).toBe(false)
    expect(isDangerous('drop table orders')).toBe(true)
    expect(isDangerous('truncate orders')).toBe(true)
    expect(isDangerous('select * from orders')).toBe(false)
  })
})

describe('selectAllSql', () => {
  it('quotes for the database type', () => {
    expect(selectAllSql('postgres', { schema: 'public', name: 'we"ird' })).toBe('select * from "public"."we""ird"')
    expect(selectAllSql('mysql', { schema: 'shop', name: 'orders' }, 100)).toBe('select * from `shop`.`orders` limit 100')
  })
})
