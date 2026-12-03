// Completion engine: pure, table-driven tests in tests/completion.test.ts. The Monaco provider only adapts it.
import { statementAt } from '../../lib/sql'

export type ColumnHint = { readonly name: string; readonly type: string }
export type SuggestionKind = 'column' | 'table' | 'function' | 'keyword' | 'snippet'
export type Suggestion = { readonly label: string; readonly kind: SuggestionKind; readonly detail?: string; readonly insertText: string }
export type ForeignKeyHint = { readonly columns: readonly string[]; readonly refTable: string; readonly refColumns: readonly string[] }
export type KeywordCase = 'upper' | 'lower' | 'keep'
export type Metadata = {
  readonly tables: readonly string[]
  /** Columns of tables already loaded; a missing key means "not loaded". */
  readonly columns: Readonly<Record<string, readonly ColumnHint[]>>
  /** Foreign keys of tables already loaded, by table name: they drive the join suggestions. */
  readonly foreignKeys?: Readonly<Record<string, readonly ForeignKeyHint[]>>
  /** Case of the keywords and snippets written; the settings value of `editor.keywordCase`. Default keep. */
  readonly keywordCase?: KeywordCase
}

const KEYWORDS = ['select', 'from', 'where', 'group by', 'order by', 'having', 'limit', 'offset', 'join', 'left join', 'inner join', 'on', 'and', 'or', 'not', 'in', 'is null', 'is not null', 'like', 'between', 'as', 'distinct', 'insert into', 'values', 'update', 'set', 'delete from', 'create table', 'union', 'asc', 'desc', 'case', 'when', 'then', 'else', 'end']
const FUNCTIONS = ['count', 'sum', 'avg', 'min', 'max', 'coalesce', 'now', 'lower', 'upper', 'length', 'substr', 'round', 'cast']
/** Snippet bodies; `k` writes a keyword in the case the person chose. */
const snippets = (k: (w: string) => string): readonly Suggestion[] => [
  { label: 'sel', kind: 'snippet', detail: 'select * from … limit 100', insertText: `${k('select')} * ${k('from')} \${1:table} ${k('limit')} 100` },
  { label: 'selc', kind: 'snippet', detail: 'select count(*) from …', insertText: `${k('select')} count(*) ${k('from')} \${1:table}` },
  { label: 'ins', kind: 'snippet', detail: 'insert into … values', insertText: `${k('insert into')} \${1:table} (\${2:columns}) ${k('values')} (\${3:values})` },
  { label: 'upd', kind: 'snippet', detail: 'update … set … where', insertText: `${k('update')} \${1:table} ${k('set')} \${2:column} = \${3:value} ${k('where')} \${4:condition}` },
  { label: 'del', kind: 'snippet', detail: 'delete from … where', insertText: `${k('delete from')} \${1:table} ${k('where')} \${2:condition}` },
  { label: 'cte', kind: 'snippet', detail: 'with … as (…) select', insertText: `${k('with')} \${1:name} ${k('as')} (\n  ${k('select')} \${2:*} ${k('from')} \${3:table}\n)\n${k('select')} * ${k('from')} \${1:name}` },
  { label: 'ljoin', kind: 'snippet', detail: 'left join … on …', insertText: `${k('left join')} \${1:table} ${k('on')} \${2:a.id} = \${3:b.id}` },
]
const NOT_ALIAS = new Set(['where', 'on', 'join', 'left', 'right', 'inner', 'outer', 'cross', 'group', 'order', 'limit', 'having', 'union', 'set', 'using', 'natural', 'full'])
const TABLE_CLAUSE = /\b(from|join|into|update|table)\s+[\w."]*$/i
const JOIN_CLAUSE = /\bjoin\s+[\w."]*$/i
const ON_CLAUSE = /\bon\s+[\w.]*$/i

export type TableRef = { readonly table: string; readonly alias: string | null }

/** Tables named after FROM / JOIN / UPDATE / INTO in the statement, with their aliases. */
export function referencedTables(statement: string): readonly TableRef[] {
  const out: TableRef[] = []
  const re = /\b(?:from|join|update|into)\s+([\w."]+)(?:\s+(?:as\s+)?([A-Za-z_]\w*))?/gi
  for (let m = re.exec(statement); m; m = re.exec(statement)) {
    const table = (m[1] ?? '').replace(/"/g, '').split('.').pop() ?? ''
    const alias = m[2] && !NOT_ALIAS.has(m[2].toLowerCase()) ? m[2] : null
    if (table) out.push({ table, alias })
  }
  return out
}

/** The statement around the cursor and the cursor offset inside it. */
export function contextAt(sql: string, offset: number): { text: string; cursor: number } {
  const st = statementAt(sql, offset)
  return st ? { text: sql.slice(st.from, Math.max(st.to, offset)), cursor: offset - st.from } : { text: '', cursor: 0 }
}

const tableKey = (meta: Metadata, name: string): string => meta.tables.find((t) => t.toLowerCase() === name.toLowerCase()) ?? name
const fksOf = (meta: Metadata, name: string): readonly ForeignKeyHint[] => meta.foreignKeys?.[tableKey(meta, name)] ?? []

/** `a.user_id = u.id` for each foreign key that links two tables of the statement (either direction). */
function joinConditions(refs: readonly TableRef[], meta: Metadata, only: TableRef | undefined): readonly string[] {
  const out: string[] = []
  const q = (r: TableRef) => r.alias ?? r.table
  for (const from of refs) {
    for (const fk of fksOf(meta, from.table)) {
      for (const to of refs) {
        if (to === from || to.table.toLowerCase() !== fk.refTable.toLowerCase()) continue
        if (only && from !== only && to !== only) continue
        out.push(fk.columns.map((c, i) => `${q(from)}.${c} = ${q(to)}.${fk.refColumns[i] ?? c}`).join(' and '))
      }
    }
  }
  return [...new Set(out)]
}

export function complete(sql: string, offset: number, meta: Metadata): readonly Suggestion[] {
  const kc = meta.keywordCase ?? 'keep'
  const k = (w: string): string => (kc === 'upper' ? w.toUpperCase() : w)
  const { text, cursor } = contextAt(sql, offset)
  const before = text.slice(0, cursor)
  const word = /[A-Za-z_]\w*$/.exec(before)?.[0] ?? ''
  const head = before.slice(0, before.length - word.length)
  const refs = referencedTables(text)
  const match = (label: string) => label.toLowerCase().startsWith(word.toLowerCase()) && label.toLowerCase() !== word.toLowerCase()

  const dotted = /([A-Za-z_]\w*)\.$/.exec(head)
  if (dotted) {
    const q = (dotted[1] ?? '').toLowerCase()
    const ref = refs.find((r) => r.alias?.toLowerCase() === q || r.table.toLowerCase() === q)
    const table = ref?.table ?? meta.tables.find((t) => t.toLowerCase() === q)
    const cols = table ? (meta.columns[table] ?? []) : []
    return cols.filter((c) => match(c.name)).map((c) => ({ label: c.name, kind: 'column', detail: c.type, insertText: c.name }))
  }

  const tableCtx = TABLE_CLAUSE.test(before)
  const tableItems: Suggestion[] = meta.tables.filter(match).map((t) => ({ label: t, kind: 'table', insertText: t }))
  if (JOIN_CLAUSE.test(before)) {
    // Tables that a foreign key links to the tables already in the statement come first, with their ON condition filled in.
    const joins: Suggestion[] = []
    for (const r of refs) {
      const qual = r.alias ?? r.table
      for (const fk of fksOf(meta, r.table)) {
        if (!match(fk.refTable)) continue
        const on = fk.columns.map((c, i) => `${qual}.${c} = ${fk.refTable}.${fk.refColumns[i] ?? c}`).join(' and ')
        joins.push({ label: fk.refTable, kind: 'table', detail: `foreign key: ${on}`, insertText: `${fk.refTable} ${k('on')} ${on}` })
      }
    }
    const seen = new Set(joins.map((j) => j.label))
    return [...joins, ...tableItems.filter((t) => !seen.has(t.label))]
  }
  if (tableCtx) return tableItems
  if (ON_CLAUSE.test(before)) {
    const conds = joinConditions(refs, meta, refs[refs.length - 1]).filter((c) => match(c))
    if (conds.length > 0) return conds.map((c) => ({ label: c, kind: 'snippet', detail: 'foreign key', insertText: c }))
  }

  const colItems: Suggestion[] = []
  for (const r of refs) {
    const cols = meta.columns[meta.tables.find((t) => t.toLowerCase() === r.table.toLowerCase()) ?? r.table] ?? []
    for (const c of cols) if (match(c.name) && !colItems.some((x) => x.label === c.name)) colItems.push({ label: c.name, kind: 'column', detail: `${r.alias ?? r.table}.${c.name}: ${c.type}`, insertText: c.name })
  }
  const fnItems: Suggestion[] = FUNCTIONS.filter(match).map((f) => ({ label: f, kind: 'function', detail: 'function', insertText: `${k(f)}($0)` }))
  const kwItems: Suggestion[] = KEYWORDS.filter(match).map((w) => ({ label: w, kind: 'keyword', insertText: k(w) }))
  const snip = word ? snippets(k).filter((s) => match(s.label)) : []
  return [...snip, ...colItems, ...tableItems, ...fnItems, ...kwItems].slice(0, 60)
}
