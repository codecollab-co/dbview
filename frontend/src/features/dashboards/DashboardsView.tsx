import '../../styles/dashboards.css'
import { useEffect } from 'react'
import { useConnections } from '../../state/connections'
import { Builder } from './Builder'
import { DashboardScreen } from './DashboardScreen'
import { ListScreen } from './ListScreen'
import { useDash } from './store'

/** The one tab of this feature (registered as view `dashboards`): the list, a dashboard or the chart builder. */
export default function DashboardsView() {
  const screen = useDash((s) => s.screen)
  const load = useDash((s) => s.load)
  const reload = useDash((s) => s.reload)
  const status = useConnections((s) => s.status)
  useEffect(() => { if (load.kind === 'idle') void reload() }, [load.kind, reload])
  if (status.kind === 'loading' && screen.kind === 'builder') return null
  switch (screen.kind) {
    case 'list': return <ListScreen />
    case 'dashboard': return <DashboardScreen key={screen.id} id={screen.id} {...(screen.edit ? { edit: true } : {})} {...(screen.addChartId ? { addChartId: screen.addChartId } : {})} />
    case 'builder': return <Builder key={screen.draft.id ?? 'new'} draft={screen.draft} then={screen.then} />
  }
}
