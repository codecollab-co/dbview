import { describe, expect, it } from 'vitest'
import { filterClause, nextSort, orderByOf, quoteLiteral, sortOfOrderBy } from '../src/lib/columnFilter'
import { totalLabel } from '../src/lib/format'
import { composeView, rowWindowSql } from '../src/lib/sqlView'

const text = { name: 'status', kind: 'text' } as const
const int = { name: 'qty', kind: 'int' } as const
const flag = { name: 'ok', kind: 'bool' } as const

describe('quoteLiteral', () => {
  it('doubles quotes and, for MySQL, backslashes', () => {
    expect(quoteLiteral('postgres', "o'brien")).toBe("'o''brien'")
    expect(quoteLiteral('postgres', 'a\\b')).toBe("'a\\b'")
    expect(quoteLiteral('mysql', 'a\\b')).toBe("'a\\\\b'")
    expect(quoteLiteral('mariadb', "x'; drop table t; --")).toBe("'x''; drop table t; --'")
  })
  it('refuses a NUL character', () => {
    expect(() => quoteLiteral('postgres', 'a\0b')).toThrow()
  })
})

describe('filterClause', () => {
  it('writes one value as an equality and several as IN', () => {
    expect(filterClause('postgres', text, ['paid'])?.sql).toBe(`"status" = 'paid'`)
    expect(filterClause('postgres', text, ['paid', 'new'])?.sql).toBe(`"status" in ('paid', 'new')`)
    expect(filterClause('mysql', text, ['a'])?.sql).toBe("`status` = 'a'")
  })
  it('keeps numbers bare only when they are plain numbers on a numeric column', () => {
    expect(filterClause('postgres', int, [3, 4])?.sql).toBe('"qty" in (3, 4)')
    expect(filterClause('postgres', int, ['1; drop table t'])?.sql).toBe(`"qty" = '1; drop table t'`)
    expect(filterClause('postgres', text, [3])?.sql).toBe(`"status" = '3'`)
  })
  it('writes booleans bare and NULL as IS NULL, joined by OR', () => {
    expect(filterClause('postgres', flag, [true])?.sql).toBe('"ok" = true')
    expect(filterClause('postgres', text, [null])?.sql).toBe('"status" is null')
    expect(filterClause('postgres', text, ['a', null])?.sql).toBe(`("status" = 'a' or "status" is null)`)
  })
  it('gives nothing for no picks and a short label for many', () => {
    expect(filterClause('postgres', text, [])).toBeNull()
    expect(filterClause('postgres', text, ['a', 'b', 'c', 'd', 'e'])?.label).toBe('status: a, b, c and 2 more')
  })
  it('quotes the column name', () => {
    expect(filterClause('postgres', { name: 'we"ird', kind: 'text' }, ['a'])?.sql).toBe(`"we""ird" = 'a'`)
  })
})

describe('sort helpers', () => {
  it('cycles asc, desc, none', () => {
    expect(nextSort(null)).toBe('asc')
    expect(nextSort('asc')).toBe('desc')
    expect(nextSort('desc')).toBeNull()
  })
  it('reads a sort back from the ORDER BY text it wrote', () => {
    const cols = [{ name: 'id' }, { name: 'total' }]
    expect(sortOfOrderBy('postgres', orderByOf('postgres', 'total', 'desc'), cols)).toEqual({ col: 1, dir: 'desc' })
    expect(sortOfOrderBy('postgres', 'total desc, id', cols)).toBeNull()
    expect(sortOfOrderBy('postgres', '', cols)).toBeNull()
  })
})

describe('views with picked filters', () => {
  it('adds each filter to the WHERE, in parentheses next to a typed condition', () => {
    const f = filterClause('postgres', text, ['paid']) ?? never()
    const sql = composeView('select * from t', { where: 'qty > 1', orderBy: '"id" asc', filters: [f] }).replace(/\s+/g, ' ')
    expect(sql).toBe(`select * from t where (qty > 1) and ("status" = 'paid') order by "id" asc`)
  })
})

describe('rowWindowSql', () => {
  it('appends LIMIT and OFFSET to a plain select', () => {
    expect(rowWindowSql('postgres', 'select * from t order by id;', 200, 100)?.replace(/\s+/g, ' ')).toBe('select * from t order by id limit 100 offset 200')
    expect(rowWindowSql('mysql', 'select * from t', 0, 5)?.replace(/\s+/g, ' ')).toBe('select * from t limit 5')
  })
  it('wraps a statement that has its own LIMIT or is not a plain select', () => {
    expect(rowWindowSql('postgres', 'select * from t limit 10', 2, 3)?.replace(/\s+/g, ' ')).toBe('select * from (select * from t limit 10 ) as dbview_window limit 3 offset 2')
    expect(rowWindowSql('postgres', 'with x as (select 1) select * from x -- end', 0, 3)).toContain('dbview_window')
  })
  it('is null for databases with another paging syntax', () => {
    expect(rowWindowSql('mssql', 'select * from t', 0, 5)).toBeNull()
  })
})

describe('totalLabel', () => {
  it('marks estimates and lower bounds', () => {
    expect(totalLabel(8000, 'exact')).toBe('Total: 8,000')
    expect(totalLabel(8000, 'estimate')).toBe('Total: ~8,000')
    expect(totalLabel(10000, 'atLeast')).toBe('Total: 10,000+')
  })
})

function never(): never { throw new Error('unreachable') }
