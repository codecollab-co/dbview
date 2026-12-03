import { beforeEach, describe, expect, it } from 'vitest'
import { useWorkspace } from '../src/state/workspace'
import type { ConnectionId } from '../src/api/types'

const conn = 'c1' as ConnectionId
const open3 = () => {
  const w = useWorkspace.getState()
  return [w.newConsole(conn), w.newConsole(conn), w.newConsole(conn)] as const
}
const ids = () => useWorkspace.getState().tabs.map((t) => t.id)

describe('workspace tab menu actions', () => {
  beforeEach(() => { useWorkspace.setState({ tabs: [], activeId: null, closed: [] }) })

  it('close others keeps only the chosen tab and makes it active', () => {
    const [, b] = open3()
    useWorkspace.getState().closeOthers(b)
    expect(ids()).toEqual([b])
    expect(useWorkspace.getState().activeId).toBe(b)
  })
  it('close to the right keeps the tab and those before it', () => {
    const [a, b] = open3()
    useWorkspace.getState().closeToRight(b)
    expect(ids()).toEqual([a, b])
  })
  it('close all empties the bar and the tabs can be reopened one by one', () => {
    const [a, b, c] = open3()
    useWorkspace.getState().closeAll()
    expect(ids()).toEqual([])
    expect(useWorkspace.getState().activeId).toBeNull()
    useWorkspace.getState().reopenClosed()
    expect(ids()).toEqual([c])
    useWorkspace.getState().reopenClosed()
    expect(ids()).toEqual([c, b])
    expect(a).toBeTruthy()
  })
  it('does nothing when there is nothing to close', () => {
    const [, , c] = open3()
    const before = useWorkspace.getState().tabs
    useWorkspace.getState().closeToRight(c)
    expect(useWorkspace.getState().tabs).toBe(before)
  })
})

describe('workspace tab menu: rename, pin, duplicate, views', () => {
  beforeEach(() => { useWorkspace.setState({ tabs: [], activeId: null, closed: [] }) })

  it('renames a tab and ignores an empty name', () => {
    const [a] = open3()
    useWorkspace.getState().rename(a, '  Orders report ')
    expect(useWorkspace.getState().tabs[0]?.title).toBe('Orders report')
    useWorkspace.getState().rename(a, '   ')
    expect(useWorkspace.getState().tabs[0]?.title).toBe('Orders report')
  })
  it('pinning moves a tab to the left and survives close others / close all', () => {
    const [a, b, c] = open3()
    useWorkspace.getState().togglePin(c)
    expect(ids()).toEqual([c, a, b])
    useWorkspace.getState().closeOthers(a)
    expect(ids()).toEqual([c, a])
    useWorkspace.getState().closeAll()
    expect(ids()).toEqual([c])
    useWorkspace.getState().togglePin(c)
    expect(useWorkspace.getState().tabs[0]?.pinned).toBe(false)
  })
  it('duplicates a console next to the original and makes it active, unpinned', () => {
    const [a, b] = open3()
    useWorkspace.getState().togglePin(a)
    useWorkspace.getState().duplicate(a)
    const tabs = useWorkspace.getState().tabs
    expect(tabs).toHaveLength(4)
    expect(tabs[1]?.id).not.toBe(a)
    expect(tabs[1]?.pinned).toBe(false)
    expect(useWorkspace.getState().activeId).toBe(tabs[1]?.id)
    expect(tabs.map((t) => t.id)).toContain(b)
  })
  it('opens the same view with the same params once, another one as a new tab', () => {
    const w = useWorkspace.getState()
    const a = w.openView({ view: 'ddl', title: 'orders · DDL', connectionId: conn, params: { name: 'orders' } })
    const again = useWorkspace.getState().openView({ view: 'ddl', title: 'x', connectionId: conn, params: { name: 'orders' } })
    expect(again).toBe(a)
    const other = useWorkspace.getState().openView({ view: 'ddl', title: 'users · DDL', connectionId: conn, params: { name: 'users' } })
    expect(other).not.toBe(a)
    expect(ids()).toEqual([a, other])
  })
})

