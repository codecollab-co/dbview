import type { DiffItem } from '../../api/erdiff'
import { EmptyState } from '../../components/States'
import { rowMarker, sideBySide } from './lineDiff'
import { differenceCount, itemLabel, MARK_CHAR, STATUS_LABEL, STATUS_MARK, tableView, type Mark } from './model'

export type DetailProps = { readonly item: DiffItem | null; readonly sourceName: string; readonly targetName: string }

const MARK_WORD = { same: 'same', added: 'only in source', removed: 'only in target', changed: 'different' } as const satisfies Readonly<Record<Mark, string>>

function Heads({ sourceName, targetName }: { sourceName: string; targetName: string }) {
  return (
    <div className="cmp-cols head" role="presentation">
      <span className="cmp-mark" aria-hidden="true" />
      <strong>Source <span className="cmp-sub">{sourceName}</span></strong>
      <strong>Target <span className="cmp-sub">{targetName}</span></strong>
    </div>
  )
}

function TableDetail({ item, sourceName, targetName }: { item: DiffItem; sourceName: string; targetName: string }) {
  const view = tableView(item)
  const n = differenceCount(view)
  return (
    <div className="cmp-struct">
      <p className="cmp-lead">{n === 0 ? 'The structure is the same on both sides.' : `${n} difference${n === 1 ? '' : 's'}. ${STATUS_MARK.added} only in source, ${STATUS_MARK.removed} only in target, ~ different.`}</p>
      <Heads sourceName={sourceName} targetName={targetName} />
      {view.sections.map((s) => (
        <section key={s.part} aria-label={s.title}>
          <h4>{s.title}</h4>
          {s.rows.map((r) => (
            <div key={r.key} className="cmp-cols line" data-mark={r.mark}>
              <span className="cmp-mark" role="img" aria-label={MARK_WORD[r.mark]}>{MARK_CHAR[r.mark]}</span>
              <code className={`mono cmp-cell${r.left === null ? ' empty' : ''}`}>{r.left ?? 'not present'}</code>
              <code className={`mono cmp-cell${r.right === null ? ' empty' : ''}`}>{r.right ?? 'not present'}</code>
            </div>
          ))}
        </section>
      ))}
      {view.other.length > 0 && (
        <section aria-label="Other differences">
          <h4>Other differences</h4>
          {view.other.map((c, i) => (
            <div key={`${c.part}-${c.name ?? ''}-${i}`} className="cmp-cols line" data-mark={c.op}>
              <span className="cmp-mark" role="img" aria-label={MARK_WORD[c.op]}>{STATUS_MARK[c.op]}</span>
              <code className="mono cmp-cell">{[c.part.replace('_', ' '), c.name, c.want].filter(Boolean).join(' ')}</code>
              <code className="mono cmp-cell">{[c.part.replace('_', ' '), c.name, c.cur].filter(Boolean).join(' ')}</code>
            </div>
          ))}
        </section>
      )}
    </div>
  )
}

function TextDetail({ item, sourceName, targetName }: { item: DiffItem; sourceName: string; targetName: string }) {
  const rows = sideBySide(item.source ?? '', item.target ?? '')
  const differs = rows.some((r) => r.kind !== 'same')
  return (
    <div className="cmp-struct">
      <p className="cmp-lead">{differs ? 'The two definitions differ. + only in source, - only in target, ~ different.' : 'The definitions are the same.'}</p>
      <Heads sourceName={sourceName} targetName={targetName} />
      <div className="cmp-text mono">
        {rows.length === 0 && <div className="cmp-cols line" data-mark="same"><span className="cmp-mark" /><span className="cmp-cell empty">no definition</span><span className="cmp-cell empty">no definition</span></div>}
        {rows.map((r, i) => (
          <div key={i} className="cmp-cols line" data-mark={r.kind === 'left' ? 'added' : r.kind === 'right' ? 'removed' : r.kind === 'changed' ? 'changed' : 'same'}>
            <span className="cmp-mark" role="img" aria-label={MARK_WORD[r.kind === 'left' ? 'added' : r.kind === 'right' ? 'removed' : r.kind === 'changed' ? 'changed' : 'same']}>{rowMarker(r.kind)}</span>
            <span className="cmp-cell">{r.left ?? ''}</span>
            <span className="cmp-cell">{r.right ?? ''}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

/** The source and the target of one difference side by side. */
export function Detail({ item, sourceName, targetName }: DetailProps) {
  if (!item) return <EmptyState title="Pick a difference" hint="Choose an item in the list to see both sides." />
  return (
    <div className="cmp-detail" aria-label={`Details of ${itemLabel(item)}`} role="region">
      <header className="cmp-detail-head">
        <h3 className="mono">{itemLabel(item)}{item.table ? ` on ${item.table}` : ''}</h3>
        <span className={`chip cmp-chip ${item.status}`}>{STATUS_MARK[item.status]} {STATUS_LABEL[item.status]}</span>
        <span className="chip">{item.kind}</span>
        {!item.plannable && <span className="chip cmp-note">compared only</span>}
      </header>
      {item.note && <p className="cmp-lead">{item.note}</p>}
      {item.kind === 'table' ? <TableDetail item={item} sourceName={sourceName} targetName={targetName} /> : <TextDetail item={item} sourceName={sourceName} targetName={targetName} />}
    </div>
  )
}
