// Plugs the dashboards into the shell through the registry: a rail item, the tab view and a palette command.
// Imported once for its effect (app/shell/Shell.tsx), like the explorer's register file.
import { LayoutDashboard } from 'lucide-react'
import { registerRailItem, registerView } from '../../app/registry'
import { registerCommand } from '../../app/keys'
import { openDashboards } from './chartFromResult'
import { DashboardsTab } from './DashboardsTab'

registerView('dashboards', DashboardsTab)
registerRailItem({ id: 'dashboards', label: 'Dashboards', icon: LayoutDashboard, order: 450, run: openDashboards })
registerCommand({ id: 'dashboards.open', title: 'Open dashboards', run: openDashboards })
