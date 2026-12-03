import type { DesignerTarget } from '../../app/registry'
import { useWorkspace } from '../../state/workspace'

/** The designer is a workspace tab: the same table (or the same new-table schema) is one tab. */
export function openDesignerTab(t: DesignerTarget): void {
  useWorkspace.getState().openView({
    view: 'designer', title: t.name ? `Design ${t.name}` : 'New table', connectionId: t.connectionId,
    params: { schema: t.schema ?? '', ...(t.name ? { name: t.name } : {}), ...(t.catalog ? { catalog: t.catalog } : {}) },
  })
}
