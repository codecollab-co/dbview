// Line diff of two CREATE texts for the side-by-side view (longest common subsequence).
// `left` is the source text, `right` the target text. A line only on the left is `left`, only on the right is `right`.

export type LineOp = { readonly side: 'both' | 'left' | 'right'; readonly text: string }

/** One row of the side-by-side view. `changed` pairs a left-only line with a right-only line of the same change run. */
export type DiffRow =
  | { readonly kind: 'same'; readonly left: string; readonly right: string }
  | { readonly kind: 'left'; readonly left: string; readonly right: null }
  | { readonly kind: 'right'; readonly left: null; readonly right: string }
  | { readonly kind: 'changed'; readonly left: string; readonly right: string }

// shortcut: above this many cells the middle part is shown as one replaced block, not diffed line by line; upgrade to Myers if long routines matter.
const MAX_CELLS = 4_000_000

export const splitLines = (text: string): string[] => (text === '' ? [] : text.replace(/\r\n?/g, '\n').split('\n'))

/** The edit script from `a` to `b`: unchanged lines are `both`. Common first and last lines are skipped before the LCS runs. */
export function lineDiff(a: readonly string[], b: readonly string[]): readonly LineOp[] {
  let head = 0
  while (head < a.length && head < b.length && a[head] === b[head]) head++
  let tail = 0
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++
  const am = a.slice(head, a.length - tail)
  const bm = b.slice(head, b.length - tail)
  const out: LineOp[] = a.slice(0, head).map((text) => ({ side: 'both', text }))
  out.push(...middle(am, bm))
  out.push(...a.slice(a.length - tail).map((text): LineOp => ({ side: 'both', text })))
  return out
}

function middle(a: readonly string[], b: readonly string[]): LineOp[] {
  const n = a.length
  const m = b.length
  if (n === 0 || m === 0 || n * m > MAX_CELLS) {
    return [...a.map((text): LineOp => ({ side: 'left', text })), ...b.map((text): LineOp => ({ side: 'right', text }))]
  }
  // len[i][j] = LCS length of a[i..] and b[j..], flat for speed.
  const w = m + 1
  const len = new Uint32Array((n + 1) * w)
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      len[i * w + j] = a[i] === b[j] ? (len[(i + 1) * w + j + 1] ?? 0) + 1 : Math.max(len[(i + 1) * w + j] ?? 0, len[i * w + j + 1] ?? 0)
    }
  }
  const out: LineOp[] = []
  let i = 0
  let j = 0
  while (i < n && j < m) {
    const x = a[i] ?? ''
    if (x === b[j]) { out.push({ side: 'both', text: x }); i++; j++ }
    else if ((len[(i + 1) * w + j] ?? 0) >= (len[i * w + j + 1] ?? 0)) { out.push({ side: 'left', text: x }); i++ }
    else { out.push({ side: 'right', text: b[j] ?? '' }); j++ }
  }
  for (; i < n; i++) out.push({ side: 'left', text: a[i] ?? '' })
  for (; j < m; j++) out.push({ side: 'right', text: b[j] ?? '' })
  return out
}

/** Rows for two columns. A run of left-only lines followed by right-only lines is paired line by line as `changed`. */
export function sideBySide(source: string, target: string): readonly DiffRow[] {
  const ops = lineDiff(splitLines(source), splitLines(target))
  const rows: DiffRow[] = []
  let i = 0
  while (i < ops.length) {
    const op = ops[i]
    if (!op) break
    if (op.side === 'both') { rows.push({ kind: 'same', left: op.text, right: op.text }); i++; continue }
    const lefts: string[] = []
    const rights: string[] = []
    while (i < ops.length && ops[i]?.side !== 'both') {
      const o = ops[i]
      if (o?.side === 'left') lefts.push(o.text)
      else if (o) rights.push(o.text)
      i++
    }
    const paired = Math.min(lefts.length, rights.length)
    for (let k = 0; k < paired; k++) rows.push({ kind: 'changed', left: lefts[k] ?? '', right: rights[k] ?? '' })
    for (const t of lefts.slice(paired)) rows.push({ kind: 'left', left: t, right: null })
    for (const t of rights.slice(paired)) rows.push({ kind: 'right', left: null, right: t })
  }
  return rows
}

/** The text marker of a row: `+` only in the source, `-` only in the target, `~` different, a space for equal. */
export const rowMarker = (k: DiffRow['kind']): string => (k === 'left' ? '+' : k === 'right' ? '-' : k === 'changed' ? '~' : ' ')
