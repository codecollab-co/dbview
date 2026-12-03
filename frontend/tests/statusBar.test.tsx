// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { StatusBar } from '../src/app/shell/StatusBar'
import { asConnectionId, type ConnectionSummary } from '../src/api/types'
import { useConnections } from '../src/state/connections'
import { useExplorer } from '../src/state/explorer'
import { useUi } from '../src/state/ui'
import { useWorkspace } from '../src/state/workspace'

const c1: ConnectionSummary = { id: asConnectionId('c1'), name: 'Shop', typeId: 'postgres', host: 'h', port: 1, database: '', user: '', hasSecret: false, environment: 'prod', mode: 'read-only', color: 'red', tls: 'prefer', options: {}, groupId: '', position: 0 }
const c2: ConnectionSummary = { ...c1, id: asConnectionId('c2'), name: 'Reports', environment: 'dev', mode: 'full', position: 1 }

describe('status bar', () => {
  beforeEach(() => {
    useWorkspace.setState({ tabs: [], activeId: null, closed: [], split: null })
    useExplorer.setState({ selected: null })
    useConnections.setState({ items: [c1, c2], sessions: {} })
    useUi.setState({ selectionStats: null })
  })
  afterEach(cleanup)

  it('says nothing is open only when no connection is open or selected, never "No connection selected"', () => {
    render(<StatusBar />)
    expect(screen.queryByText('No connection selected')).toBeNull()
    expect(screen.getByText('No connection open')).toBeTruthy()
  })
  it('shows the selected tree node\'s connection with its environment and mode, and follows an open tab', () => {
    useExplorer.setState({ selected: 'o|c2|public|table|orders' })
    const { rerender } = render(<StatusBar />)
    expect(screen.getByTestId('status-connection').textContent).toBe('Reports')
    expect(screen.getByText('Development')).toBeTruthy()
    expect(screen.getByText('full access')).toBeTruthy()
    useWorkspace.setState({ tabs: [{ kind: 'console', id: 't', title: 'console 1', connectionId: c1.id, sql: '' }], activeId: 't' })
    rerender(<StatusBar />)
    expect(screen.getByTestId('status-connection').textContent).toBe('Shop')
    expect(screen.getByText('Production')).toBeTruthy()
  })
  it('renders the selection statistics set by the grid, and drops them when cleared', () => {
    useUi.setState({ selectionStats: { count: 4, sum: 10, avg: 2.5 } })
    const { rerender } = render(<StatusBar />)
    expect(screen.getByTestId('status-selection').textContent).toBe('Count 4 · Sum 10 · Average 2.5')
    useUi.setState({ selectionStats: { count: 2 } })
    rerender(<StatusBar />)
    expect(screen.getByTestId('status-selection').textContent).toBe('Count 2')
    useUi.setState({ selectionStats: null })
    rerender(<StatusBar />)
    expect(screen.queryByTestId('status-selection')).toBeNull()
  })
})
