// The entry the results toolbar calls (re-exported by app/registry.ts, like the data commands). It only touches the
// small store and the workspace, so the dashboards chunk is loaded when the tab opens, not before.
import { useWorkspace } from '../../state/workspace'
import { blankChart, useDash } from './store'

/** The tab is a singleton: open it, or switch to it. */
export function openDashboards(): void {
  useWorkspace.getState().openView({ view: 'dashboards', title: 'Dashboards' })
}

/** Starts a chart from a result: the statement and the place it ran, opened in the builder. */
export function chartFromResult(r: { readonly connectionId: string; readonly catalog?: string; readonly schema?: string; readonly sql: string }): void {
  useDash.getState().go({
    kind: 'builder', then: { kind: 'list' },
    draft: blankChart(r.connectionId, { sql: r.sql, ...(r.catalog ? { database: r.catalog } : {}), ...(r.schema ? { schema: r.schema } : {}) }),
  })
  openDashboards()
}
