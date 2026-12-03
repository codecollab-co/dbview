// Which result columns are shown, in which order, and which stay in place while the grid scrolls sideways.
export type ColumnLayout = { readonly order: readonly number[]; readonly hidden: ReadonlySet<number>; readonly pinned: ReadonlySet<number> }

export const identityLayout = (n: number): ColumnLayout => ({ order: Array.from({ length: n }, (_, i) => i), hidden: new Set(), pinned: new Set() })

/** Source column indexes in display order: pinned first, then the rest, hidden ones left out. */
export function visibleColumns(l: ColumnLayout): readonly number[] {
  const shown = l.order.filter((c) => !l.hidden.has(c))
  return [...shown.filter((c) => l.pinned.has(c)), ...shown.filter((c) => !l.pinned.has(c))]
}
export const pinnedCount = (l: ColumnLayout): number => l.order.filter((c) => !l.hidden.has(c) && l.pinned.has(c)).length
export const isIdentity = (l: ColumnLayout): boolean => l.hidden.size === 0 && l.pinned.size === 0 && l.order.every((c, i) => c === i)

const toggle = (s: ReadonlySet<number>, c: number): ReadonlySet<number> => { const n = new Set(s); if (n.has(c)) n.delete(c); else n.add(c); return n }
export const toggleHidden = (l: ColumnLayout, c: number): ColumnLayout => ({ ...l, hidden: toggle(l.hidden, c) })
export const togglePinned = (l: ColumnLayout, c: number): ColumnLayout => ({ ...l, pinned: toggle(l.pinned, c) })
export const showAll = (l: ColumnLayout): ColumnLayout => ({ ...l, hidden: new Set() })

/** Moves a column one place among the columns of its group (shown ones; hidden ones keep their place). */
export function moveColumn(l: ColumnLayout, c: number, dir: -1 | 1): ColumnLayout {
  const shown = visibleColumns(l)
  const at = shown.indexOf(c)
  const other = shown[at + dir]
  if (at < 0 || other === undefined || l.pinned.has(c) !== l.pinned.has(other)) return l
  const order = [...l.order]
  const i = order.indexOf(c), j = order.indexOf(other)
  order[i] = other; order[j] = c
  return { ...l, order }
}
