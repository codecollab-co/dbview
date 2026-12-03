export type StatementRange = { readonly from: number; readonly to: number; readonly text: string }

/** Splits on `;` outside quotes and comments. The core splits again before running; this is for "run current statement". */
export function splitStatements(sql: string): readonly StatementRange[] {
  const out: StatementRange[] = []
  let start = 0
  let i = 0
  const push = (end: number) => {
    const raw = sql.slice(start, end)
    const text = raw.trim()
    if (text) {
      const from = start + raw.indexOf(text)
      out.push({ from, to: from + text.length, text })
    }
  }
  while (i < sql.length) {
    const c = sql[i]
    const n = sql[i + 1]
    if (c === "'" || c === '"' || c === '`') {
      const q = c
      i++
      while (i < sql.length && sql[i] !== q) i += sql[i] === '\\' ? 2 : 1
    } else if (c === '-' && n === '-') {
      while (i < sql.length && sql[i] !== '\n') i++
    } else if (c === '/' && n === '*') {
      const end = sql.indexOf('*/', i + 2)
      i = end < 0 ? sql.length : end + 1
    } else if (c === ';') {
      push(i)
      start = i + 1
    }
    i++
  }
  push(sql.length)
  return out
}

/** The statement under the cursor, or the nearest one before it. */
export function statementAt(sql: string, offset: number): StatementRange | undefined {
  const all = splitStatements(sql)
  return all.find((s) => offset >= s.from && offset <= s.to + 1) ?? [...all].reverse().find((s) => s.to <= offset) ?? all[0]
}

function stripNoise(sql: string): string {
  return sql
    .replace(/\/\*[\s\S]*?\*\//g, ' ')
    .replace(/--[^\n]*/g, ' ')
    .replace(/'(?:[^'\\]|\\.|'')*'/g, "''")
    .trim()
    .toLowerCase()
}

const READ_WORDS = new Set(['select', 'with', 'show', 'explain', 'describe', 'desc', 'values', 'table', 'pragma'])

/** Advisory only: the core's guard is the authority. Used for the inline lock hint. */
export function looksLikeWrite(sql: string): boolean {
  const first = /^\(?\s*([a-z]+)/.exec(stripNoise(sql))?.[1]
  return first !== undefined && !READ_WORDS.has(first)
}

/** Statements that always get a confirm dialog on production, whatever the access mode (design doc 04 section 4). */
export function isDangerous(sql: string): boolean {
  const s = stripNoise(sql)
  if (/^(drop|truncate)\b/.test(s)) return true
  return /^(delete|update)\b/.test(s) && !/\bwhere\b/.test(s)
}

/** `name` as an identifier, quoted for the database type. */
export const quote = (typeId: string, name: string): string => {
  const q = typeId === 'mysql' || typeId === 'mariadb' ? '`' : '"'
  return `${q}${name.replaceAll(q, q + q)}${q}`
}
/** `select * from schema.name` quoted for the database type. */
export function selectAllSql(typeId: string, ref: { schema: string; name: string }, limit?: number): string {
  const target = ref.schema ? `${quote(typeId, ref.schema)}.${quote(typeId, ref.name)}` : quote(typeId, ref.name)
  return `select * from ${target}${limit ? ` limit ${limit}` : ''}`
}
