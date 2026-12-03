// "@table" in the AI message box: the word being typed after an @ and the text with it removed.
export type AtQuery = { readonly start: number; readonly end: number; readonly query: string }

/** The @-word the caret is in (no spaces in it), or null. An @ inside a word (an e-mail address) is not a mention. */
export function atQuery(text: string, caret: number): AtQuery | null {
  const before = text.slice(0, caret)
  const m = /(^|\s)@([\w.]*)$/.exec(before)
  return m ? { start: caret - (m[2]?.length ?? 0) - 1, end: caret, query: m[2] ?? '' } : null
}

/** Removes the @-word from the text (the table moves to a chip). */
export const withoutAt = (text: string, q: AtQuery): string => `${text.slice(0, q.start)}${text.slice(q.end)}`.replace(/ {2,}/g, ' ')

/** Tables that match what was typed: names that start with it first, then names that contain it. */
export function matchTables(tables: readonly string[], query: string, taken: readonly string[], max = 8): readonly string[] {
  const q = query.toLowerCase()
  const free = tables.filter((t) => !taken.includes(t))
  return [...free.filter((t) => t.toLowerCase().startsWith(q)), ...free.filter((t) => !t.toLowerCase().startsWith(q) && t.toLowerCase().includes(q))].slice(0, max)
}
