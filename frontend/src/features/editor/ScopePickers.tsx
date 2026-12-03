import { useState } from 'react'
import { ChevronDown, Database, Layers } from 'lucide-react'
import { ErrorCode, errorMessage, isCoreError, type ConnectionId } from '../../api/types'
import { ContextMenu, type MenuItem } from '../../components/ContextMenu'
import { getApi } from '../../state/api'
import { useConsoles } from '../../state/consoles'
import { useUi } from '../../state/ui'

type Open = { readonly x: number; readonly y: number; readonly label: string; readonly items: readonly MenuItem[] }

/** The database and schema a console runs in. They open on click with the names the server lists; picking one moves the session (SetSessionScope), like USE. */
export function ScopePickers({ tabId, connectionId, defaultDatabase }: { tabId: string; connectionId: ConnectionId | null; defaultDatabase: string }) {
  const session = useConsoles((s) => s.byTab[tabId]?.session ?? null)
  const ensureSession = useConsoles((s) => s.ensureSession)
  const setScope = useConsoles((s) => s.setScope)
  const toast = useUi((s) => s.toast)
  const [menu, setMenu] = useState<Open | null>(null)
  const live = session !== null && session.connectionId === connectionId ? session : null
  const catalog = live?.catalog ?? defaultDatabase
  const schema = live?.schema ?? ''

  const pick = (scope: { catalog?: string; schema?: string }) => {
    if (!connectionId) return
    setScope(tabId, connectionId, scope).catch((e: unknown) => toast(errorMessage(e), 'danger'))
  }
  const open = async (e: React.MouseEvent, kind: 'database' | 'schema') => {
    if (!connectionId) return
    const b = e.currentTarget.getBoundingClientRect()
    try {
      const s = await ensureSession(tabId, connectionId)
      const nav = getApi().nav
      if (kind === 'database') {
        const names = await nav.listCatalogs(s.sessionId).catch((err: unknown) => { if (isCoreError(err) && err.code === ErrorCode.NotSupported) return [] as readonly string[]; throw err })
        const cur = useConsoles.getState().byTab[tabId]?.session
        setMenu({ x: b.left, y: b.bottom, label: 'Database', items: names.length === 0 ? [{ kind: 'item', label: 'This database has no separate databases', disabled: 'Nothing to pick.', onSelect: () => undefined }] : names.map((n): MenuItem => ({ kind: 'item', label: n, checked: n === (cur?.catalog ?? catalog), onSelect: () => pick({ catalog: n }) })) })
      } else {
        const cur = useConsoles.getState().byTab[tabId]?.session ?? s
        const list = cur.catalog ? await nav.listCatalogSchemas(s.sessionId, cur.catalog) : await nav.listSchemaItems(s.sessionId)
        const names = list.filter((x) => !x.system).map((x) => x.name)
        setMenu({ x: b.left, y: b.bottom, label: 'Schema', items: names.length === 0 ? [{ kind: 'item', label: 'No schemas', disabled: 'Nothing to pick.', onSelect: () => undefined }] : names.map((n): MenuItem => ({ kind: 'item', label: n, checked: n === cur.schema, onSelect: () => pick({ ...(cur.catalog ? { catalog: cur.catalog } : {}), schema: n }) })) })
      }
    } catch (err) { toast(errorMessage(err), 'danger') }
  }
  return (
    <>
      <button className="btn ghost scope" aria-haspopup="menu" aria-label="Database" disabled={!connectionId} onClick={(e) => void open(e, 'database')}><Database size={14} aria-hidden /> <span>{catalog || 'database'}</span> <ChevronDown size={12} aria-hidden /></button>
      <button className="btn ghost scope" aria-haspopup="menu" aria-label="Schema" disabled={!connectionId} onClick={(e) => void open(e, 'schema')}><Layers size={14} aria-hidden /> <span>{schema || '<schema>'}</span> <ChevronDown size={12} aria-hidden /></button>
      {menu && <ContextMenu x={menu.x} y={menu.y} label={menu.label} items={menu.items} onClose={() => setMenu(null)} />}
    </>
  )
}
