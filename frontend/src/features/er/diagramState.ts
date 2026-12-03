// What a saved diagram keeps (ERService.SaveDiagram's `state`): the tables in it, where they are, which are collapsed and the view.
// It comes back from the store as untrusted JSON, so `parseState` checks every field and drops what does not fit.
import type { Pos, Positions, View } from './model'

export type DiagramState = {
  readonly version: 1
  readonly tables: readonly string[]
  readonly positions: Positions
  readonly collapsed: readonly string[]
  readonly view: View | null
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const isNum = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v)
const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])

export function parseState(raw: unknown): DiagramState | null {
  if (!isRecord(raw) || raw['version'] !== 1) return null
  const positions: Record<string, Pos> = {}
  const p = raw['positions']
  if (isRecord(p)) for (const [name, v] of Object.entries(p)) if (isRecord(v) && isNum(v['x']) && isNum(v['y'])) positions[name] = { x: v['x'], y: v['y'] }
  const v = raw['view']
  const view = isRecord(v) && isNum(v['x']) && isNum(v['y']) && isNum(v['k']) && v['k'] > 0 ? { x: v['x'], y: v['y'], k: v['k'] } : null
  return { version: 1, tables: strings(raw['tables']), positions, collapsed: strings(raw['collapsed']), view }
}

/** Keeps only what the schema still has: a table dropped since the diagram was saved just disappears from it. */
export function restrictTo(state: DiagramState, existing: ReadonlySet<string>): DiagramState {
  const tables = state.tables.filter((t) => existing.has(t))
  const kept = new Set(tables)
  return { ...state, tables, collapsed: state.collapsed.filter((t) => kept.has(t)), positions: Object.fromEntries(Object.entries(state.positions).filter(([t]) => kept.has(t))) }
}
