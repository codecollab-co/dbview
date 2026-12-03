// Line diff for the "put this answer into the editor" preview: which lines stay, which go, which are new.
export type DiffLine = { readonly kind: 'same' | 'add' | 'del'; readonly text: string }

const MAX_CELLS = 4_000_000 // beyond this a table of line pairs is too big: show everything as replaced

/** Longest common subsequence of lines. */
export function lineDiff(before: string, after: string): readonly DiffLine[] {
  const a = before === '' ? [] : before.split('\n')
  const b = after === '' ? [] : after.split('\n')
  if (a.length * b.length > MAX_CELLS) return [...a.map((text): DiffLine => ({ kind: 'del', text })), ...b.map((text): DiffLine => ({ kind: 'add', text }))]
  const w = b.length + 1
  const t = new Uint32Array((a.length + 1) * w)
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) t[i * w + j] = a[i] === b[j] ? (t[(i + 1) * w + j + 1] ?? 0) + 1 : Math.max(t[(i + 1) * w + j] ?? 0, t[i * w + j + 1] ?? 0)
  const out: DiffLine[] = []
  let i = 0, j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) { out.push({ kind: 'same', text: a[i] ?? '' }); i++; j++ }
    else if (j < b.length && (i === a.length || (t[i * w + j + 1] ?? 0) > (t[(i + 1) * w + j] ?? 0))) { out.push({ kind: 'add', text: b[j] ?? '' }); j++ }
    else { out.push({ kind: 'del', text: a[i] ?? '' }); i++ }
  }
  return out
}

/** The text after replacing [from, to) of `sql` with `text`. */
export const spliced = (sql: string, from: number, to: number, text: string): string => sql.slice(0, from) + text + sql.slice(to)
