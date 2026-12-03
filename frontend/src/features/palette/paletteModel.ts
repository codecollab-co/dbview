// Palette entries and their order. Pure, so what the palette shows for a text is tested without a browser.
import type { ObjectKind } from '../../api/types'
import type { Recent } from '../../state/navPrefs'

export type Group = 'Recent' | 'Commands' | 'Saved queries' | 'Objects' | 'Connections'
export type Entry = { readonly id: string; readonly group: Group; readonly title: string; readonly detail?: string; readonly hint?: string; readonly kind?: ObjectKind; readonly disabled?: boolean; readonly run: () => void }

/** `>` shows commands only, `@` objects only (the server search), `/` saved queries only; anything else is plain text. */
export function parseQuery(raw: string): { readonly mode: 'all' | 'commands' | 'objects' | 'saved'; readonly text: string } {
  const m = /^([>@/])\s*(.*)$/.exec(raw)
  if (!m) return { mode: 'all', text: raw.trim() }
  return { mode: m[1] === '>' ? 'commands' : m[1] === '@' ? 'objects' : 'saved', text: (m[2] ?? '').trim() }
}

export const matches = (title: string, text: string): boolean => text === '' || title.toLowerCase().includes(text.toLowerCase())

const ORDER: readonly Group[] = ['Recent', 'Commands', 'Saved queries', 'Objects', 'Connections']

/** Entries in group order, each group in the order given; with no text only Recent and Commands show, so the list stays short. */
export function arrange(entries: readonly Entry[], text: string, limit = 60): readonly Entry[] {
  const keep = text === '' ? entries.filter((e) => e.group === 'Recent' || e.group === 'Commands') : entries
  return ORDER.flatMap((g) => keep.filter((e) => e.group === g)).slice(0, limit)
}

export const recentTitle = (r: Recent): string => (r.kind === 'table' ? r.ref.name : r.name)
