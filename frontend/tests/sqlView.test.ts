import { describe, expect, it } from 'vitest'
import { composeView, viewProblem } from '../src/lib/sqlView'

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const view = (sql: string, where = '', orderBy = '') => squash(composeView(sql, { where, orderBy }))

describe('composeView', () => {
  it('returns the statement without its semicolon when nothing is set', () => {
    expect(view('select * from t;')).toBe('select * from t')
  })
  it('adds a WHERE and an ORDER BY to a plain select', () => {
    expect(view('select * from t', 'a > 1', 'a desc')).toBe('select * from t where a > 1 order by a desc')
  })
  it('keeps the existing WHERE in parentheses and replaces the ORDER BY', () => {
    expect(view('select * from t where x = 1 or y = 2 order by id', 'a > 1', 'a')).toBe('select * from t where (x = 1 or y = 2) and (a > 1) order by a')
  })
  it('puts the clauses before GROUP BY and LIMIT', () => {
    expect(view('select k, count(*) from t group by k limit 5', 'k > 1', 'k')).toBe('select k, count(*) from t where k > 1 group by k order by k limit 5')
    expect(view('select * from t limit 10 offset 5', '', 'id')).toBe('select * from t order by id limit 10 offset 5')
  })
  it('ignores keywords inside strings, comments and sub-queries', () => {
    expect(view("select 'where order by' as s from t where id in (select id from u where z = 1)", 'a = 1')).toBe("select 'where order by' as s from t where (id in (select id from u where z = 1)) and (a = 1)")
    expect(composeView('select * from t -- where nothing\nlimit 3', { where: 'a = 1', orderBy: '' })).toBe('select * from t -- where nothing\n\nwhere a = 1\nlimit 3')
  })
  it('wraps statements that are not a plain select', () => {
    expect(view('with x as (select 1) select * from x', 'a = 1', 'a')).toBe('select * from (with x as (select 1) select * from x) as dbview_view where a = 1 order by a')
    expect(view('select 1 as a union select 2', 'a = 1')).toBe('select * from (select 1 as a union select 2) as dbview_view where a = 1')
  })
  it('refuses a second statement in a bar', () => {
    expect(viewProblem({ where: 'a = 1; drop table t', orderBy: '' })).not.toBeNull()
    expect(viewProblem({ where: "a = ';'", orderBy: 'a' })).toBeNull()
  })
})
