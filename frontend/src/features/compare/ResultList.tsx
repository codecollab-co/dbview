import { memo, useRef, useState } from 'react'
import { Check, ChevronDown, ChevronRight, Minus } from 'lucide-react'
import type { DiffItem } from '../../api/erdiff'
import { groupCheck, itemLabel, STATUS_LABEL, STATUS_MARK, type CheckState, type ListRow, type Selection } from './model'

export type ResultListProps = {
  readonly rows: readonly ListRow[]
  readonly selection: Selection
  readonly current: string | null
  readonly onToggleItem: (item: DiffItem) => void
  readonly onToggleGroup: (items: readonly DiffItem[]) => void
  readonly onToggleExpand: (kind: DiffItem['kind']) => void
  readonly onOpen: (item: DiffItem) => void
}

const ariaChecked = (s: CheckState): 'true' | 'false' | 'mixed' => (s === 'all' ? 'true' : s === 'some' ? 'mixed' : 'false')

function Box({ state }: { state: CheckState }) {
  return <span className="cmp-box" data-state={state} aria-hidden="true">{state === 'all' ? <Check size={12} /> : state === 'some' ? <Minus size={12} /> : null}</span>
}

type ItemRowProps = {
  readonly item: DiffItem
  readonly checked: boolean
  readonly current: boolean
  readonly focused: boolean
  readonly index: number
  readonly size: number
  readonly onToggle: (item: DiffItem) => void
  readonly onOpen: (item: DiffItem) => void
  readonly onFocus: (index: number) => void
}

// Memoised so a click on one checkbox does not redraw the other few hundred rows.
const ItemRow = memo(function ItemRow({ item, checked, current, focused, index, size, onToggle, onOpen, onFocus }: ItemRowProps) {
  return (
    <div
      role="treeitem" aria-level={2} aria-posinset={index + 1} aria-setsize={size}
      aria-checked={item.plannable ? checked : undefined} aria-selected={current}
      aria-label={`${itemLabel(item)}, ${STATUS_LABEL[item.status]}${item.plannable ? '' : ', compared only'}`}
      tabIndex={focused ? 0 : -1} data-key={item.key} data-status={item.status} data-index={index}
      className="cmp-row" onFocus={() => onFocus(index)}
      onClick={() => onOpen(item)}
    >
      {item.plannable
        ? <span className="cmp-hit" onClick={(e) => { e.stopPropagation(); onToggle(item) }}><Box state={checked ? 'all' : 'none'} /></span>
        : <span className="cmp-hit none" aria-hidden="true" />}
      <span className="cmp-name" title={item.key}>{itemLabel(item)}{item.table ? <span className="cmp-sub"> on {item.table}</span> : null}</span>
      {!item.plannable && <span className="chip cmp-note">compared only</span>}
      <span className={`chip cmp-chip ${item.status}`} aria-hidden="true">{STATUS_MARK[item.status]} {STATUS_LABEL[item.status]}</span>
    </div>
  )
})

/** The differences as a flat tree with checkboxes. Arrows move, Space toggles, Enter opens the detail, Left and Right fold a group. */
export function ResultList({ rows, selection, current, onToggleItem, onToggleGroup, onToggleExpand, onOpen }: ResultListProps) {
  const [focus, setFocus] = useState(0)
  const root = useRef<HTMLDivElement>(null)
  const at = Math.min(focus, Math.max(rows.length - 1, 0))

  const move = (to: number): void => {
    const next = Math.max(0, Math.min(rows.length - 1, to))
    setFocus(next)
    root.current?.querySelector<HTMLElement>(`[data-index="${next}"]`)?.focus()
  }

  const onKeyDown = (e: React.KeyboardEvent): void => {
    const row = rows[at]
    if (!row) return
    switch (e.key) {
      case 'ArrowDown': move(at + 1); break
      case 'ArrowUp': move(at - 1); break
      case 'Home': move(0); break
      case 'End': move(rows.length - 1); break
      case ' ':
        if (row.type === 'group') onToggleGroup(row.group.items)
        else onToggleItem(row.item)
        break
      case 'Enter':
        if (row.type === 'group') onToggleExpand(row.group.kind)
        else onOpen(row.item)
        break
      case 'ArrowRight': if (row.type === 'group' && !row.expanded) onToggleExpand(row.group.kind); else if (row.type === 'group') move(at + 1); else return; break
      case 'ArrowLeft': if (row.type === 'group' && row.expanded) onToggleExpand(row.group.kind); else if (row.type === 'item') { const g = rows.findIndex((r) => r.type === 'group' && r.group.kind === row.item.kind); move(g) } else return; break
      default: return
    }
    e.preventDefault()
  }

  return (
    <div ref={root} className="cmp-tree" role="tree" aria-label="Differences" aria-multiselectable="true" onKeyDown={onKeyDown}>
      {rows.map((row, i) => {
        if (row.type === 'item') {
          return <ItemRow key={row.key} item={row.item} checked={selection.has(row.item.key)} current={current === row.item.key} focused={i === at} index={i} size={rows.length} onToggle={onToggleItem} onOpen={onOpen} onFocus={setFocus} />
        }
        const state = groupCheck(selection, row.group.items)
        const can = row.group.items.some((x) => x.plannable)
        return (
          <div
            key={row.key} role="treeitem" aria-level={1} aria-expanded={row.expanded} aria-checked={can ? ariaChecked(state) : undefined}
            aria-label={`${row.group.label}, ${row.group.items.length}`}
            tabIndex={i === at ? 0 : -1} data-index={i} className="cmp-row group" onFocus={() => setFocus(i)} onClick={() => onToggleExpand(row.group.kind)}
          >
            {can ? <span className="cmp-hit" onClick={(e) => { e.stopPropagation(); onToggleGroup(row.group.items) }}><Box state={state} /></span> : <span className="cmp-hit none" aria-hidden="true" />}
            <span className="cmp-chev" aria-hidden="true">{row.expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}</span>
            <strong>{row.group.label}</strong>
            <span className="cmp-count" aria-hidden="true">{row.group.items.length}</span>
          </div>
        )
      })}
    </div>
  )
}
