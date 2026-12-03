import { useEffect } from 'react'
import { EmptyState, ErrorState } from '../../components/States'
import { selectAllSql } from '../../lib/sql'
import { useConnections } from '../../state/connections'
import { useConsoles } from '../../state/consoles'
import type { Tab } from '../../state/workspace'
import { ResultView } from './ResultView'
import { useResults } from './useResult'

/** Table data: the table's rows in paged mode, filled by one SELECT. */
export function TableTab({ tab }: { tab: Extract<Tab, { kind: 'table' }> }) {
  const state = useConsoles((s) => s.byTab[tab.id])
  const run = useConsoles((s) => s.run)
  const conn = useConnections((s) => s.items.find((c) => c.id === tab.connectionId))
  useResults(state?.models ?? [])
  const load = () => { if (conn) void run(tab.id, tab.connectionId, selectAllSql(conn.typeId, tab.ref), { mode: 'paged' }) }
  useEffect(() => { if (conn && !state) load() }, [conn?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  if (!conn) return <EmptyState title="This connection no longer exists" hint="Close the tab or pick another table." />
  const model = state?.models[0]
  return (
    <div className="console">
      {conn.environment === 'prod' && <div className="envbar" role="note">Production · {conn.name}</div>}
      <div className="rbody" style={{ flex: 1, overflow: 'hidden' }}>
        {state?.error && <ErrorState error={state.error} onRetry={load} />}
        {!state?.error && !model && <div className="state" role="status"><div className="skeleton" style={{ width: 200 }} /></div>}
        {model && <ResultView model={model} label={`${tab.ref.name} data`} ctx={{ tabId: tab.id, connectionId: tab.connectionId, schema: tab.ref.schema, table: { schema: tab.ref.schema, name: tab.ref.name, ...(tab.ref.catalog ? { catalog: tab.ref.catalog } : {}) } }} />}
      </div>
    </div>
  )
}
