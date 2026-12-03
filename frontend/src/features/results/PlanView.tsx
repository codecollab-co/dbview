import { useState } from 'react'
import type { PlanNode } from '../../api/work'
import { ErrorState } from '../../components/States'
import type { PlanState } from '../../state/consoles'

const nf = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 })

function Node({ node, depth }: { node: PlanNode; depth: number }) {
  const facts = [
    node.rows !== null && `rows ${nf.format(node.rows)}`,
    node.cost !== null && `cost ${nf.format(node.cost)}`,
    node.actualRows !== null && `actual rows ${nf.format(node.actualRows)}`,
    node.actualMs !== null && `actual ${nf.format(node.actualMs)} ms`,
  ].filter((x): x is string => typeof x === 'string')
  const props = Object.entries(node.props).filter(([, v]) => v !== 'false') // flags that are off only add noise
  return (
    <li role="treeitem" aria-expanded={node.children.length > 0 ? true : undefined} aria-level={depth + 1}>
      <div className="plan-node">
        <strong>{node.name}</strong>
        {node.detail && <span className="mono"> {node.detail}</span>}
        {facts.length > 0 && <span className="muted"> · {facts.join(' · ')}</span>}
      </div>
      {props.length > 0 && <div className="muted mono plan-props">{props.map(([k, v]) => `${k}: ${v}`).join(' · ')}</div>}
      {node.children.length > 0 && <ul role="group">{node.children.map((c, i) => <Node key={i} node={c} depth={depth + 1} />)}</ul>}
    </li>
  )
}

/** The plan of the last Explain: the database's own text, and a tree when the core could read it. */
export function PlanView({ plan }: { plan: PlanState }) {
  const [view, setView] = useState<'tree' | 'text'>('tree')
  if (plan.kind === 'running') return <div className="state" role="status">{plan.analyze ? 'Running the statement to measure it…' : 'Asking the database for its plan…'}</div>
  if (plan.kind === 'failed') return <ErrorState error={{ message: plan.message, hint: plan.hint }} />
  const { result } = plan
  const tree = result.tree
  const shown = view === 'tree' && tree ? 'tree' : 'text'
  return (
    <div className="plan" data-testid="plan-view">
      <div className="rbar">
        <div role="tablist" aria-label="Plan view" className="tablist">
          <button role="tab" className="rtab" aria-selected={shown === 'tree'} disabled={!tree} onClick={() => setView('tree')}>Tree</button>
          <button role="tab" className="rtab" aria-selected={shown === 'text'} onClick={() => setView('text')}>Text</button>
        </div>
        <span className="muted">{result.analyze ? 'Measured: the statement was run' : 'Estimated: the statement was not run'}</span>
      </div>
      {!tree && result.treeNote && <p className="banner warn" role="status">{result.treeNote}</p>}
      {shown === 'tree' && tree
        ? <ul role="tree" aria-label="Query plan" className="plan-tree"><Node node={tree} depth={0} /></ul>
        : <pre className="mono plan-text" tabIndex={0} data-testid="plan-text">{result.text}</pre>}
    </div>
  )
}
